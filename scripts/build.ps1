param([switch]$All)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$previous = @{ CGO_ENABLED = $env:CGO_ENABLED; GOOS = $env:GOOS; GOARCH = $env:GOARCH }
function Build-Target([string]$os, [string]$arch, [string]$output) {
    $fullPath = Join-Path $root $output
    New-Item -ItemType Directory -Path (Split-Path -Parent $fullPath) -Force | Out-Null
    $env:CGO_ENABLED = '0'
    $env:GOOS = $os
    $env:GOARCH = $arch
    Write-Host "Building $os/$arch ..."
    & go build -buildvcs=false -trimpath -tags with_utls '-ldflags=-s -w' -o $fullPath ./cmd/tunoryx
    if ($LASTEXITCODE -ne 0) { throw "Build failed for $os/$arch (exit $LASTEXITCODE)." }
    Write-Host "Built: $fullPath"
}
Push-Location $root
try {
    if (!(Get-Command go -ErrorAction SilentlyContinue)) { throw 'Go 1.26 or newer is required.' }
    & (Join-Path $PSScriptRoot 'install-font.ps1')
    if ($All) {
        foreach ($target in @('linux/amd64','linux/arm64','darwin/amd64','darwin/arm64','windows/amd64')) {
            $os, $arch = $target.Split('/')
            $name = if ($os -eq 'windows') { 'tunoryx.exe' } else { 'tunoryx' }
            Build-Target $os $arch "dist/$os-$arch/$name"
        }
    } else {
        $os = & go env GOHOSTOS
        if ($LASTEXITCODE -ne 0) { throw 'Unable to determine Go host OS.' }
        $arch = & go env GOHOSTARCH
        if ($LASTEXITCODE -ne 0) { throw 'Unable to determine Go host architecture.' }
        $name = if ($os -eq 'windows') { 'tunoryx.exe' } else { 'tunoryx' }
        Build-Target $os $arch $name
    }
} finally {
    foreach ($key in $previous.Keys) { [Environment]::SetEnvironmentVariable($key, $previous[$key], 'Process') }
    Pop-Location
}
