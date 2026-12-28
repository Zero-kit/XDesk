$ErrorActionPreference = 'Stop'
$key = 'HKLM:\SOFTWARE\XDesk\VirtualDisplayPackages'
if (-not (Test-Path -LiteralPath $key)) { exit 20 }
$markers = Get-Item -LiteralPath $key
$packages = @(Get-WindowsDriver -Online | Where-Object {
    $_.Driver -match '^oem[0-9]+\.inf$' -and
    [IO.Path]::GetFileName($_.OriginalFileName) -ieq 'MttVDD.inf' -and
    $markers.GetValue($_.Driver) -match '^[0-9A-Fa-f]{64}/[0-9]+$'
} | Where-Object {
    $markerHash, $markerTicks = $markers.GetValue($_.Driver) -split '/'
    $catalog = Join-Path ([IO.Path]::GetDirectoryName($_.OriginalFileName)) 'MttVDD.cat'
    $inf = Get-Item -LiteralPath (Join-Path "$env:SystemRoot\INF" $_.Driver) -ErrorAction SilentlyContinue
    $inf -and $inf.CreationTimeUtc.Ticks.ToString() -eq $markerTicks -and
    (Test-Path -LiteralPath $catalog -PathType Leaf) -and
    (Get-FileHash -LiteralPath $catalog -Algorithm SHA256).Hash -eq $markerHash
})
if ($packages.Count -eq 0) { exit 20 }

# Preflight every managed package before removing any of them. PnPUtil's
# non-forced deletion also refuses a package that becomes bound after this check.
$inUse = @(Get-CimInstance Win32_PnPSignedDriver | ForEach-Object { $_.InfName })
if (@($packages | Where-Object { $_.Driver -in $inUse }).Count -gt 0) { exit 21 }
foreach ($package in $packages) {
    & "$env:SystemRoot\System32\pnputil.exe" /delete-driver $package.Driver
    if ($LASTEXITCODE -ne 0) { exit 22 }
    Remove-ItemProperty -LiteralPath $key -Name $package.Driver
}
