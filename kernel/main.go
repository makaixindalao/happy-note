// Command happynote keeps notes in a folder and shows them in a window, or
// serves them to browsers.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"happynote/kernel/internal/access"
	"happynote/kernel/internal/index"
	"happynote/kernel/internal/server"
	"happynote/kernel/internal/store"
	"happynote/kernel/internal/tx"
	"happynote/kernel/internal/window"
)

const usualAddress = "127.0.0.1:6810"

type options struct {
	dir, addr, web string
	serve          bool
	chosen         bool // the address was given, so no other will do
}

func init() { runtime.LockOSThread() } // a window belongs to the thread that made it

func main() {
	home, _ := os.UserHomeDir()
	var o options
	flag.StringVar(&o.dir, "notes", filepath.Join(home, "HappyNote"), "folder that holds the notes")
	flag.StringVar(&o.addr, "listen", usualAddress, "address to serve on")
	flag.StringVar(&o.web, "web", "", "folder with the built user interface (default: web, next to this program)")
	flag.BoolVar(&o.serve, "serve", !window.Supported, "serve browsers only, without a window")
	setPassword := flag.Bool("set-password", false, "set the account (user name and password) for browsers and devices, then exit")
	flag.Parse()
	flag.Visit(func(f *flag.Flag) { o.chosen = o.chosen || f.Name == "listen" })

	// On a shared computer, notes are nobody else's business.
	err := os.MkdirAll(o.dir, 0o700)
	switch {
	case err != nil:
	case *setPassword:
		err = askAccount(o.dir)
	default:
		err = start(o)
	}
	if err != nil {
		if !o.serve && !*setPassword {
			window.Tell("Happy Note 没能启动：" + err.Error())
		}
		log.Fatal(err)
	}
}

func askAccount(dir string) error {
	a, err := access.Open(dir)
	if err != nil {
		return err
	}
	var user, password string
	if in := int(os.Stdin.Fd()); term.IsTerminal(in) {
		if user = a.User(); user != "" {
			fmt.Printf("用户名（直接回车保留 %s）：", user)
		} else {
			fmt.Print("用户名：")
		}
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return err
		}
		if line = strings.TrimSpace(line); line != "" {
			user = line
		}
		fmt.Print("新的密码（不显示）：")
		first, err := term.ReadPassword(in)
		if err != nil {
			return err
		}
		fmt.Print("\n再输入一次：")
		second, err := term.ReadPassword(in)
		if err != nil {
			return err
		}
		fmt.Println()
		if string(first) != string(second) {
			return errors.New("两次输入的密码不同")
		}
		password = string(first)
	} else {
		// From a script: the user name and the password on two lines, or the
		// password alone, which keeps the user name.
		var lines []string
		in := bufio.NewReader(os.Stdin)
		for len(lines) < 2 {
			line, err := in.ReadString('\n')
			if err != nil && err != io.EOF {
				return err
			}
			if len(lines) == 0 {
				// Windows PowerShell starts what it pipes with a byte order mark,
				// which would become part of the user name or the password.
				line = strings.TrimPrefix(line, "\ufeff")
			}
			if line != "" {
				lines = append(lines, strings.TrimRight(line, "\r\n"))
			}
			if err == io.EOF {
				break
			}
		}
		switch len(lines) {
		case 2:
			user, password = lines[0], lines[1]
		case 1:
			user, password = a.User(), lines[0]
		default:
			return errors.New("请输入用户名和密码，各占一行")
		}
	}
	if err = a.SetAccount(user, password); err != nil {
		return err
	}
	fmt.Printf("账号 %s 已保存。之前的登录都已失效，已登录的浏览器和设备要重新登录\n", strings.TrimSpace(user))
	return nil
}

// start runs the app, or brings the one that already runs to the front.
func start(o options) error {
	dir, err := filepath.Abs(o.dir)
	if err != nil {
		return err
	}
	o.dir = dir
	if o.web == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		o.web = filepath.Join(filepath.Dir(exe), "web")
	}
	if _, err := os.Stat(filepath.Join(o.web, "index.html")); err != nil {
		return fmt.Errorf("user interface not found: %w", err)
	}
	release, err := hold(dir)
	for wait := 0; errors.Is(err, errBusy) && !o.serve; wait++ {
		window.AllowOthers()
		if i, shown, rerr := running(dir); rerr == nil {
			if shown {
				return nil
			}
			return openWindow(dir, i, nil) // it runs as a server: show its notes
		}
		if wait > 60 {
			return err
		}
		time.Sleep(500 * time.Millisecond) // it is starting, or ending with a last sync
		release, err = hold(dir)
	}
	if err != nil {
		return err
	}
	defer release()
	return run(o)
}

