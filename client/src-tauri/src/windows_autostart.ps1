$ErrorActionPreference = 'Stop'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$exe = [IO.Path]::GetFullPath($env:XDESK_STARTUP_EXE)

function Set-XDeskLoginStartup($key, $exe, [bool]$enabled) {
    if ($enabled) {
        if (-not (Test-Path -LiteralPath $key)) { $null = New-Item -Path $key -Force }
        $command = '"' + $exe + '" --login-autostart'
        $null = New-ItemProperty -LiteralPath $key -Name XDesk -Value $command -PropertyType String -Force
    } elseif ($null -ne (Get-ItemProperty -LiteralPath $key -Name XDesk -ErrorAction SilentlyContinue)) {
        Remove-ItemProperty -LiteralPath $key -Name XDesk
    }
}

function Remove-XDeskLegacyStartup($exe) {
    try {
        $task = Get-ScheduledTask -TaskPath '\' -TaskName 'XDesk' -ErrorAction SilentlyContinue
        if ($task -and @($task.Actions).Count -eq 1 -and $task.Actions[0].Arguments -eq '--autostart') {
            $taskExe = [Environment]::ExpandEnvironmentVariables($task.Actions[0].Execute.Trim('"'))
            if ([IO.Path]::IsPathRooted($taskExe) -and [IO.Path]::GetFullPath($taskExe) -ieq $exe) {
                Unregister-ScheduledTask -InputObject $task -Confirm:$false
            }
        }
    } catch {
        Write-Warning "Could not retire the legacy XDesk startup task: $_"
    }
}

Set-XDeskLoginStartup $key $exe ($env:XDESK_STARTUP_ENABLED -eq '1')

# A legacy highest-privilege task is allowed to remove itself.
# Do not ask for elevation from ordinary application startup.
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
if ($principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Remove-XDeskLegacyStartup $exe
}
