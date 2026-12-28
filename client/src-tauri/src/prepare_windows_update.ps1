param([switch]$Restore)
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

function Restore-HostService($directory) {
    # Check ownership again in case the service was replaced during installation.
    $controller = Get-InstalledHostService $directory
    if (-not $controller) { throw 'The original XDesk host service is no longer installed here.' }
    $timeout = [TimeSpan]::FromSeconds(15)
    if ($controller.Status -eq 'StopPending') { $controller.WaitForStatus('Stopped', $timeout) }
    if ($controller.Status -eq 'Stopped') { $controller.Start() }
    $controller.WaitForStatus('Running', $timeout)
    Write-Output 'XDesk host service is running.'
}

$installDir = $env:XDESK_INSTDIR
if (-not $installDir -or -not [IO.Path]::IsPathRooted($installDir)) {
    throw 'Missing XDesk installation directory.'
}
$installDir = [IO.Path]::GetFullPath($installDir)
if ($Restore) {
    Restore-HostService $installDir
    exit 0
}

$controller = Get-InstalledHostService $installDir
$restartService = $false
try {
    if ($controller) {
        $timeout = [TimeSpan]::FromSeconds(15)
        if ($controller.Status -eq 'StartPending') { $controller.WaitForStatus('Running', $timeout) }
        if ($controller.Status -eq 'Running') {
            $controller.Stop()
            $restartService = $true
        }
        $controller.WaitForStatus('Stopped', $timeout)
    }

    foreach ($name in 'xdesk-host', 'xdesk-viewer', 'ffmpeg', 'xdesk-client') {
        Get-Process -Name $name -ErrorAction SilentlyContinue | Where-Object {
            Test-InstallPath $_.Path $installDir "$name.exe"
        } | Stop-Process -Force -ErrorAction SilentlyContinue
    }
} catch {
    if ($restartService) { Restore-HostService $installDir }
    throw
}

if ($restartService) { exit 10 }
exit 0
