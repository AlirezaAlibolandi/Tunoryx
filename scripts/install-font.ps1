$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$target = Join-Path $root 'cmd/tunoryx/web'
function Test-FontFiles([string]$directory) {
    $font = Join-Path $directory 'vazirmatn.woff2'
    $license = Join-Path $directory 'vazirmatn-OFL.txt'
    if (!(Test-Path -LiteralPath $font -PathType Leaf) -or !(Test-Path -LiteralPath $license -PathType Leaf)) { return $false }
    $bytes = [System.IO.File]::ReadAllBytes($font)
    return ($bytes.Length -ge 48 -and [System.Text.Encoding]::ASCII.GetString($bytes, 0, 4) -eq 'wOF2' -and (Get-Content -LiteralPath $license -Raw) -match 'SIL OPEN FONT LICENSE')
}
if (Test-FontFiles $target) {
    Write-Host 'Vazirmatn is already installed.'
    return
}
$temp = Join-Path ([System.IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $temp | Out-Null
try {
    $installed = $false
    foreach ($base in @('https://raw.githubusercontent.com/rastikerdar/vazirmatn/v33.003', 'https://cdn.jsdelivr.net/gh/rastikerdar/vazirmatn@v33.003')) {
        try {
            Invoke-WebRequest -UseBasicParsing -TimeoutSec 60 -Uri "$base/fonts/webfonts/Vazirmatn%5Bwght%5D.woff2" -OutFile (Join-Path $temp 'vazirmatn.woff2')
            Invoke-WebRequest -UseBasicParsing -TimeoutSec 60 -Uri "$base/OFL.txt" -OutFile (Join-Path $temp 'vazirmatn-OFL.txt')
            if (!(Test-FontFiles $temp)) { throw 'Invalid WOFF2 or OFL file.' }
            Copy-Item -LiteralPath (Join-Path $temp 'vazirmatn-OFL.txt') -Destination $target -Force
            Copy-Item -LiteralPath (Join-Path $temp 'vazirmatn.woff2') -Destination $target -Force
            $installed = $true
            break
        } catch {
            Write-Warning "Font source failed: $base ($($_.Exception.Message))"
        }
    }
    if (!$installed) { throw 'Vazirmatn installation failed. Check network access or install the official WOFF2 and OFL files in cmd/tunoryx/web.' }
    Write-Host 'Vazirmatn installed.'
} finally {
    Remove-Item -LiteralPath $temp -Recurse -Force
}
