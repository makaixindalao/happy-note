#!/bin/sh
# Happy Note 一键安装（Linux 服务器 / macOS，x86_64 / arm64）
#
#   curl -fsSL https://raw.githubusercontent.com/makaixindalao/happy-note/main/install.sh | sh
#
# 再运行一次就是升级。参数见下面的 usage，或者 ... | sh -s -- --help

set -eu

REPO=${HAPPYNOTE_REPO:-makaixindalao/happy-note}
PREFIX=/opt/happynote
LINK=/usr/local/bin/happynote
UNIT=/etc/systemd/system/happynote.service
SERVICE_USER=happynote
LABEL=io.github.makaixindalao.happynote # of the launchd agent on macOS

if [ -t 1 ]; then
	bold=$(printf '\033[1m') green=$(printf '\033[32m') yellow=$(printf '\033[33m') red=$(printf '\033[31m') plain=$(printf '\033[0m')
else
	bold='' green='' yellow='' red='' plain=''
fi
say() { printf '%s==>%s %s\n' "$green$bold" "$plain" "$*"; }
warn() { printf '%s注意：%s%s\n' "$yellow" "$*" "$plain" >&2; }
die() { printf '%s错误：%s%s\n' "$red" "$*" "$plain" >&2; exit 1; }

usage() {
	cat <<EOF
Happy Note 一键安装（Linux 服务器 / macOS，x86_64 / arm64）

  curl -fsSL https://raw.githubusercontent.com/$REPO/main/install.sh | sh -s -- [参数]

在 Linux 上默认会：
  - 下载最新版本，校验后装到 $PREFIX，命令是 $LINK
  - 创建系统用户 $SERVICE_USER，笔记放在 /var/lib/happynote
  - 第一次安装时询问登录账号（用户名和密码）
  - 注册 systemd 服务 happynote，开机自启，只监听 127.0.0.1:6810
在 macOS 上：
  - 程序同样装到 $PREFIX，笔记放在 ~/HappyNote
  - 注册登录后自动运行的后台服务，在浏览器里打开 http://127.0.0.1:6810 使用
再运行一次就是升级，笔记、账号和上次选的位置都保留。

参数：
  --notes 文件夹      笔记位置
  --listen 地址:端口  默认 127.0.0.1:6810
  --version 版本      例如 v0.1.0，默认最新
  --no-service        只装程序，不创建用户和服务
  --uninstall         卸载程序和服务，笔记保留
  -h, --help          显示这段说明

无人值守安装（Linux）：设置环境变量 HAPPYNOTE_USER 和 HAPPYNOTE_PASSWORD，就不再询问账号。
EOF
}

