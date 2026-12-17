# Happy Note 一键安装（Windows 10/11，x64 / x86 / ARM64）。在 PowerShell 里运行：
#
#   irm https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.ps1 | iex
#
# 装到 %LOCALAPPDATA%\Programs\HappyNote，不需要管理员权限；创建开始菜单和桌面快捷方式，
# 可以在“设置 → 应用”里卸载。再运行一次就是升级，笔记不受影响。
#
# 带参数运行（也可以用环境变量 HAPPYNOTE_VERSION、HAPPYNOTE_DIR）：
#
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.ps1))) -Version v0.1.0
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.ps1))) -Uninstall
#
# This file is UTF-8 without a byte order mark, which irm reads correctly; Windows
# PowerShell 5.1 would misread it if run with -File.
param(
    [string]$Version = $env:HAPPYNOTE_VERSION,
    [string]$InstallDir = $env:HAPPYNOTE_DIR,
    [switch]$Uninstall
)

# In a script block, so that nothing but the parameters stays in the session iex runs in.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar slows downloads many times over

    $repo = 'makaixindalao/happy-note'
    # The system's own architecture: this PowerShell may run as x86, or emulated as x64 on ARM.
    $machine = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment').PROCESSOR_ARCHITECTURE
    $arch = @{ AMD64 = 'amd64'; ARM64 = 'arm64'; x86 = '386' }[$machine]
    if (-not $arch) { throw "不支持这种处理器：$machine" }
    $asset = "HappyNote-windows-$arch.zip"
    if (-not $Version) { $Version = 'latest' }
    if ($Version -match '^\d') { $Version = "v$Version" }
    if (-not $InstallDir) { $InstallDir = Join-Path $env:LOCALAPPDATA 'Programs\HappyNote' }
    $InstallDir = [IO.Path]::GetFullPath($InstallDir)
    $exe = Join-Path $InstallDir 'HappyNote.exe'
    $startMenuLink = Join-Path ([Environment]::GetFolderPath('Programs')) 'Happy Note.lnk'
    $desktopLink = Join-Path ([Environment]::GetFolderPath('Desktop')) 'Happy Note.lnk'
    $uninstallKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\HappyNote'

    # Saved next to the program, for "Settings → Apps" and -Uninstall.
    $uninstaller = @'
