$ErrorActionPreference = 'Stop'
$exe = [IO.Path]::GetFullPath($env:XDESK_STARTUP_EXE)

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

# A legacy highest-privilege task is allowed to remove itself.
# Do not ask for elevation from ordinary application startup.
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
if ($principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Remove-XDeskLegacyStartup $exe
}
