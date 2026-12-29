# Exercise registration and migration without touching the registry or Task Scheduler.
$ErrorActionPreference = 'Stop'
$root = Join-Path $PSScriptRoot '../client/src-tauri'
$source = Join-Path $root 'src/windows_autostart.ps1'
$tokens = $null
$issues = $null
$script = [System.Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$issues)
if ($issues) { throw ($issues -join ', ') }
foreach ($definition in $script.FindAll({
    param($node)
    $node -is [System.Management.Automation.Language.FunctionDefinitionAst]
}, $false)) {
    . ([scriptblock]::Create($definition.Extent.Text))
}

$state = @{ Value=$null; Task=$null; Removed=0 }
function Test-Path { $true }
function New-ItemProperty { param($LiteralPath, $Name, $Value, $PropertyType, [switch]$Force) $state.Value = $Value }
function Get-ItemProperty { param($LiteralPath, $Name) $state.Value }
function Remove-ItemProperty { param($LiteralPath, $Name) $state.Value = $null }
function Get-ScheduledTask { $state.Task }
function Unregister-ScheduledTask { param($InputObject, [switch]$Confirm) $state.Removed++ }

$exe = Join-Path ([IO.Path]::GetTempPath()) 'XDesk Install/xdesk-client.exe'
Set-XDeskLoginStartup 'HKCU:\Test' $exe $true
if ($state.Value -ne ('"' + $exe + '" --login-autostart')) { throw 'Unexpected Run command.' }
Set-XDeskLoginStartup 'HKCU:\Test' $exe $false
if ($null -ne $state.Value) { throw 'Disabled startup left a Run entry.' }

$state.Task = @{ Actions=@(@{ Execute=$exe; Arguments='--autostart' }) }
Remove-XDeskLegacyStartup $exe
$state.Task.Actions[0].Execute = Join-Path ([IO.Path]::GetTempPath()) 'Other Install/xdesk-client.exe'
Remove-XDeskLegacyStartup $exe
$state.Task.Actions[0].Execute = $exe
$state.Task.Actions[0].Arguments = '--unrelated'
Remove-XDeskLegacyStartup $exe
if ($state.Removed -ne 1) { throw 'Legacy cleanup affected an unrelated scheduled task.' }

[xml]$manifest = Get-Content -Raw (Join-Path $root 'windows/client.manifest')
$privilege = $manifest.SelectSingleNode("//*[local-name()='requestedExecutionLevel']")
$dpi = $manifest.SelectSingleNode("//*[local-name()='dpiAwareness']")
$os = $manifest.SelectSingleNode("//*[local-name()='supportedOS']")
if ($privilege.level -ne 'asInvoker' -or $dpi.InnerText -ne 'PerMonitorV2,PerMonitor' -or
    $os.Id -ne '{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}') {
    throw 'Missing required Windows manifest settings.'
}
Write-Output 'Windows startup registration and manifest checks passed.'