param([string]$Dir = $PSScriptRoot, [switch]$Pause)
$ErrorActionPreference = 'Stop'
try {
    for ($i = 0; ; $i++) {
        $running = Get-Process -Name HappyNote, happynote-server -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -and $_.Path.StartsWith($Dir, [StringComparison]::OrdinalIgnoreCase) }
        if (-not $running) { break }
        if ($i -eq 0) { Write-Host '请先关闭 Happy Note，等待中……' -ForegroundColor Yellow }
        if ($i -ge 120) { throw 'Happy Note 还在运行，关闭后再卸载' }
        Start-Sleep -Seconds 1
    }
    foreach ($link in (Join-Path ([Environment]::GetFolderPath('Programs')) 'Happy Note.lnk'),
        (Join-Path ([Environment]::GetFolderPath('Desktop')) 'Happy Note.lnk')) {
        Remove-Item -LiteralPath $link -ErrorAction SilentlyContinue
    }
    Remove-Item -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\HappyNote' -Recurse -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath (Join-Path $Dir 'HappyNote.exe')) { Remove-Item -LiteralPath $Dir -Recurse -Force }
    Write-Host "Happy Note 已卸载。笔记没有删除，默认在 $(Join-Path $HOME 'HappyNote')" -ForegroundColor Green
} catch {
    Write-Host "卸载没有完成：$($_.Exception.Message)" -ForegroundColor Red
}
if ($Pause) { Read-Host '按回车键关闭' | Out-Null }
'@

    function Write-Step([string]$text) { Write-Host "==> $text" -ForegroundColor Cyan }

    function Wait-Closed {
        for ($i = 0; ; $i++) {
            $running = Get-Process -Name HappyNote, happynote-server -ErrorAction SilentlyContinue |
                Where-Object { $_.Path -and $_.Path.StartsWith($InstallDir, [StringComparison]::OrdinalIgnoreCase) }
            if (-not $running) { return }
            if ($i -eq 0) { Write-Host 'Happy Note 正在运行，请先关闭它，等待中……' -ForegroundColor Yellow }
            if ($i -ge 120) { throw 'Happy Note 还在运行，关闭后重新运行安装命令' }
            Start-Sleep -Seconds 1
        }
    }

    function Test-WebView2 {
        $client = 'Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
        foreach ($key in "HKLM:\SOFTWARE\WOW6432Node\$client", "HKLM:\SOFTWARE\$client", "HKCU:\Software\$client") {
            $pv = (Get-ItemProperty -LiteralPath $key -Name pv -ErrorAction SilentlyContinue).pv
            if ($pv -and $pv -ne '0.0.0.0') { return $true }
        }
        $false
    }

    if ($Uninstall) {
        if (-not (Test-Path -LiteralPath $exe)) { throw "没有在 $InstallDir 找到 Happy Note" }
        & ([scriptblock]::Create($uninstaller)) -Dir $InstallDir
        return
    }

    # Windows PowerShell 5.1 may not offer TLS 1.2 by itself, and GitHub needs it.
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    if ($Version -eq 'latest') {
        Write-Step '查询最新版本'
        try {
            $Version = (Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest").tag_name
        } catch {
            throw "没有查到已发布的版本，见 https://github.com/$repo/releases（$($_.Exception.Message)）"
        }
    }

    $base = "https://github.com/$repo/releases/download/$Version"
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('happynote-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory $tmp | Out-Null
    try {
        Write-Step "下载 Happy Note $Version（windows/$arch）"
        $zip = Join-Path $tmp $asset
        try {
            Invoke-WebRequest "$base/$asset" -OutFile $zip -UseBasicParsing
        } catch {
            throw "下载失败：$base/$asset（$($_.Exception.Message)）"
        }
        $sums = Join-Path $tmp 'SHA256SUMS'
        try { Invoke-WebRequest "$base/SHA256SUMS" -OutFile $sums -UseBasicParsing } catch { $sums = $null }
        if ($sums) {
            $want = Get-Content $sums | ForEach-Object { $f = -split $_; if ($f.Count -ge 2 -and $f[1].TrimStart('*') -eq $asset) { $f[0] } } | Select-Object -First 1
            if ($want -ne (Get-FileHash $zip -Algorithm SHA256).Hash) { throw '校验没通过，下载的文件可能不完整，请重试' }
        } else {
            Write-Warning '这个版本没有 SHA256SUMS，跳过校验'
        }
        Expand-Archive $zip -DestinationPath $tmp
        $src = Join-Path $tmp ([IO.Path]::GetFileNameWithoutExtension($asset))
        if (-not (Test-Path (Join-Path $src 'HappyNote.exe'))) { throw '安装包的内容不对' }

        $fresh = -not (Test-Path -LiteralPath $exe)
        Wait-Closed
        Write-Step "安装到 $InstallDir"
        New-Item -ItemType Directory -Force $InstallDir | Out-Null
        Remove-Item -LiteralPath (Join-Path $InstallDir 'web') -Recurse -Force -ErrorAction SilentlyContinue
        Copy-Item (Join-Path $src '*') $InstallDir -Recurse -Force
        # With a byte order mark, so that Windows PowerShell reads it as UTF-8.
        [IO.File]::WriteAllText((Join-Path $InstallDir 'uninstall.ps1'), $uninstaller, (New-Object Text.UTF8Encoding $true))
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }

    # Links are left alone when they exist, so that arguments added to them (such
    # as -notes) last. The desktop one is made only the first time, so that one
    # deleted stays deleted.
    $shell = New-Object -ComObject WScript.Shell
    $links = @(if (-not (Test-Path -LiteralPath $startMenuLink)) { $startMenuLink }) + @(if ($fresh) { $desktopLink })
    foreach ($path in $links) {
        $link = $shell.CreateShortcut($path)
        $link.TargetPath = $exe
        $link.WorkingDirectory = $InstallDir
        $link.Description = 'Happy Note'
        $link.Save()
    }

    New-Item $uninstallKey -Force | Out-Null
    $size = [int]((Get-ChildItem -LiteralPath $InstallDir -Recurse -File | Measure-Object Length -Sum).Sum / 1KB)
    $entry = @{
        DisplayName     = 'Happy Note'
        DisplayVersion  = $Version.TrimStart('v')
        DisplayIcon     = $exe
        InstallLocation = $InstallDir
        URLInfoAbout    = "https://github.com/$repo"
        UninstallString = "powershell.exe -NoProfile -ExecutionPolicy Bypass -File `"$(Join-Path $InstallDir 'uninstall.ps1')`" -Pause"
    }
    foreach ($name in $entry.Keys) { New-ItemProperty $uninstallKey -Name $name -Value $entry[$name] -PropertyType String -Force | Out-Null }
    foreach ($name in 'NoModify', 'NoRepair') { New-ItemProperty $uninstallKey -Name $name -Value 1 -PropertyType DWord -Force | Out-Null }
    New-ItemProperty $uninstallKey -Name EstimatedSize -Value $size -PropertyType DWord -Force | Out-Null

    Write-Host ''
    Write-Host "Happy Note $Version 已安装到 $InstallDir" -ForegroundColor Green
    Write-Host "从开始菜单或桌面打开 Happy Note。笔记默认放在 $(Join-Path $HOME 'HappyNote')，可以在设置里导入思源笔记。"
    if (Test-WebView2) {
        Start-Process -FilePath $exe -WorkingDirectory $InstallDir
    } else {
        Write-Warning 'Happy Note 的窗口需要 WebView2 运行时，这台电脑上没有找到。请先安装它，再打开 Happy Note：https://go.microsoft.com/fwlink/p/?LinkId=2124703'
    }
}
