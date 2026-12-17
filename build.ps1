# Builds the interface and the programs into the folder "release", and packs
# each program into an archive for a GitHub release, which install.sh and
# install.ps1 download.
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
    # Each Windows architecture needs its kernel\rsrc_windows_<arch>.syso (icon,
    # manifest), made from kernel\winres by go-winres.
    foreach ($arch in 'amd64', '386', 'arm64') {
        Build-Program windows $arch "HappyNote-windows-$arch" 'HappyNote.exe' '-H windowsgui'
        Build-Program windows $arch "HappyNote-windows-$arch" 'happynote-server.exe' ''
    }
    foreach ($arch in 'amd64', 'arm64') {
        Build-Program linux $arch "happynote-linux-$arch" 'happynote' ''
        # No window on macOS: the program serves the notes to the browser.
        Build-Program darwin $arch "happynote-macos-$arch" 'happynote' ''
    }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
}

Get-ChildItem $release -Directory | ForEach-Object {
    Copy-Item (Join-Path $root 'web\dist') (Join-Path $_.FullName 'web') -Recurse
    Copy-Item (Join-Path $root 'README.md'), (Join-Path $root 'LICENSE') $_.FullName
    Copy-Item (Join-Path $root 'web\vendor\siyuan\THIRD_PARTY_NOTICES.md') $_.FullName
}

# Archives. Windows' own tar (bsdtar) writes the zip, and the tar.gz from an
# mtree list, because files on Windows have no modes: the list makes the
# program executable and nothing writable by others.
$tar = if ($env:SystemRoot) { Join-Path $env:SystemRoot 'System32\tar.exe' } else { 'tar' }

function ConvertTo-MtreePath([string]$path) {
    $out = [Text.StringBuilder]::new()
    foreach ($b in [Text.Encoding]::UTF8.GetBytes($path)) {
        if (($b -ge 0x61 -and $b -le 0x7a) -or ($b -ge 0x41 -and $b -le 0x5a) -or ($b -ge 0x30 -and $b -le 0x39) -or '/._-+,@~'.IndexOf([char]$b) -ge 0) {
            [void]$out.Append([char]$b)
        } else {
            [void]$out.Append('\' + [Convert]::ToString($b, 8).PadLeft(3, '0'))
        }
    }
    $out.ToString()
}

Push-Location $release
try {
    foreach ($folder in Get-ChildItem -Directory) {
        $name = $folder.Name
        if ($name -like '*-windows-*') {
            & $tar -a -cf "$name.zip" $name
        } else {
            $spec = [Collections.Generic.List[string]]@('#mtree', '/set uid=0 gid=0 uname=root gname=root', "$(ConvertTo-MtreePath $name) type=dir mode=0755")
            foreach ($item in Get-ChildItem $name -Recurse) {
                $path = ConvertTo-MtreePath $item.FullName.Substring($release.Length + 1).Replace('\', '/')
                if ($item.PSIsContainer) {
                    $spec.Add("$path type=dir mode=0755")
                } else {
                    $mode = if ($item.Name -eq 'happynote') { '0755' } else { '0644' }
                    $spec.Add("$path type=file mode=$mode contents=$path")
                }
            }
            [IO.File]::WriteAllText((Join-Path $release "$name.mtree"), ($spec -join "`n") + "`n")
            & $tar -czf "$name.tar.gz" "@$name.mtree"
            Remove-Item "$name.mtree"
        }
        if ($LASTEXITCODE) { throw "$name was not packed" }
    }
    $sums = Get-ChildItem -File | Where-Object { $_.Name -match '\.(zip|tar\.gz)$' } |
        ForEach-Object { '{0}  {1}' -f (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower(), $_.Name }
    [IO.File]::WriteAllText((Join-Path $release 'SHA256SUMS'), ($sums -join "`n") + "`n")
} finally { Pop-Location }

Get-ChildItem $release -Recurse -File |
    Where-Object { $_.Extension -eq '.exe' -or $_.Name -eq 'happynote' -or $_.Name -match '\.(zip|tar\.gz)$' } |
    ForEach-Object { '{0}  {1:N1} MB' -f $_.FullName.Substring($release.Length + 1), ($_.Length / 1MB) }
