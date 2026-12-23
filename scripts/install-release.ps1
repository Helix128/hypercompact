[CmdletBinding()]
param(
    [string] $Version,
    [string] $InstallDir = (Join-Path $env:LOCALAPPDATA 'Hypercompact\bin'),
    [switch] $SkipSetup
)

$ErrorActionPreference = 'Stop'

# An antivirus often has a new program open for a moment: try for up to three seconds.
function Move-Program {
    param ([string]$From, [string]$To)
    for ($try = 1; ; $try++) {
        try { Move-Item -LiteralPath $From -Destination $To -Force -ErrorAction Stop; return }
        catch [IO.IOException] { if ($try -ge 60) { throw } }
        Start-Sleep -Milliseconds 50
    }
}

$repo = 'Helix128/hypercompact'
$dest = Join-Path $InstallDir 'hypercomp.exe'
if (Test-Path -LiteralPath $dest) { throw "Already installed at $dest. Run hypercomp update." }
$arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    'X64'   { 'amd64' }
    'Arm64' { 'arm64' }
    default { throw 'Hypercompact requires x64 or ARM64 Windows.' }
}
$openssl = (Get-Command openssl.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
if (!$openssl) {
    $git = Get-Command git.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($git) {
        $candidate = Join-Path (Split-Path (Split-Path $git.Source)) 'usr\bin\openssl.exe'
        if (Test-Path -LiteralPath $candidate -PathType Leaf) { $openssl = $candidate }
    }
}
if (!$openssl) { throw 'OpenSSL with Ed25519 support is required to verify the release. Use OpenSSL 3 or Git for Windows.' }

if (!$Version) {
    $Version = (Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest").tag_name
}
if ($Version -notmatch '^(v[0-9]+\.[0-9]+\.[0-9]+|nightly-[a-f0-9]{40})$') {
    throw "Invalid release tag: $Version"
}

function Write-HexBytes($Path, [string] $Hex) {
    [byte[]] $bytes = for ($i = 0; $i -lt $Hex.Length; $i += 2) {
        [Convert]::ToByte($Hex.Substring($i, 2), 16)
    }
    [IO.File]::WriteAllBytes($Path, $bytes)
}

$archive = "hypercompact_windows_${arch}.tar.gz"
$base = "https://github.com/$repo/releases/download/$Version"
$stage = New-Item -Type Directory -Path (Join-Path ([IO.Path]::GetTempPath()) "hypercompact-$([Guid]::NewGuid())")
try {
    $sums = Join-Path $stage.FullName 'checksums.txt'
    $signature = Join-Path $stage.FullName 'checksums.txt.sig'
    $publicKey = Join-Path $stage.FullName 'key.der'
    $signatureBytes = Join-Path $stage.FullName 'sig.bin'
    Invoke-WebRequest -UseBasicParsing "$base/checksums.txt" -OutFile $sums
    Invoke-WebRequest -UseBasicParsing "$base/checksums.txt.sig" -OutFile $signature
    $hex = [IO.File]::ReadAllText($signature).Trim()
    if ($hex -notmatch '^[0-9a-f]{128}$') { throw 'Invalid Ed25519 signature format.' }

    Write-HexBytes $signatureBytes $hex
    Write-HexBytes $publicKey '302a300506032b6570032100146f302a230c7d7ce5c063de35c8a679938dcb925a065ac73fcd54e8e4d65dfa'
    & $openssl pkeyutl -verify -pubin -inkey $publicKey -keyform DER -rawin -in $sums -sigfile $signatureBytes
    if ($LASTEXITCODE -ne 0) { throw 'Release checksum signature verification failed.' }

    $pattern = '^([0-9a-f]{64})\s+\*?(?:\./)?' + [regex]::Escape($archive) + '$'
    $entry = @(Get-Content -LiteralPath $sums | Select-String -Pattern $pattern)
    if ($entry.Count -ne 1) { throw "Expected one signed checksum for $archive in $Version." }
    $expected = $entry[0].Matches[0].Groups[1].Value
    $archivePath = Join-Path $stage.FullName $archive
    Invoke-WebRequest -UseBasicParsing "$base/$archive" -OutFile $archivePath
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $archivePath).Hash -ne $expected) {
        throw "SHA-256 mismatch for $archive."
    }

    & tar.exe -xzf $archivePath -C $stage.FullName ./hypercomp.exe
    if ($LASTEXITCODE -ne 0) { throw "Could not extract hypercomp.exe from $archive." }
    $null = New-Item -ItemType Directory -Force -Path $InstallDir
    Move-Program (Join-Path $stage.FullName 'hypercomp.exe') $dest

    Write-Host "Installed $dest ($Version)"
    if (!$SkipSetup) {
        & $dest install
        if ($LASTEXITCODE -ne 0) { throw 'Hypercompact installed, but client setup failed.' }
    }
} finally {
    Remove-Item -LiteralPath $stage.FullName -Recurse -Force
}
