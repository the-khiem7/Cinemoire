# Regenerates the Windows resource of the app: the icon, the version details and
# the manifest. Output: cmd/cinemoire/rsrc_windows_amd64.syso (committed, picked
# up by "go build" on its own). Needs no install: go-winres runs through "go run"
# at a pinned version.
#
#   pwsh cmd/cinemoire/build/winres.ps1
#
# To change the icon first run: go run ./cmd/cinemoire/build/genicon

$ErrorActionPreference = 'Stop'

# Set once the owner has typed the author name; used for CompanyName and LegalCopyright.
$Author  = 'AUTHOR-PLACEHOLDER'
$Version = '0.1.0'
$Product = "Cin$([char]0xE9)moire" # Cinémoire

$here = $PSScriptRoot
$info = [ordered]@{
    'Comments'         = ''
    'CompanyName'      = $Author
    'FileDescription'  = $Product
    'FileVersion'      = $Version
    'InternalName'     = 'Cinemoire'
    'LegalCopyright'   = $Author
    'LegalTrademarks'  = ''
    'OriginalFilename' = 'Cinemoire.exe'
    'PrivateBuild'     = ''
    'ProductName'      = $Product
    'ProductVersion'   = $Version
    'SpecialBuild'     = ''
}
$spec = [ordered]@{
    # Icon group 3 is the one the window code of the UI library loads for the title bar.
    RT_GROUP_ICON = [ordered]@{ '#3' = [ordered]@{ '0000' = 'app.ico' } }
    RT_MANIFEST   = [ordered]@{ '#1' = [ordered]@{ '0409' = [ordered]@{
        identity            = [ordered]@{ name = 'Cinemoire'; version = "$Version.0" }
        description         = $Product
        'minimum-os'        = 'win7'
        'execution-level'   = 'as invoker'
        'ui-access'         = $false
        'auto-elevate'      = $false
        'dpi-awareness'     = 'per monitor v2'
        'disable-theming'   = $false
        'disable-window-filtering' = $false
        'high-dpi-aware'    = $false
        'long-path-aware'   = $true
    } } }
    RT_VERSION    = [ordered]@{ '#1' = [ordered]@{ '0000' = [ordered]@{
        fixed = [ordered]@{ file_version = "$Version.0"; product_version = "$Version.0" }
        info  = [ordered]@{ '0409' = $info }
    } } }
}
$json = $spec | ConvertTo-Json -Depth 10
[IO.File]::WriteAllText((Join-Path $here 'winres.json'), $json, (New-Object Text.UTF8Encoding $false))

Push-Location $here
try {
    go run github.com/tc-hib/go-winres@v0.3.3 make --in winres.json --arch amd64 --out ../rsrc
    if ($LASTEXITCODE -ne 0) { throw 'go-winres failed' }
} finally { Pop-Location }
