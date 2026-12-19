# butterflyNET installer for Windows. Run in PowerShell as administrator.
# Downloads butterflynet for this computer from the latest GitHub release,
# checks it against SHA256SUMS from the same release and starts it.
$ErrorActionPreference = 'Stop'
$repo = 'Gosha4len/butterflynet'
$base = "https://github.com/$repo/releases/latest/download"

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { Write-Host 'Open PowerShell as administrator and run the command again.'; exit 1 }

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$file = "butterflynet-windows-$arch.exe"
$dir = Join-Path $env:TEMP ("butterflynet-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $dir | Out-Null
try {
  Write-Host "butterflyNET: downloading $file"
  $ProgressPreference = 'SilentlyContinue'
  Invoke-WebRequest -UseBasicParsing -Uri "$base/$file" -OutFile "$dir\$file"
  Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile "$dir\SHA256SUMS"
  $want = (Get-Content "$dir\SHA256SUMS" | Where-Object { ($_ -split '\s+')[1] -eq $file } | ForEach-Object { ($_ -split '\s+')[0] })
  $got = (Get-FileHash -Algorithm SHA256 "$dir\$file").Hash.ToLower()
  if (-not $want -or $want.ToLower() -ne $got) {
    Write-Host 'The checksum does not match: the file was damaged or replaced. Nothing was installed.'
    exit 1
  }
  Write-Host 'Checksum OK'
  & "$dir\$file" @args
} finally {
  Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
}
