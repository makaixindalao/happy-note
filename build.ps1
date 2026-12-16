# Builds the interface and the programs into the folder "release".
$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$go = Join-Path $root '.tools\go\bin\go.exe'
if (Test-Path $go) {
    $env:GOPATH = Join-Path $root '.tools\gopath'
    $env:GOTOOLCHAIN = 'local'
} else {
    $go = 'go'
}

Push-Location (Join-Path $root 'web')
try {
    if (-not (Test-Path 'node_modules')) {
        npm ci
        if ($LASTEXITCODE) { throw 'npm ci failed' }
    }
    node build.mjs
    if ($LASTEXITCODE) { throw 'the interface was not built' }
} finally { Pop-Location }

$release = Join-Path $root 'release'
if (Test-Path $release) { Remove-Item $release -Recurse -Force }

function Build-Program($os, $arch, $folder, $name, $flags) {
    $env:GOOS = $os; $env:GOARCH = $arch; $env:CGO_ENABLED = '0'
    $target = Join-Path (Join-Path $release $folder) $name
    & $go build -C (Join-Path $root 'kernel') -trimpath -ldflags "-s -w $flags" -o $target .
    if ($LASTEXITCODE) { throw "$os/$arch was not built" }
}

try {
    Build-Program windows amd64 'HappyNote-windows' 'HappyNote.exe' '-H windowsgui'
    Build-Program windows amd64 'HappyNote-windows' 'happynote-server.exe' ''
    Build-Program linux amd64 'happynote-linux-amd64' 'happynote' ''
    Build-Program linux arm64 'happynote-linux-arm64' 'happynote' ''
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
}

Get-ChildItem $release -Directory | ForEach-Object {
    Copy-Item (Join-Path $root 'web\dist') (Join-Path $_.FullName 'web') -Recurse
    Copy-Item (Join-Path $root 'README.md'), (Join-Path $root 'LICENSE') $_.FullName
    Copy-Item (Join-Path $root 'web\vendor\siyuan\THIRD_PARTY_NOTICES.md') $_.FullName
}
Get-ChildItem $release -Recurse -File | Where-Object { $_.Extension -eq '.exe' -or $_.Name -eq 'happynote' } |
    ForEach-Object { '{0}  {1:N1} MB' -f $_.FullName.Substring($release.Length + 1), ($_.Length / 1MB) }