# fetch URL FILE downloads; fetch URL writes to standard output.
fetch() {
	if command -v curl >/dev/null 2>&1; then
		if [ $# -eq 2 ] && [ -t 2 ]; then
			curl -fL --retry 3 --progress-bar -o "$2" "$1"
		elif [ $# -eq 2 ]; then
			curl -fsSL --retry 3 -o "$2" "$1"
		else
			curl -fsSL --retry 3 "$1"
		fi
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "${2:--}" "$1"
	else
		die "需要 curl 或 wget"
	fi
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	fi
}

xml() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

main() {
	version=${HAPPYNOTE_VERSION:-latest}
	notes=${HAPPYNOTE_NOTES:-}
	listen=${HAPPYNOTE_LISTEN:-}
	service=1
	action=install
	while [ $# -gt 0 ]; do
		case $1 in
		--version | --notes | --listen)
			[ $# -ge 2 ] || die "$1 后面要跟一个值"
			option=$1 value=$2
			shift 2
			;;
		--version=* | --notes=* | --listen=*)
			option=${1%%=*} value=${1#*=}
			shift
			;;
		--no-service) service=0 && shift && continue ;;
		--uninstall) action=uninstall && shift && continue ;;
		-h | --help) usage && exit 0 ;;
		*) die "不认识的参数 $1，用 --help 查看用法" ;;
		esac
		case $option in
		--version) version=$value ;;
		--notes) notes=$value ;;
		--listen) listen=$value ;;
		esac
	done
	case $version in [0-9]*) version=v$version ;; esac

	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=macos ;;
	*) die "这个脚本只支持 Linux 和 macOS。Windows 请在 PowerShell 里运行 install.ps1，见 https://github.com/$REPO" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "不支持的 CPU 架构 $(uname -m)，只有 x86_64 和 arm64" ;;
	esac
	# A shell under Rosetta says x86_64 on Apple silicon.
	if [ "$os" = macos ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null)" = 1 ]; then
		arch=arm64
	fi

	if [ "$(id -u)" -eq 0 ]; then
		# The launchd agent belongs to the user who logs in.
		[ "$os" = linux ] || die "在 macOS 上请用自己的账号运行，不要加 sudo；需要时脚本会自己用 sudo"
		sudo=''
	elif command -v sudo >/dev/null 2>&1; then
		sudo=sudo
	else
		die "需要 root 权限，请用 root 运行"
	fi

	systemd=0
	if [ "$os" = linux ] && [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
		systemd=1
	fi
	plist=$HOME/Library/LaunchAgents/$LABEL.plist
	log=$HOME/Library/Logs/HappyNote.log

	# What was chosen last time holds, unless given again.
	if [ -f "$PREFIX/install.conf" ]; then
		[ -n "$notes" ] || notes=$(sed -n 's/^notes=//p' "$PREFIX/install.conf")
		[ -n "$listen" ] || listen=$(sed -n 's/^listen=//p' "$PREFIX/install.conf")
	fi
	if [ "$os" = macos ]; then
		notes=${notes:-$HOME/HappyNote}
	else
		notes=${notes:-/var/lib/happynote}
	fi
	listen=${listen:-127.0.0.1:6810}
	case $notes in
	/*) notes=${notes%/} ;;
	*) die "--notes 要写绝对路径，例如 /data/notes" ;;
	esac

	case $action in
	install) do_install ;;
	uninstall) do_uninstall ;;
	esac
}

do_install() {
	umask 022
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 130' INT TERM

	if [ "$version" = latest ]; then
		say "查询最新版本"
		version=$(fetch "https://api.github.com/repos/$REPO/releases/latest" |
			sed -n 's/^ *"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
		[ -n "$version" ] || die "没有查到已发布的版本，见 https://github.com/$REPO/releases"
	fi

	name=happynote-$os-$arch
	asset=$name.tar.gz
	url=https://github.com/$REPO/releases/download/$version
	say "下载 Happy Note $version（$os/$arch）"
	fetch "$url/$asset" "$tmp/$asset" || die "下载失败：$url/$asset"
	if fetch "$url/SHA256SUMS" >"$tmp/SHA256SUMS" 2>/dev/null; then
		want=$(awk -v f="$asset" '{ sub(/^\*/, "", $2) } $2 == f { print $1 }' "$tmp/SHA256SUMS")
		got=$(sha256 "$tmp/$asset")
		if [ -z "$got" ]; then
			warn "没有 sha256sum，跳过校验"
		elif [ "$want" != "$got" ]; then
			die "校验没通过，下载的文件可能不完整，请重试"
		fi
	else
		warn "这个版本没有 SHA256SUMS，跳过校验"
	fi

	tar -xzf "$tmp/$asset" -C "$tmp"
	src=$tmp/$name
	[ -f "$src/happynote" ] && [ -f "$src/web/index.html" ] || die "安装包的内容不对"
	chmod -R u=rwX,go=rX "$src"
	chmod 755 "$src/happynote"

	[ -z "$sudo" ] || say "接下来需要 root 权限，可能会要你输入 sudo 密码"
	say "安装到 $PREFIX"
	$sudo mkdir -p "$PREFIX" "$(dirname "$LINK")"
	# Removed, not overwritten: a running program cannot be written to.
	$sudo rm -rf "$PREFIX/web" "$PREFIX/happynote"
	$sudo cp -R "$src/." "$PREFIX/"
	$sudo ln -sf "$PREFIX/happynote" "$LINK"
	printf 'notes=%s\nlisten=%s\n' "$notes" "$listen" | $sudo tee "$PREFIX/install.conf" >/dev/null

	if [ "$service" = 1 ] && [ "$os" = macos ]; then
		start_agent
		finish_macos
		return
	fi
	if [ "$service" = 0 ] || [ "$systemd" = 0 ]; then
		[ "$service" = 0 ] || warn "这台机器没有 systemd，只安装了程序，没有创建服务"
		cat <<EOF

