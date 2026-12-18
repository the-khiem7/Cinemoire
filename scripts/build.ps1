# Builds the one-file Windows app: dist/Cinemoire.exe, with no console window,
# the version stamped, and the icon and file details from the committed .syso.
#
#   pwsh scripts/build.ps1
#
# Prints the size and the SHA-256 of the result. dist/ is not tracked by git.

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$version = '0.1.1'

Push-Location $root
try {
    New-Item -ItemType Directory -Force -Path dist | Out-Null
    go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$version" -o dist/Cinemoire.exe ./cmd/cinemoire
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
    $exe = Get-Item dist/Cinemoire.exe
    $hash = (Get-FileHash -Algorithm SHA256 -Path $exe.FullName).Hash.ToLower()
    '{0}  {1:N0} bytes ({2:N1} MB)' -f 'dist/Cinemoire.exe', $exe.Length, ($exe.Length / 1MB)
    "SHA-256  $hash"
} finally { Pop-Location }
