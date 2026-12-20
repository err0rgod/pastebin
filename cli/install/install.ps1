#Requires -Version 5.1
# Install the cpaste CLI from the latest GitHub release (Windows).
# CPASTE_RELEASE_BASE overrides the download base (testing, mirrors).
$ErrorActionPreference = 'Stop'

# Windows PowerShell 5.1 on .NET Framework older than 4.7 defaults to TLS
# 1.0/1.1, which GitHub rejects. Force TLS 1.2 for the downloads below.
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$base = if ($env:CPASTE_RELEASE_BASE) { $env:CPASTE_RELEASE_BASE } else { 'https://github.com/err0rgod/pastebin/releases/latest/download' }

switch ($env:PROCESSOR_ARCHITECTURE) {
  'AMD64' { $arch = 'amd64' }
  'ARM64' { $arch = 'arm64' }
  default { Write-Error "cpaste: unsupported architecture: $env:PROCESSOR_ARCHITECTURE"; exit 1 }
}

$asset = "cpaste-windows-$arch.exe"
$dir = Join-Path $env:LOCALAPPDATA 'Programs\cpaste'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$bin = Join-Path $dir 'cpaste.exe'

$tmpDir = [IO.Path]::GetTempPath()
$tmp = Join-Path $tmpDir $asset

Write-Host "Downloading $asset"
Invoke-WebRequest -UseBasicParsing -Uri "$base/$asset" -OutFile $tmp

# Verify the checksum when the sums file downloads; tolerate its absence.
$sums = Join-Path $tmpDir 'cpaste-sha256sums.txt'
Remove-Item $sums -Force -ErrorAction SilentlyContinue
try {
  Invoke-WebRequest -UseBasicParsing -Uri "$base/sha256sums.txt" -OutFile $sums
  $haveSums = $true
} catch {
  $haveSums = $false
}
if ($haveSums) {
  $want = $null
  foreach ($line in Get-Content $sums) {
    $parts = $line.Trim() -split '\s+'
    if ($parts.Count -ge 2 -and $parts[1].TrimStart('*') -eq $asset) {
      $want = $parts[0].ToLower()
      break
    }
  }
  if (-not $want) { throw "cpaste: $asset is not in sha256sums.txt" }
  $got = (Get-FileHash -Algorithm SHA256 -Path $tmp).Hash.ToLower()
  if ($want -ne $got) { throw "cpaste: checksum mismatch for $asset" }
  Write-Host "Checksum verified"
} else {
  Write-Host "sha256sums.txt not found; skipping checksum verification"
}

Move-Item -Force $tmp $bin

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$inPath = $false
if ($userPath) {
  foreach ($p in $userPath -split ';') {
    if ($p.TrimEnd('\') -ieq $dir.TrimEnd('\')) { $inPath = $true; break }
  }
}
if (-not $inPath) {
  $newPath = if ($userPath) { $userPath.TrimEnd(';') + ';' + $dir } else { $dir }
  [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
  Write-Host "Added $dir to the user PATH. Restart your terminal to use cpaste."
}

Write-Host "Installed $bin"
& $bin --version
# powershell -File does not propagate a native command's exit code, so check
# the version run explicitly. throw (not exit) because the documented install
# path is `irm ... | iex`, where exit would close the user's shell.
if ($LASTEXITCODE -ne 0) { throw "cpaste --version failed with exit code $LASTEXITCODE" }
