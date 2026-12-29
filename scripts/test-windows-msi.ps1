# Read the built MSI through Windows Installer without installing it.
param([Parameter(Mandatory)][string]$Path)
$ErrorActionPreference = 'Stop'

function Invoke-MsiMethod($object, $name, [object[]]$arguments) {
    $object.GetType().InvokeMember($name, 'InvokeMethod', $null, $object, $arguments)
}

function Read-MsiTable($database, $sql) {
    $view = Invoke-MsiMethod $database OpenView @($sql)
    # Keep COM's empty return values out of the function's output stream.
    $null = Invoke-MsiMethod $view Execute @()
    $result = @{}
    try {
        while ($null -ne ($record = Invoke-MsiMethod $view Fetch @())) {
            $name = $record.GetType().InvokeMember('StringData', 'GetProperty', $null, $record, @(1))
            $value = $record.GetType().InvokeMember('StringData', 'GetProperty', $null, $record, @(2))
            $result[$name] = $value
        }
    } finally {
        $null = Invoke-MsiMethod $view Close @()
    }
    return $result
}

$package = (Resolve-Path -LiteralPath $Path).Path
$installer = New-Object -ComObject WindowsInstaller.Installer
$database = Invoke-MsiMethod $installer OpenDatabase @($package, 0)
$properties = Read-MsiTable $database 'SELECT `Property`, `Value` FROM `Property`'
$config = Get-Content -Raw (Join-Path $PSScriptRoot '../client/src-tauri/tauri.conf.json') | ConvertFrom-Json
if ($properties.ProductVersion -ne $config.bundle.windows.wix.version) {
    throw "Unexpected MSI ProductVersion $($properties.ProductVersion)."
}

$sequence = Read-MsiTable $database 'SELECT `Action`, `Sequence` FROM `InstallExecuteSequence`'
$requiredOrder = 'InstallInitialize', 'XDeskRollbackUpgrade', 'XDeskPrepareUpgrade', 'InstallExecute',
    'RemoveExistingProducts', 'ProcessComponents', 'InstallFiles', 'XDeskCommitUpgrade', 'InstallFinalize'
$previous = 0
foreach ($action in $requiredOrder) {
    if (!$sequence.ContainsKey($action)) { throw "Missing MSI action $action in InstallExecuteSequence." }
    $position = [int]$sequence[$action]
    if ($position -le $previous) { throw "Unexpected MSI sequence for ${action}: $position, must follow $previous." }
    $previous = $position
}

$types = Read-MsiTable $database 'SELECT `Action`, `Type` FROM `CustomAction`'
# EXE from the Binary table, in-script execution, no impersonation, optional mode bits.
foreach ($name in 'XDeskPrepareUpgrade', 'XDeskRollbackUpgrade', 'XDeskCommitUpgrade') {
    $mode = switch ($name) {
        'XDeskPrepareUpgrade' { 0 }
        'XDeskRollbackUpgrade' { 0x100 -bor 0x40 }
        'XDeskCommitUpgrade' { 0x200 -bor 0x40 }
    }
    if ([int]$types[$name] -ne (0xC02 -bor $mode)) { throw "Unexpected MSI custom action type for $name." }
}
Write-Output "Verified MSI upgrade sequencing and ProductVersion for $package."
