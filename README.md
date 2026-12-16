# Happy Note

精简的笔记软件：用思源笔记的编辑器、快捷键和 `.sy` 存储格式，内核重写，只保留写笔记、搜索和同步。

## 开始使用

Windows：运行 `HappyNote.exe`（同目录的 `happynote-server.exe` 是不带窗口的命令行版，用于部署）。笔记默认放在 `C:\Users\<用户名>\HappyNote`，换位置用 `-notes`：

```powershell
.\HappyNote.exe -notes D:\MyNotes
```

程序旁边的 `web` 文件夹是界面，要和程序放在一起。窗口使用系统自带的 WebView2（Windows 10/11 一般都有）。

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
| Happy Note 服务器 | 服务器地址、用户名、密码（见下面“部署到服务器”） |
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

## 部署到服务器，用浏览器访问和同步

```bash
# 1. 设置账号：用户名和密码（密码至少 8 位）
./happynote -notes ~/notes -set-password

# 2. 启动，只监听本机
./happynote -notes ~/notes -listen 127.0.0.1:6810
```

然后用浏览器打开，输入用户名和密码登录；电脑上的 Happy Note 在设置 → 同步里选“Happy Note 服务器”，填同样的地址和账号。

- 只有一个账号。再运行一次 `-set-password` 可以改用户名或密码，之前所有的登录（浏览器和设备）都会失效。在脚本里可以从标准输入传两行：用户名、密码。
- 服务器第一次启动时，自动设置成“本机作为同步服务器”。如果它原来已经同步到 S3 等存储，就保持原样，要在它的设置 → 同步里手动改。
- 没有设置账号时，程序会拒绝监听本机以外的地址。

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
| `-serve` | 不开窗口，给浏览器访问，并作为其他设备的同步服务器（Linux 默认如此） |
| `-set-password` | 设置账号（用户名和密码），然后退出 |
| `-web 文件夹` | 界面文件的位置，默认是程序旁边的 `web` |

## 从源码构建

需要 Go 1.27 和 Node.js 20 以上：

```powershell
.\build.ps1
```

结果在 `release` 文件夹。

- `kernel/`：Go 内核，直接使用思源的 [Lute](https://github.com/88250/lute) 和 [dejavu](https://github.com/siyuan-note/dejavu)
- `web/src/`：界面外壳，以及对思源编辑器的替换和补丁
- `web/vendor/siyuan/`：思源 v3.9.0 的编辑器源码，没有改动。补丁在构建时打上，见 `web/build.mjs`

## 许可证

编辑器来自 [思源笔记](https://github.com/siyuan-note/siyuan)，所以整个项目使用 AGPL-3.0。自己用没有限制；分发程序，或者给别人提供网络服务时，需要公开完整源码。
