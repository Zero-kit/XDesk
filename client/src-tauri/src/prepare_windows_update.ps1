$ErrorActionPreference = 'Stop'

function Test-InstallPath($path, $directory, $name) {
    if (-not $path -or -not [IO.Path]::IsPathRooted($path)) { return $false }
    $fullPath = [IO.Path]::GetFullPath($path)
    $mainPath = [IO.Path]::Combine($directory, $name)
    $resourcePath = [IO.Path]::Combine($directory, 'resources', $name)
    return ($fullPath.Equals($mainPath, [StringComparison]::OrdinalIgnoreCase) -or
        ($name -ne 'xdesk-client.exe' -and $fullPath.Equals($resourcePath, [StringComparison]::OrdinalIgnoreCase)))
}

$installDir = $env:XDESK_INSTDIR
if (-not $installDir -or -not [IO.Path]::IsPathRooted($installDir)) {
    throw 'Missing XDesk installation directory.'
}
$installDir = [IO.Path]::GetFullPath($installDir)
$restartService = $false
$service = Get-CimInstance Win32_Service -Filter "Name='XDeskHostService'" -ErrorAction SilentlyContinue
if ($service -and $service.State -eq 'Running' -and $service.PathName -match '^\s*(?:"([^"]+)"|(\S+))') {
    $hostExe = if ($Matches[1]) { $Matches[1] } else { $Matches[2] }
    if (Test-InstallPath ([Environment]::ExpandEnvironmentVariables($hostExe)) $installDir 'xdesk-host.exe') {
        try {
            Stop-Service -Name $service.Name
            $restartService = $true
            (Get-Service -Name $service.Name).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(15))
        } catch {
            # The elevated installer can stop the service when the updater cannot.
            Write-Warning $_
        }
    }
}

foreach ($name in 'xdesk-host', 'xdesk-viewer', 'ffmpeg', 'xdesk-client') {
    Get-Process -Name $name -ErrorAction SilentlyContinue | Where-Object {
        Test-InstallPath $_.Path $installDir "$name.exe"
    } | Stop-Process -Force -ErrorAction SilentlyContinue
}

if ($restartService) { exit 10 }
exit 0
