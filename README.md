# Happy Note

[![Release](https://img.shields.io/github/v/release/makaixindalao/happy-note)](https://github.com/makaixindalao/happy-note/releases)
[![License](https://img.shields.io/github/license/makaixindalao/happy-note)](LICENSE)

精简的笔记软件：用思源笔记的编辑器、快捷键和 `.sy` 存储格式，内核重写，只保留写笔记、搜索和同步。

![Happy Note 的编辑器](https://raw.githubusercontent.com/makaixindalao/happy-note/main/docs/screenshots/01-editor.png)

- **思源的编辑体验**：编辑器、快捷键和文件格式都和思源一样，已有的思源笔记可以直接导入
- **本地优先**：笔记就是一个文件夹里的文件，断网照常写，备份 `data/` 文件夹就够了
- **多种同步**：自建 Happy Note 服务器、SSH / SFTP、WebDAV、S3；后三种先用同步密码加密再上传
- **浏览器访问**：部署到服务器后，任何设备打开浏览器就能写，和电脑上的自动互相同步
- **轻量**：Windows 上用系统自带的 WebView2 显示窗口；服务器上只有一个程序和一个 `web` 文件夹
- **多平台**：Windows（x64 / x86 / ARM64）、Linux（x86_64 / arm64）、macOS（Intel / Apple 芯片）

| 深色主题 | 搜索（`Ctrl+P`） | 同步设置 |
| --- | --- | --- |
| ![深色主题](https://raw.githubusercontent.com/makaixindalao/happy-note/main/docs/screenshots/02-dark.png) | ![搜索](https://raw.githubusercontent.com/makaixindalao/happy-note/main/docs/screenshots/03-search.png) | ![同步设置](https://raw.githubusercontent.com/makaixindalao/happy-note/main/docs/screenshots/04-sync.png) |

## 安装

### Windows

在 PowerShell 里运行：

```powershell
irm https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.ps1 | iex
```

- 自动选择 x64、x86 或 ARM64 版本。
- 装到 `%LOCALAPPDATA%\Programs\HappyNote`，不需要管理员权限，创建开始菜单和桌面快捷方式，装好后自动打开。
- 再运行一次就是升级，笔记不受影响。卸载：设置 → 应用 → Happy Note。
- 窗口使用系统自带的 WebView2（Windows 10/11 一般都有）。没有的话，脚本会给出下载地址。

指定版本，或者卸载：

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.ps1))) -Version v0.1.0
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.ps1))) -Uninstall
```

### Linux 服务器

```bash
curl -fsSL https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.sh | sh
```

脚本会：

1. 下载最新版本（x86_64 或 arm64），校验后装到 `/opt/happynote`，命令是 `happynote`
2. 创建系统用户 `happynote`，笔记放在 `/var/lib/happynote`
3. 第一次安装时让你设置登录账号（用户名和密码，密码至少 8 位）
4. 注册 systemd 服务 `happynote`，开机自启，只监听 `127.0.0.1:6810`

装好后按[安全地访问](#安全地访问)用 SSH 隧道或 HTTPS 打开。再运行一次就是升级，笔记、账号和上次选的位置都保留。

参数写在 `sh -s --` 后面，例如：

```bash
curl -fsSL https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.sh | sh -s -- --notes /data/notes
```

| 参数 | 作用 |
| --- | --- |
| `--notes 文件夹` | 笔记位置，默认 `/var/lib/happynote` |
| `--listen 地址:端口` | 默认 `127.0.0.1:6810` |
| `--version 版本` | 例如 `v0.1.0`，默认最新 |
| `--no-service` | 只装程序，不创建用户和服务 |
| `--uninstall` | 卸载程序和服务，笔记保留 |

- 不是 root 时会自动用 `sudo`。
- 没有 curl：把 `curl -fsSL` 换成 `wget -qO-`。
- 无人值守安装：设置环境变量 `HAPPYNOTE_USER` 和 `HAPPYNOTE_PASSWORD`，就不再询问账号。
- 访问 GitHub 慢：curl 和 wget 会使用环境变量 `https_proxy` 设置的代理。

### macOS

和 Linux 用同一个命令，在“终端”里运行（不要加 `sudo`，需要时脚本会自己要密码）：

```bash
curl -fsSL https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.sh | sh
```

macOS 版没有自己的窗口，在浏览器里使用。脚本会：

1. 按芯片（Intel 或 Apple）下载对应版本，装到 `/opt/happynote`，命令是 `happynote`
2. 注册一个登录后自动运行的后台服务，笔记放在 `~/HappyNote`
3. 在浏览器里打开 `http://127.0.0.1:6810`，建议加入书签。本机访问不用登录

- 参数和 Linux 一样，例如 `--notes`、`--uninstall`；不会创建系统用户，也不询问账号。
- 和服务器版一样，第一次启动时设置成“本机作为同步服务器”。要同步到你的 Happy Note 服务器或 S3 等存储，在设置 → 同步里改。
- 日志在 `~/Library/Logs/HappyNote.log`。