${green}${bold}Happy Note $version 已安装${plain}，命令是 happynote。

  happynote -notes ~/notes -set-password    设置登录账号
  happynote -notes ~/notes                  启动，默认监听 127.0.0.1:6810
EOF
		return
	fi

	create_user
	set_account
	write_unit
	$sudo systemctl daemon-reload
	$sudo systemctl enable happynote >/dev/null 2>&1
	$sudo systemctl restart happynote
	sleep 2
	if ! systemctl is-active --quiet happynote; then
		$sudo journalctl -u happynote -n 20 --no-pager || true
		die "服务没能启动，上面是最近的日志"
	fi
	finish_linux
}

create_user() {
	if ! id "$SERVICE_USER" >/dev/null 2>&1; then
		say "创建系统用户 $SERVICE_USER"
		shell=/bin/false
		for f in /usr/sbin/nologin /sbin/nologin; do
			if [ -x "$f" ]; then shell=$f && break; fi
		done
		$sudo useradd --system --user-group --no-create-home --home-dir "$notes" --shell "$shell" "$SERVICE_USER"
	fi
	group=$(id -gn "$SERVICE_USER")
	$sudo mkdir -p "$notes"
	$sudo chmod 700 "$notes"
}

set_account() {
	if $sudo grep -q '"password": *"[^"]' "$notes/conf/access.json" 2>/dev/null; then
		: # set before: keep it
	elif [ -n "${HAPPYNOTE_PASSWORD:-}" ]; then
		say "设置登录账号"
		printf '%s\n%s\n' "${HAPPYNOTE_USER:-admin}" "$HAPPYNOTE_PASSWORD" |
			$sudo "$PREFIX/happynote" -notes "$notes" -set-password ||
			die "账号没有设置成功，检查 HAPPYNOTE_USER 和 HAPPYNOTE_PASSWORD（密码至少 8 位）"
	elif (: </dev/tty) 2>/dev/null; then
		say "设置登录账号：浏览器和其他设备用它登录，密码至少 8 位"
		tries=0
		until $sudo "$PREFIX/happynote" -notes "$notes" -set-password </dev/tty; do
			tries=$((tries + 1))
			[ "$tries" -lt 3 ] || die "账号没有设置成功"
			warn "再试一次"
		done
	else
		warn "没有终端可以输入，跳过设置账号。之后运行：sudo -u $SERVICE_USER happynote -notes $notes -set-password"
	fi
	# The program wrote as root; the service runs as its own user.
	$sudo chown -R "$SERVICE_USER:$group" "$notes"
}

