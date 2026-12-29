# Runs on Windows PowerShell or pwsh. No real processes or services are touched.
$ErrorActionPreference = 'Stop'
$prepare = Join-Path $PSScriptRoot '../client/src-tauri/src/prepare_windows_update.ps1'
$directory = Join-Path ([IO.Path]::GetTempPath()) 'XDesk Test'

function Get-Service {
    param($Name)
    if ($Name -ne 'XDeskHostService') { throw 'Unexpected service name' }
    if ($scenario -ne 'missing') { return $mock }
}

function Get-CimInstance {
    $path = switch ($scenario) {
        'other' { Join-Path $directory 'old/xdesk-host.exe' }
        'resources' { Join-Path $directory 'resources/xdesk-host.exe' }
        default { Join-Path $directory 'xdesk-host.exe' }
    }
    return @{ PathName = '"'+$path+'" -service' }
}

function Get-Process {
    param($Name)
    $mock.Trace += 'P'
    if ($scenario -eq 'cleanupFailed') { throw 'process cleanup failed' }
    if ($scenario -notin 'processExit', 'processTimeout' -or $Name -ne 'xdesk-host') { return }

    $process = [pscustomobject]@{ Path=(Join-Path $directory "$Name.exe"); HasExited=$false }
    $process | Add-Member ScriptMethod WaitForExit {
        param($milliseconds)
        if ($milliseconds -lt 0 -or $milliseconds -gt 5000) { throw 'invalid process timeout' }
        $mock.Trace += 'W'
        return $scenario -ne 'processTimeout'
    }
    $process
}

function Stop-Process {
    param($InputObject, [switch]$Force)
    if ($InputObject.Path -ne (Join-Path $directory 'xdesk-host.exe') -or -not $Force) {
        throw 'Stopped an unrelated process'
    }
    $mock.Trace += 'K'
}

function Test-Path { $null -ne $journalState.Entry }
function New-Item { $journalState.Entry = @{} }
function Set-ItemProperty { param($LiteralPath, $Name, $Value) $journalState.Entry[$Name] = $Value }
function Get-ItemProperty { $journalState.Entry }
function Remove-Item { $journalState.Entry = $null }

function Test-Update($scenario, $status, $code, $trace, [switch]$Restore, [switch]$Paused, [switch]$Msi) {
    $mock = [pscustomobject]@{ Status=$status; Trace='' }
    $mock | Add-Member ScriptMethod Stop {
        $this.Trace += '-'
        if ($scenario -eq 'denied') { throw 'access denied' }
        $this.Status = 'StopPending'
    }
    $mock | Add-Member ScriptMethod Start {
        $this.Trace += '+'
        $this.Status = 'StartPending'
    }
    $mock | Add-Member ScriptMethod Pause {
        $this.Trace += '~'
        $this.Status = 'PausePending'
    }
    $mock | Add-Member ScriptMethod Continue {
        $this.Trace += '^'
        $this.Status = 'ContinuePending'
    }
    $mock | Add-Member ScriptMethod WaitForStatus {
        param($target, $timeout)
        if ($timeout.TotalSeconds -le 0) { throw 'missing timeout' }
        if ($target -eq 'Running') { $this.Trace += 'R' }
        if ($target -eq 'Stopped') { $this.Trace += 'S' }
        if ($target -eq 'Paused') { $this.Trace += 'A' }
        if ($scenario -eq 'startTimeout') { throw 'start timeout' }
        if ($scenario -eq 'stopTimeout' -and $this.Trace -eq '-S') { throw 'stop timeout' }
        $this.Status = $target
    }
    try {
        & $prepare -Restore:$Restore -Paused:$Paused -Msi:$Msi | Out-Null
        $result = $LASTEXITCODE
    } catch {
        $result = 1
        $reason = $_.Exception.Message
    }
    if ($result -ne $code -or $mock.Trace -ne $trace) {
        throw "$scenario ($status) expected $code/$trace, got $result/$($mock.Trace) $reason"
    }
}

$journalState = @{ Entry=$null }
$oldDir = $env:XDESK_INSTDIR
$oldProduct = $env:XDESK_MSI_PRODUCT
try {
    $env:XDESK_INSTDIR = $directory
    $env:XDESK_MSI_PRODUCT = '{d4671f38-f46d-4041-befa-94826dfea6cd}'
    Test-Update missing '' 0 'PPPP'
    Test-Update other Running 0 'PPPP'
    Test-Update normal Stopped 0 'PPPP'
    Test-Update normal StopPending 0 'SPPPP'
    Test-Update normal Running 10 '-SPPPP'
    Test-Update resources StartPending 10 'R-SPPPP'
    Test-Update denied Running 1 '-'
    Test-Update stopTimeout Running 1 '-SS+R'
    Test-Update cleanupFailed Running 1 '-SP+R'
    Test-Update normal Paused 11 '-SPPPP'
    Test-Update normal PausePending 11 'A-SPPPP'
    Test-Update normal ContinuePending 10 'R-SPPPP'
    Test-Update processExit Running 10 '-SPPPKWP'
    Test-Update processTimeout Running 1 '-SPPPKW+R'
    Test-Update normal Stopped 0 '+R' -Restore
    Test-Update normal Running 0 '' -Restore
    Test-Update normal Stopped 0 '+R~A' -Restore -Paused
    Test-Update normal Paused 0 '^R' -Restore
    Test-Update other Stopped 1 '' -Restore
    Test-Update missing '' 1 '' -Restore
    Test-Update startTimeout Stopped 1 '+R' -Restore
    Test-Update normal Paused 0 '-SPPPP' -Msi
    if ($journalState.Entry.ServiceState -ne 'Paused') { throw 'MSI did not preserve paused state' }
    Test-Update normal Stopped 0 '+R~A' -Msi -Restore
    if ($journalState.Entry) { throw 'MSI did not clear the service journal after restore' }

    Test-Update cleanupFailed Running 1 '-SP' -Msi
    if ($journalState.Entry.ServiceState -ne 'Running') { throw 'MSI did not retain its rollback record' }
    Test-Update normal Stopped 0 '+R' -Msi -Restore
    Test-Update normal Stopped 0 'PPPP' -Msi
    Test-Update normal Stopped 0 '' -Msi -Restore
    Write-Output 'Windows update service checks passed.'
} finally {
    $env:XDESK_INSTDIR = $oldDir
    $env:XDESK_MSI_PRODUCT = $oldProduct
}
