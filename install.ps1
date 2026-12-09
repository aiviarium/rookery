# Installs the rookery CLI on Windows: the release's rookery-windows-amd64.exe,
# checked against the release's SHA256SUMS, into
# %LOCALAPPDATA%\Programs\rookery (or ROOKERY_INSTALL_DIR). Servers and hosts
# run on Linux; on Windows rookery is the CLI that reaches them.
#
#   irm https://forge.helight.dev/api/packages/aiviarium/generic/rookery/latest/install.ps1 | iex
#
# ROOKERY_VERSION picks a release tag such as v0.7.0 (default: the latest).
# ROOKERY_DOWNLOAD_URL takes the files from another place than the release.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

$asset = 'rookery-windows-amd64.exe'
$dir = if ($env:ROOKERY_INSTALL_DIR) { $env:ROOKERY_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\rookery' }
$version = if ($env:ROOKERY_VERSION) { $env:ROOKERY_VERSION } else { 'latest' }

function Fail([string] $message) {
    Write-Host "install: $message" -ForegroundColor Red
    # Not exit: the script runs inside the caller's PowerShell, which exit would close.
    throw "install: $message"
}

if (-not [Environment]::Is64BitOperatingSystem -or $env:PROCESSOR_ARCHITECTURE -eq 'ARM64') {
    Fail 'there is a release for 64-bit x86 Windows only'
}

$url = if ($env:ROOKERY_DOWNLOAD_URL) {
    $env:ROOKERY_DOWNLOAD_URL.TrimEnd('/')
} else {
    # The releases: a Forgejo generic package, whose versions are the tags; latest/latest names the newest.
    $base = 'https://forge.helight.dev/api/packages/aiviarium/generic/rookery'
    if ($version -eq 'latest') {
        try { $version = (Invoke-WebRequest -UseBasicParsing -TimeoutSec 60 -Uri "$base/latest/latest").Content.Trim() } catch { Fail "could not read $base/latest/latest" }
    }
    "$base/$version"
}

$work = Join-Path ([IO.Path]::GetTempPath()) ("rookery-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $work | Out-Null
try {
    $exe = Join-Path $work $asset
    $sums = Join-Path $work 'SHA256SUMS'
    try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 600 -Uri "$url/$asset" -OutFile $exe } catch { Fail "could not download $url/$asset" }
    try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 60 -Uri "$url/SHA256SUMS" -OutFile $sums } catch { Fail "could not download $url/SHA256SUMS" }
    $want = $null
    foreach ($line in Get-Content $sums) {
        $f = $line.Trim() -split '\s+'
        if ($f.Count -ge 2 -and $f[1].TrimStart('*') -eq $asset) { $want = $f[0]; break }
    }
    if (-not $want) { Fail "SHA256SUMS names no $asset" }
    if ((Get-FileHash -Algorithm SHA256 $exe).Hash -ne $want.ToUpper()) { Fail "$asset does not match its SHA-256 in SHA256SUMS" }
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $program = Join-Path $dir 'rookery.exe'
    Copy-Item -Force $exe $program
} finally {
    Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}

$said = try { & $program --version } catch { 'rookery' }
Write-Host "Installed $said as $program"
$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if (-not (($path -split ';') -contains $dir)) {
    Write-Host "Add $dir to your Path to run it as rookery:"
    Write-Host "  [Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';$dir', 'User')"
}
Write-Host 'Next: rookery server install root@ADDRESS sets up a server; rookery login --hub URL --pin PIN signs in to one.'