// openWindow shows the notes until the window is closed.
func openWindow(dir string, i instance, opened func(*window.Window)) error {
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	w, err := window.Open(window.Options{
		Title: "Happy Note", URL: i.URL + "/enter?key=" + url.QueryEscape(i.Key),
		Data: filepath.Join(cache, "HappyNote"), Link: func(link string) { follow(dir, i.URL, link) },
	})
	if err != nil {
		return err
	}
	if opened != nil {
		opened(w)
	}
	w.Run()
	return nil
}

// follow opens a link outside the app: web addresses in the browser, and
// attachments with the program for them.
func follow(dir, app, link string) {
	u, err := url.Parse(link)
	if err != nil {
		return
	}
	if strings.HasPrefix(link, app+"/") {
		if file := server.AssetFile(filepath.Join(dir, "data"), strings.TrimPrefix(u.Path, "/")); file != "" {
			window.File(file)
		}
		return
	}
	switch u.Scheme {
	case "http", "https", "mailto", "tel":
		window.Start(u.String())
	}
}

func run(o options) error {
	begin := time.Now()
	host, _, err := net.SplitHostPort(o.addr)
	if err != nil {
		return err
	}
	guard, err := access.Open(o.dir)
	if err != nil {
		return err
	}
	guard.Window = !o.serve
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) && !guard.HasPassword() {
		return fmt.Errorf("没有设置账号，不能监听 %s，否则其他设备不用登录就能看到笔记。请先加上 -set-password 运行一次", o.addr)
	}
	ix, err := index.Open(filepath.Join(o.dir, "index.db"))
	if err != nil {
		return err
	}
	defer ix.Close()
	known, err := ix.Known()
	if err != nil {
		return err
	}
	s, err := store.OpenKnown(o.dir, known)
	if err != nil {
		return err
	}
	e := tx.New(s, ix)
	changed := e.Reconcile(known) // indexing goes on in the background
	handler, err := server.New(e, o.web)
	if err != nil {
		return err
	}
	handler.Far = o.serve
	guard.Changed = handler.Disconnect
	if o.serve { // a server keeps the sync data of the devices that log in
		hub, err := handler.Sync.Host()
		if err != nil {
			return err
		}
		guard.Hub = hub
	}
	l, err := net.Listen("tcp", o.addr)
	if err != nil && !o.chosen && !o.serve {
		l, err = net.Listen("tcp", "127.0.0.1:0") // the usual port is taken
	}
	if err != nil {
		return err
	}
	here := instance{URL: "http://" + reachable(l.Addr()), Key: guard.Key()}
	if err = here.save(o.dir); err != nil {
		return err
	}
	defer os.Remove(instanceFile(o.dir))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go handler.Sync.Auto(ctx)
	srv := &http.Server{Handler: guard.Guard(handler), ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()
	log.Printf("ready in %v: %d documents, %d to index, %s", time.Since(begin).Round(time.Millisecond), len(s.Docs()), changed, here.URL)

	if o.serve {
		select {
		case err = <-failed:
		case <-ctx.Done():
		}
	} else {
		err = openWindow(o.dir, here, func(w *window.Window) { handler.OnShow(w.Show) })
	}
	// From here on a new start waits until this one has ended.
	handler.OnShow(nil)
	os.Remove(instanceFile(o.dir))
	stop()
	last, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	srv.Shutdown(last)
	handler.Sync.Last(last)
	return err
}

// reachable is an address this computer can use to reach the listener.
func reachable(a net.Addr) string {
	t, ok := a.(*net.TCPAddr)
	if !ok {
		return a.String()
	}
	if t.IP.IsUnspecified() {
		return fmt.Sprintf("127.0.0.1:%d", t.Port)
	}
	return t.String()
}