### 手动下载

在 [Releases](https://github.com/makaixindalao/happy-note/releases) 下载对应的压缩包，解压即可：

| 文件 | 适用于 |
| --- | --- |
| `HappyNote-windows-amd64.zip` | Windows x64（大多数电脑） |
| `HappyNote-windows-386.zip` | Windows x86（32 位系统） |
| `HappyNote-windows-arm64.zip` | Windows ARM64（如骁龙笔记本） |
| `happynote-linux-amd64.tar.gz` | Linux x86_64 |
| `happynote-linux-arm64.tar.gz` | Linux arm64（如树莓派 64 位系统、ARM 云服务器） |
| `happynote-macos-arm64.tar.gz` | macOS，Apple 芯片（M 系列） |
| `happynote-macos-amd64.tar.gz` | macOS，Intel 芯片 |

- Windows 包里 `HappyNote.exe` 带窗口，`happynote-server.exe` 是不带窗口的命令行版。
- 程序旁边的 `web` 文件夹是界面，要和程序放在一起。
- macOS 上用浏览器下载的，程序会被系统拦截，先在终端里去掉隔离标记：`xattr -dr com.apple.quarantine happynote-macos-arm64`
- `SHA256SUMS` 里是各个压缩包的校验值。

## 开始使用

打开 Happy Note 就可以写。笔记默认放在 `C:\Users\<用户名>\HappyNote`，换位置用 `-notes`，在程序所在的文件夹里运行：

```powershell
.\HappyNote.exe -notes D:\MyNotes
```

想一直用这个位置，在快捷方式的属性里，“目标”后面加上 ` -notes D:\MyNotes`。

常用快捷键和思源一样；设置是 `Alt+P`，立即同步是 `F9`。

## 导入思源笔记

设置（`Alt+P`）→ 导入思源笔记，填写下面任意一种的完整路径：

- 思源工作空间文件夹，例如 `D:\SiYuan`
- 思源导出的 `data.zip` 或笔记本的 `.sy.zip`

说明：

- 只读取，不会改动思源那边的文件。建议导入前先退出思源，保证它已经全部写入磁盘。
- 填工作空间文件夹时，会沿用你在思源里改过的快捷键，其他设置（包括密钥）不读取。
- 可以重复导入：完全一样的文件会跳过；两边内容不同的保留 Happy Note 里的版本，并列出来。
- 思源加密的笔记本导入不了。
- 没有数据库功能。文档里的数据库会显示成占位块，原始数据原样保留。

## 同步

设置 → 同步，选一种方式。

| 方式 | 需要 |
| --- | --- |
| Happy Note 服务器 | 服务器地址、用户名、密码（见[部署到服务器](#部署到服务器)） |
| SSH / SFTP | 能用 SSH 登录的账号，用密码或私钥。不用在服务器上装东西 |
| WebDAV | 地址、用户名、密码 |
| S3 对象存储 | Endpoint、Region、Bucket、Access Key、Secret Key |

**Happy Note 服务器**：用服务器的账号登录一次就行，不用设同步密码。本机保留一份笔记，断网也能写；在浏览器里打开服务器写的笔记，和各台设备上写的会自动互相同步，一般半分钟左右到达。密码不保存在本机，只保存这台设备的登录；服务器上重新设置账号后，各设备要重新登录。服务器能读到笔记（浏览器里要能打开），所以服务器要是你自己的。

**SSH / SFTP、WebDAV、S3**：所有设备填**同样的存储位置和同步密码**。笔记先用同步密码加密再上传；**同步密码丢了，远端的数据就解不开**。

- 第一次通过 SSH 连接服务器会显示主机指纹，核对后再确认。
- 开启自动同步后，修改会自动上传；`F9` 立即同步。
- 同一篇文档的正文在两台设备上都改了，会多出一份标题带“冲突副本”的文档，不会丢内容。如果本机只改了标题或折叠状态，就采用另一台设备的版本，本机的版本存进 `history/`。
- 以 `.` 开头的文件（例如 `.gitignore`）不同步。
- 远端的 `repo` 文件夹是加密后的同步数据，不能直接当笔记打开，也不要手动修改。
- S3 请单独建一个 Bucket，**不要和思源用同一个**。

## 部署到服务器

部署后可以在浏览器里写笔记，服务器也是各台设备的同步中心。Linux 推荐用上面的[一键安装](#linux-服务器)，装好后直接看[安全地访问](#安全地访问)。

### 手动部署

```bash
# 1. 设置账号：用户名和密码（密码至少 8 位）
./happynote -notes ~/notes -set-password

# 2. 启动，只监听本机
./happynote -notes ~/notes -listen 127.0.0.1:6810
```

然后用浏览器打开，输入用户名和密码登录；电脑上的 Happy Note 在设置 → 同步里选“Happy Note 服务器”，填同样的地址和账号。

- 只有一个账号。再运行一次 `-set-password` 可以改用户名或密码，之前所有的登录（浏览器和设备）都会失效。用一键安装的，运行 `sudo -u happynote happynote -notes /var/lib/happynote -set-password`。
- 在脚本里设置账号，可以从标准输入传两行：用户名、密码。
- 服务器第一次启动时，自动设置成“本机作为同步服务器”。如果它原来已经同步到 S3 等存储，就保持原样，要在它的设置 → 同步里手动改。
- 没有设置账号时，程序会拒绝监听本机以外的地址。

### 安全地访问

**不要把 HTTP 端口直接暴露到公网**，密码、笔记和设备登录时拿到的同步密钥都会明文传输。选一种：

- **SSH 隧道**（最简单）：在自己电脑上运行 `ssh -N -L 6810:127.0.0.1:6810 用户名@服务器`，然后打开 `http://localhost:6810`。
- **HTTPS 反向代理**：代理要保留 Host 头并支持 WebSocket。Caddy 只需要：

  ```
  notes.example.com {
      reverse_proxy 127.0.0.1:6810
  }
  ```

  Nginx 的 `location /` 里：

  ```nginx
  proxy_pass http://127.0.0.1:6810;
  proxy_http_version 1.1;
  proxy_set_header Host $host;
  proxy_set_header X-Forwarded-For $remote_addr;
  proxy_set_header X-Forwarded-Proto $scheme;
  proxy_set_header Upgrade $http_upgrade;
  proxy_set_header Connection "upgrade";
  client_max_body_size 256m;
  ```

  `X-Forwarded-For` 要写成 `$remote_addr`：程序按它限制每个访客猜密码的次数。

网络断开时可以继续写，连上后自动保存，期间不要关闭页面。

## 笔记文件夹里有什么

| 位置 | 内容 |
| --- | --- |
| `data/` | 笔记和附件，格式和思源一样。**备份这个文件夹就够了** |
| `trash/` | 删除的文档和笔记本，需要手动清理 |
| `history/` | 同步时被另一台设备的版本替换掉的文件，需要手动清理 |
| `conf/` | 设置、账号密码的哈希、同步配置（含存储的密钥和设备的登录，不要分享） |
| `repo/` | 同步用的加密数据 |
| `hub/` | 只在服务器上：各设备的同步数据（加密），不要手动修改 |
| `index.db` | 搜索索引，删掉会自动重建 |

## 启动参数

| 参数 | 作用 |
| --- | --- |
| `-notes 文件夹` | 笔记位置，默认 `~/HappyNote` |
| `-listen 地址:端口` | 默认 `127.0.0.1:6810` |
| `-serve` | 不开窗口，给浏览器访问，并作为其他设备的同步服务器（Linux 和 macOS 默认如此） |
| `-set-password` | 设置账号（用户名和密码），然后退出 |
| `-web 文件夹` | 界面文件的位置，默认是程序旁边的 `web` |

## 从源码构建

需要 Windows、Go 1.27 和 Node.js 20 以上：

```powershell
.\build.ps1
```

结果在 `release` 文件夹：每个平台一个程序文件夹，以及发布用的压缩包和 `SHA256SUMS`。

- `kernel/`：Go 内核，直接使用思源的 [Lute](https://github.com/88250/lute) 和 [dejavu](https://github.com/siyuan-note/dejavu)
- `web/src/`：界面外壳，以及对思源编辑器的替换和补丁
- `web/vendor/siyuan/`：思源 v3.9.0 的编辑器源码，没有改动。补丁在构建时打上，见 `web/build.mjs`
- `kernel/winres/`：Windows 程序的图标和清单，用 [go-winres](https://github.com/tc-hib/go-winres) 生成 `kernel/rsrc_windows_*.syso`
- `install.sh`、`install.ps1`：一键安装脚本，从 GitHub Releases 下载

### 发布新版本

推送一个 `v` 开头的 tag，GitHub Actions（[release.yml](.github/workflows/release.yml)）就会构建所有平台，把版本号写进 Windows 程序，并发布 Release：

```bash
git tag v0.2.0
git push origin v0.2.0
```

想先试构建、不发布：在 Actions → Release 里点 Run workflow，压缩包会保存为这次运行的附件。一键安装脚本按文件名下载压缩包，不要改名。

## 友情链接

- [LINUX DO](https://linux.do)：Happy Note 在这里发布，欢迎来社区交流、反馈问题

## 许可证

编辑器来自 [思源笔记](https://github.com/siyuan-note/siyuan)，同步用的 dejavu 也是 AGPL-3.0，所以整个项目使用 AGPL-3.0。源码在 <https://github.com/makaixindalao/happy-note>，设置 → 关于里也有链接。

自己用没有限制。把程序给别人，或者部署后让别人用浏览器访问时，要让他们能拿到你所用版本的完整源码；改过代码的话，就把改过的源码发布出来，再把 `web/src/shell/settings.ts` 里的源码地址换成你自己的。
