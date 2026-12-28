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
    $mock.Trace += 'P'
    if ($scenario -eq 'cleanupFailed') { throw 'process cleanup failed' }
}

function Stop-Process {}

function Test-Update($scenario, $status, $code, $trace, [switch]$Restore) {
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
    $mock | Add-Member ScriptMethod WaitForStatus {
        param($target, $timeout)
        if ($timeout.TotalSeconds -le 0) { throw 'missing timeout' }
        if ($target -eq 'Running') { $this.Trace += 'R' }
        if ($target -eq 'Stopped') { $this.Trace += 'S' }
        if ($scenario -eq 'startTimeout') { throw 'start timeout' }
        if ($scenario -eq 'stopTimeout' -and $this.Trace -eq '-S') { throw 'stop timeout' }
        $this.Status = $target
    }
    try {
        & $prepare -Restore:$Restore | Out-Null
        $result = $LASTEXITCODE
    } catch {
        $result = 1
        $reason = $_.Exception.Message
    }
    if ($result -ne $code -or $mock.Trace -ne $trace) {
        throw "$scenario ($status) expected $code/$trace, got $result/$($mock.Trace) $reason"
    }
}

$oldDir = $env:XDESK_INSTDIR
try {
    $env:XDESK_INSTDIR = $directory
    Test-Update missing '' 0 'PPPP'
    Test-Update other Running 0 'PPPP'
    Test-Update normal Stopped 0 'SPPPP'
    Test-Update normal StopPending 0 'SPPPP'
    Test-Update normal Running 10 '-SPPPP'
    Test-Update resources StartPending 10 'R-SPPPP'
    Test-Update denied Running 1 '-'
    Test-Update stopTimeout Running 1 '-SS+R'
    Test-Update cleanupFailed Running 1 '-SP+R'
    Test-Update normal Stopped 0 '+R' -Restore
    Test-Update normal Running 0 'R' -Restore
    Test-Update other Stopped 1 '' -Restore
    Test-Update missing '' 1 '' -Restore
    Test-Update startTimeout Stopped 1 '+R' -Restore
    Write-Output 'Windows update service checks passed.'
} finally {
    $env:XDESK_INSTDIR = $oldDir
}
