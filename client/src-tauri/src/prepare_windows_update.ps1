param([switch]$Restore, [switch]$Paused, [switch]$Msi)
$ErrorActionPreference = 'Stop'

function Test-InstallPath($path, $directory, $name) {
    if (-not $path -or -not [IO.Path]::IsPathRooted($path)) { return $false }
    $fullPath = [IO.Path]::GetFullPath($path)
    $mainPath = [IO.Path]::Combine($directory, $name)
    $resourcePath = [IO.Path]::Combine($directory, 'resources', $name)
    return ($fullPath.Equals($mainPath, [StringComparison]::OrdinalIgnoreCase) -or
        ($name -ne 'xdesk-client.exe' -and $fullPath.Equals($resourcePath, [StringComparison]::OrdinalIgnoreCase)))
}

function Get-InstalledHostService($directory) {
    $controller = Get-Service -Name 'XDeskHostService' -ErrorAction SilentlyContinue
    if (-not $controller) { return }
    $service = Get-CimInstance Win32_Service -Filter "Name='XDeskHostService'"
    if (-not $service -or $service.PathName -notmatch '^\s*(?:"([^"]+)"|(\S+))') {
        throw 'Could not determine the XDesk host service path.'
    }
    $hostExe = if ($Matches[1]) { $Matches[1] } else { $Matches[2] }
    if (Test-InstallPath ([Environment]::ExpandEnvironmentVariables($hostExe)) $directory 'xdesk-host.exe') {
        return $controller
    }
}

function Wait-StableService($controller, $timeout) {
    $target = switch ($controller.Status) {
        'StartPending' { 'Running' }
        'ContinuePending' { 'Running' }
        'PausePending' { 'Paused' }
        'StopPending' { 'Stopped' }
    }
    if ($target) { $controller.WaitForStatus($target, $timeout) }
}

function Restore-HostService($directory, $state) {
    # Check ownership again in case the service was replaced during installation.
    $controller = Get-InstalledHostService $directory
    if (-not $controller) { throw 'The original XDesk host service is no longer installed here.' }
    $timeout = [TimeSpan]::FromSeconds(15)
    Wait-StableService $controller $timeout
    if ($controller.Status -eq 'Stopped') {
        $controller.Start()
        $controller.WaitForStatus('Running', $timeout)
    }
    if ($state -eq 'Paused' -and $controller.Status -eq 'Running') {
        $controller.Pause()
        $controller.WaitForStatus('Paused', $timeout)
    } elseif ($state -eq 'Running' -and $controller.Status -eq 'Paused') {
        $controller.Continue()
        $controller.WaitForStatus('Running', $timeout)
    }
    Write-Output "XDesk host service restored to $state."
}

function Stop-InstallProcesses($directory) {
    foreach ($name in 'xdesk-client', 'xdesk-viewer', 'xdesk-host', 'ffmpeg') {
        $processes = @(Get-Process -Name $name -ErrorAction SilentlyContinue | Where-Object {
            Test-InstallPath $_.Path $directory "$name.exe"
        })
        $timer = [Diagnostics.Stopwatch]::StartNew()
        foreach ($process in $processes) {
            if ($process.HasExited) { continue }
            try {
                Stop-Process -InputObject $process -Force -ErrorAction Stop
            } catch {
                if (-not $process.HasExited) { throw }
            }
        }
        foreach ($process in $processes) {
            $remaining = [Math]::Max(0, 5000 - $timer.ElapsedMilliseconds)
            if (-not $process.WaitForExit([int]$remaining)) {
                throw "Timed out waiting for $name to exit."
            }
        }
    }
}

$installDir = $env:XDESK_INSTDIR
if (-not $installDir -or -not [IO.Path]::IsPathRooted($installDir)) {
    throw 'Missing XDesk installation directory.'
}
$installDir = [IO.Path]::GetFullPath($installDir)
$journal = $null
if ($Msi) {
    $productCode = [Guid]::ParseExact($env:XDESK_MSI_PRODUCT, 'B')
    $journal = "HKLM:\SOFTWARE\XDeskMsiUpdate-$productCode"
}

if ($Restore) {
    $state = if ($Paused) { 'Paused' } else { 'Running' }
    if ($journal) {
        if (-not (Test-Path -LiteralPath $journal)) { exit 0 }
        $entry = Get-ItemProperty -LiteralPath $journal
        if ($entry.InstallDirectory -ne $installDir -or $entry.ServiceState -notin 'Running', 'Paused') {
            throw 'Invalid XDesk MSI service recovery record.'
        }
        $state = $entry.ServiceState
    }
    Restore-HostService $installDir $state
    if ($journal) { Remove-Item -LiteralPath $journal }
    exit 0
}

$controller = Get-InstalledHostService $installDir
$restartState = $null
try {
    if ($controller) {
        $timeout = [TimeSpan]::FromSeconds(15)
        Wait-StableService $controller $timeout
        if ($controller.Status -ne 'Stopped') {
            $priorState = [string]$controller.Status
            if ($journal) {
                # Persist before sending Stop so even an interrupted action can roll back.
                $null = New-Item -Path $journal -Force
                Set-ItemProperty -LiteralPath $journal -Name InstallDirectory -Value $installDir
                Set-ItemProperty -LiteralPath $journal -Name ServiceState -Value $priorState
            }
            $controller.Stop()
            $restartState = $priorState
            $controller.WaitForStatus('Stopped', $timeout)
        }
    }
    Stop-InstallProcesses $installDir
} catch {
    if ($restartState -and -not $Msi) {
        try { Restore-HostService $installDir $restartState } catch { Write-Warning $_ }
    }
    throw
}

if (-not $Msi) {
    if ($restartState -eq 'Running') { exit 10 }
    if ($restartState -eq 'Paused') { exit 11 }
}
exit 0
