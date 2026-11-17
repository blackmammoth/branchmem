# Installs bm and branchmem from the latest release.
#   irm https://raw.githubusercontent.com/blackmammoth/branchmem/main/install.ps1 | iex
# $env:BM_INSTALL_DIR changes where they go.
$ErrorActionPreference = 'Stop'
$repo = 'blackmammoth/branchmem'
$dir = if ($env:BM_INSTALL_DIR) { $env:BM_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\branchmem' }
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$name = "branchmem_windows_$arch.zip"
$base = "https://github.com/$repo/releases/latest/download"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  Invoke-WebRequest "$base/$name" -OutFile (Join-Path $tmp $name) -UseBasicParsing
  Invoke-WebRequest "$base/checksums.txt" -OutFile (Join-Path $tmp 'checksums.txt') -UseBasicParsing
  $want = (Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { $_ -match " $([regex]::Escape($name))$" }) -split ' ' | Select-Object -First 1
  $got = (Get-FileHash (Join-Path $tmp $name) -Algorithm SHA256).Hash.ToLower()
  if (-not $want -or $want -ne $got) { throw "Checksum mismatch for $name. Nothing was installed." }
  Expand-Archive (Join-Path $tmp $name) -DestinationPath $tmp -Force
  New-Item -ItemType Directory -Path $dir -Force | Out-Null
  foreach ($b in 'bm.exe', 'branchmem.exe') { Copy-Item (Join-Path $tmp $b) (Join-Path $dir $b) -Force }
} finally {
  Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($userPath -split ';') -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', "$dir;$userPath", 'User')
  $env:Path = "$dir;$env:Path"
  Write-Host "  Added $dir to your PATH. Open a new terminal to use it everywhere."
}
Write-Host "✓ Installed bm to $dir"
Write-Host "  Run bm inside any git repo to start."