write_unit() {
	# Hide the home folders from the service, unless the notes are in one.
	protect_home=ProtectHome=true
	case $notes in /home/* | /root/* | /run/user/*) protect_home='' ;; esac
	$sudo tee "$UNIT" >/dev/null <<EOF
[Unit]
Description=Happy Note
Documentation=https://github.com/$REPO
After=network-online.target
Wants=network-online.target

[Service]
User=$SERVICE_USER
Group=$group
ExecStart="$PREFIX/happynote" -serve -notes "$notes" -listen "$listen"
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
$protect_home

[Install]
WantedBy=multi-user.target
EOF
}

# start_agent runs the program in the background now and at every login.
start_agent() {
	say "注册后台服务（登录后自动运行）"
	mkdir -p "$(dirname "$plist")" "$(dirname "$log")"
	cat >"$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>$LABEL</string>
	<key>ProgramArguments</key>
	<array>
		<string>$(xml "$PREFIX/happynote")</string>
		<string>-serve</string>
		<string>-notes</string>
		<string>$(xml "$notes")</string>
		<string>-listen</string>
		<string>$(xml "$listen")</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>StandardOutPath</key>
	<string>$(xml "$log")</string>
	<key>StandardErrorPath</key>
	<string>$(xml "$log")</string>
</dict>
</plist>
EOF
	domain=gui/$(id -u)
	if launchctl print "$domain/$LABEL" >/dev/null 2>&1; then
		launchctl bootout "$domain/$LABEL" 2>/dev/null || true
		sleep 1 # bootstrap fails while the old one is still ending
	fi
	launchctl bootstrap "$domain" "$plist" || die "后台服务没能注册，日志在 $log"
	port=${listen##*:}
	tries=0
	until curl -s -o /dev/null "http://127.0.0.1:$port/"; do
		tries=$((tries + 1))
		if [ "$tries" -ge 15 ]; then
			tail -n 20 "$log" 2>/dev/null || true
			die "Happy Note 没有启动起来，上面是最近的日志（$log）"
		fi
		sleep 1
	done
}

finish_linux() {
	port=${listen##*:}
	cat <<EOF

${green}${bold}Happy Note $version 已安装，正在后台运行${plain}

  地址    http://$listen
  笔记    $notes（备份其中的 data 文件夹就够了）
  程序    $PREFIX

从自己的电脑访问，最简单的是 SSH 隧道：
  ssh -N -L $port:127.0.0.1:$port 用户名@这台服务器
然后在浏览器打开 http://localhost:$port。要用域名和 HTTPS，见 README 的“部署到服务器”。

常用命令：
  systemctl status happynote      查看状态
  journalctl -u happynote -f      查看日志
  sudo -u $SERVICE_USER happynote -notes $notes -set-password
                                  修改账号
  重新运行安装命令                升级
EOF
	warn_exposed
}

finish_macos() {
	cat <<EOF

${green}${bold}Happy Note $version 已安装，正在后台运行，登录后会自动启动${plain}

  地址    http://$listen（macOS 版没有自己的窗口，在浏览器里使用，建议加入书签）
  笔记    $notes（备份其中的 data 文件夹就够了）
  程序    $PREFIX
  日志    $log

常用命令：
  launchctl kickstart -k gui/$(id -u)/$LABEL    重启
  重新运行安装命令                升级
EOF
	warn_exposed
	if command -v open >/dev/null 2>&1; then open "http://$listen" || true; fi
}

warn_exposed() {
	case $listen in
	127.0.0.1:* | localhost:* | \[::1\]:*) ;;
	*) warn "现在监听的是 $listen，HTTP 是明文传输：不要直接暴露到公网，前面加一层 HTTPS 反向代理" ;;
	esac
}

do_uninstall() {
	found=0
	if [ "$systemd" = 1 ] && [ -f "$UNIT" ]; then
		say "停止并删除服务"
		$sudo systemctl disable --now happynote >/dev/null 2>&1 || true
		$sudo rm -f "$UNIT"
		$sudo systemctl daemon-reload
		found=1
	fi
	if [ "$os" = macos ] && [ -f "$plist" ]; then
		say "停止并删除后台服务"
		launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
		rm -f "$plist"
		found=1
	fi
	if [ -L "$LINK" ]; then
		$sudo rm -f "$LINK"
	fi
	if [ -f "$PREFIX/happynote" ]; then
		say "删除 $PREFIX"
		$sudo rm -rf "$PREFIX"
		found=1
	fi
	[ "$found" = 1 ] || die "没有找到安装的 Happy Note"
	if [ "$os" = macos ]; then
		cat <<EOF

${green}${bold}Happy Note 已卸载${plain}

笔记没有删除，还在 $notes。
EOF
		return
	fi
	cat <<EOF

${green}${bold}Happy Note 已卸载${plain}

笔记没有删除，还在 $notes。确认不要了，可以再删除笔记和系统用户：
  sudo rm -rf $notes
  sudo userdel $SERVICE_USER
EOF
}

main "$@"
