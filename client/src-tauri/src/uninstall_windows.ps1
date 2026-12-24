$ErrorActionPreference = 'Stop'
$exe = $env:XDESK_UNINSTALL_EXE
$installDir = [IO.Path]::GetDirectoryName($exe)

function Test-InstalledBinary($path, $name) {
    if (-not $path) { return $false }
    $path = [Environment]::ExpandEnvironmentVariables($path.Trim().Trim('"'))
    return ([IO.Path]::IsPathRooted($path) -and
        [IO.Path]::GetFileName($path) -ieq $name -and
        [IO.Path]::GetFullPath($path).StartsWith($installDir.TrimEnd('\') + '\', [StringComparison]::OrdinalIgnoreCase))
}

$service = Get-CimInstance Win32_Service -Filter "Name='XDeskHostService'"
if ($service -and $service.PathName -match '^\s*(?:"([^"]+)"|(\S+))') {
    $hostExe = if ($Matches[1]) { $Matches[1] } else { $Matches[2] }
    if (Test-InstalledBinary $hostExe 'xdesk-host.exe') {
        Stop-Service -Name $service.Name
        (Get-Service -Name $service.Name).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(15))
        & "$env:SystemRoot\System32\sc.exe" delete $service.Name
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove the XDesk host service.' }
    }
}

$task = Get-ScheduledTask -TaskPath '\' | Where-Object TaskName -eq 'XDesk'
if ($task -and @($task.Actions).Count -eq 1 -and
    (Test-InstalledBinary $task.Actions[0].Execute 'xdesk-client.exe')) {
    Unregister-ScheduledTask -InputObject $task -Confirm:$false
}

foreach ($name in 'xdesk-client', 'xdesk-host', 'xdesk-viewer', 'ffmpeg') {
    Get-Process -Name $name -ErrorAction SilentlyContinue | Where-Object {
        $_.Id -ne [int]$env:XDESK_UNINSTALL_PID -and (Test-InstalledBinary $_.Path "$name.exe")
    } | Stop-Process -Force
}
