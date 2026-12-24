$ErrorActionPreference = 'Stop'
# Elevate only the embedded, fixed installer. The renderer supplies no arguments.
$install = {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    switch ($arch) {
        'AMD64' { $target = 'x64'; $hash = '9238068c6288e05445381e7bfb111d71e1a554d44f5f9293d5156d181c83c066' }
        'ARM64' { $target = 'ARM64'; $hash = '7cab01391c58219fd37d04d01114a1f9b55241c321b3b0b074ffbaa3868c2274' }
        default { exit 11 }
    }
    $root = Join-Path ([Environment]::GetFolderPath('ProgramFiles')) ('XDesk-VDD-' + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $root | Out-Null
    try {
        $zip = Join-Path $root 'vdd.zip'
        [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
        Invoke-WebRequest -UseBasicParsing -TimeoutSec 90 -Uri "https://github.com/VirtualDrivers/Virtual-Display-Driver/releases/download/26.12.3/VirtualDisplayDriver-$target.Driver.Only.zip" -OutFile $zip
        if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ne $hash) { throw 'SHA256' }
        $driver = Join-Path $root 'driver'
        Expand-Archive -LiteralPath $zip -DestinationPath $driver
        $sig = Get-AuthenticodeSignature -LiteralPath (Join-Path $driver 'MttVDD.cat')
        if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.Subject -notmatch '(^|,\s*)CN=SignPath Foundation(,|$)') { throw 'Signature' }
        $before = @(Get-WindowsDriver -Online | Where-Object {
            [IO.Path]::GetFileName($_.OriginalFileName) -ieq 'MttVDD.inf'
        } | ForEach-Object { $_.Driver })
        $catalogHash = (Get-FileHash -LiteralPath (Join-Path $driver 'MttVDD.cat') -Algorithm SHA256).Hash
        & "$env:SystemRoot\System32\pnputil.exe" /add-driver (Join-Path $driver 'MttVDD.inf')
        if ($LASTEXITCODE -ne 0) { throw 'DriverStore' }

        # Only claim newly staged packages with the same signed catalog.
        $packages = @(Get-WindowsDriver -Online | Where-Object {
            $_.Driver -match '^oem[0-9]+\.inf$' -and $_.Driver -notin $before -and
            [IO.Path]::GetFileName($_.OriginalFileName) -ieq 'MttVDD.inf'
        } | Where-Object {
            $storedCatalog = Join-Path ([IO.Path]::GetDirectoryName($_.OriginalFileName)) 'MttVDD.cat'
            (Test-Path -LiteralPath $storedCatalog -PathType Leaf) -and
            (Get-FileHash -LiteralPath $storedCatalog -Algorithm SHA256).Hash -eq $catalogHash
        })
        if ($packages.Count -eq 1) {
            $key = 'HKLM:\SOFTWARE\XDesk\VirtualDisplayPackages'
            if (-not (Test-Path -LiteralPath $key)) { New-Item -Path $key | Out-Null }
            $inf = Get-Item -LiteralPath (Join-Path "$env:SystemRoot\INF" $packages[0].Driver)
            $marker = "$catalogHash/$($inf.CreationTimeUtc.Ticks)"
            New-ItemProperty -LiteralPath $key -Name $packages[0].Driver -Value $marker -PropertyType String -Force | Out-Null
        }
    } finally {
        Remove-Item -LiteralPath $root -Recurse -Force
    }
}
$encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($install.ToString()))
$process = Start-Process -FilePath "$PSHOME\powershell.exe" -Verb RunAs -Wait -PassThru -ArgumentList "-NoProfile -NonInteractive -EncodedCommand $encoded"
exit $process.ExitCode
