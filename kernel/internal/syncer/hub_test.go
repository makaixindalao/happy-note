package syncer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/siyuan-note/dejavu/cloud"

	"happynote/kernel/internal/access"
)

// server is a Happy Note server: notes of its own, an account, and the sync
// data of the devices that log in with it.
type server struct {
	*device
	access *access.Access
	data   *Hub
	url    string
	login  Config // what a device fills in; the password is "correct horse"
}

func newServer(t *testing.T) *server {
	t.Helper()
	d := bareDevice(t, t.TempDir())
	hub, err := d.Host()
	if err != nil {
		t.Fatal(err)
	}
	a, err := access.Open(d.store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.SetAccount("me", "correct horse"); err != nil {
		t.Fatal(err)
	}
	a.Hub = hub
	srv := httptest.NewServer(a.Guard(http.NotFoundHandler()))
	t.Cleanup(srv.Close)
	return &server{device: d, access: a, data: hub, url: srv.URL,
		login: Config{Kind: "server", Auto: true, Server: Server{URL: srv.URL, User: "me"}}}
}

func (d *device) isBehind() bool {
	d.t.Helper()
	d.Syncer.mu.Lock()
	conf, hub := d.Syncer.conf, d.Syncer.hub
	d.Syncer.mu.Unlock()
	behind, err := d.behind(context.Background(), conf, hub)
	if err != nil {
		d.t.Fatal(err)
	}
	return behind
}

func TestServer(t *testing.T) {
	srv := newServer(t)
	if v := srv.View(); v.Kind != "host" || !v.Auto {
		t.Fatalf("a new server does not keep sync data for its devices: %+v", v.Config)
	}
	box := srv.box("Work")
	one := srv.doc(box, "", "one", "written in the browser")
	srv.sync(Answer{})

	desk := newDevice(t, srv.login)
	v := desk.View()
	if v.Server.Token != "" || len(v.Server.Key) != 0 || !v.Has["server"] {
		t.Fatalf("the page sees the login, or does not know of it: %+v", v)
	}
	if raw, _ := os.ReadFile(confFile(desk.store.Root)); strings.Contains(string(raw), "correct horse") {
		t.Fatal("the password of the account was saved")
	}
	desk.sync(Answer{}) // nothing to confirm: logging in said where to sync
	desk.want("/one: written in the browser")

	desk.doc(box, "", "two", "written on the desktop")
	desk.sync(Answer{})
	if !srv.isBehind() {
		t.Fatal("the server does not notice a device that synced")
	}
	srv.sync(Answer{})
	srv.want("/one: written in the browser", "/two: written on the desktop")
	if srv.isBehind() || desk.isBehind() {
		t.Fatal("still behind after syncing")
	}

	srv.write(one, "edited in the browser")
	srv.sync(Answer{})
	if !desk.isBehind() {
		t.Fatal("the desktop does not notice an edit on the server")
	}
	desk.sync(Answer{})
	desk.want("/one: edited in the browser", "/two: written on the desktop")

	// Saving the settings again keeps the login; the page never has it.
	if err := desk.Configure(v.Config, ""); err != nil {
		t.Fatal(err)
	}
	desk.sync(Answer{})
	another := newDevice(t, srv.login)
	another.sync(Answer{})
	another.want("/one: edited in the browser", "/two: written on the desktop")
}

func TestAllAtOnce(t *testing.T) {
	srv := newServer(t)
	box := srv.box("Work")
	srv.sync(Answer{})
	devices := []*device{srv.device, newDevice(t, srv.login), newDevice(t, srv.login)}
	for _, d := range devices {
		d.sync(Answer{}) // the notebook arrives
	}
	var want []string
	for round := range 3 {
		done := make(chan Status, len(devices))
		for i, d := range devices {
			title := fmt.Sprintf("d%d-r%d", i, round)
			d.doc(box, "", title, "x")
			want = append(want, "/"+title+": x")
			go func() { done <- d.Sync(context.Background(), Answer{}) }()
		}
		for range devices {
			if st := <-done; st.State != "ok" && !strings.Contains(st.Msg, "另一台设备") {
				t.Fatalf("round %d: %+v", round, st)
			}
		}
	}
	for range 2 {
		for _, d := range devices {
			d.sync(Answer{})
		}
	}
	for _, d := range devices {
		d.want(want...)
	}
}

func TestServerRefusals(t *testing.T) {
	srv := newServer(t)
	srv.doc(srv.box("Work"), "", "doc", "x")
	srv.sync(Answer{})

	d := bareDevice(t, t.TempDir())
	for _, c := range []struct {
		what     string
		conf     Config
		password string
		want     string
	}{
		{"wrong password", srv.login, "battery staple", "用户名或密码不对"},
		{"wrong user", Config{Kind: "server", Server: Server{URL: srv.url, User: "you"}}, "correct horse", "用户名或密码不对"},
		{"no password", srv.login, "", "请输入密码登录"},
		{"no user", Config{Kind: "server", Server: Server{URL: srv.url}}, "correct horse", "请填写用户名"},
	} {
		if err := d.Configure(c.conf, c.password); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.what, err)
		}
	}

	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) }))
	defer page.Close()
	moved := httptest.NewServer(http.RedirectHandler(srv.url+"/hub/login", http.StatusMovedPermanently))
	defer moved.Close()
	for _, c := range []struct{ what, url, want string }{
		{"some other server", page.URL, "没有 Happy Note 同步服务"},
		{"a redirect", moved.URL, "请直接填写这个地址"},
	} {
		conf := srv.login
		conf.Server.URL = c.url
		if err := d.Configure(conf, "correct horse"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.what, err)
		}
	}

	d = openDevice(t, t.TempDir(), srv.login)
	d.sync(Answer{})
	moved2 := srv.login
	moved2.Server.URL = page.URL
	if err := d.Configure(moved2, ""); err == nil || !strings.Contains(err.Error(), "重新填写密码") {
		t.Errorf("another address without the password: %v", err)
	}

	// A new account ends the login of the device.
	time.Sleep(20 * time.Millisecond)
	if err := srv.access.SetAccount("me", "battery staple"); err != nil {
		t.Fatal(err)
	}
	if st := d.Sync(context.Background(), Answer{}); st.State != "error" || !strings.Contains(st.Msg, "重新输入密码") {
		t.Fatalf("after a new account: %+v", st)
	}
	if err := d.Configure(srv.login, "battery staple"); err != nil {
		t.Fatal(err)
	}
	d.sync(Answer{})
	d.want("/doc: x")

	// The server is told to sync elsewhere: devices hear why they cannot.
	if err := srv.Configure(Config{}, ""); err != nil {
		t.Fatal(err)
	}
	if st := d.Sync(context.Background(), Answer{}); st.State != "error" || !strings.Contains(st.Msg, "没有作为同步服务器") {
		t.Fatalf("after the server stopped: %+v", st)
	}
	if err := srv.Configure(Config{Kind: "host"}, ""); err != nil {
		t.Fatal(err)
	}
	d.sync(Answer{})

	// Only a server keeps sync data for others.
	if err := d.Configure(Config{Kind: "host"}, ""); err == nil {
		t.Error("a device without -serve became a server")
	}
}

func TestHostKeepsChoice(t *testing.T) {
	d := openDevice(t, t.TempDir(), newWebDAV(t))
	if _, err := d.Host(); err != nil {
		t.Fatal(err)
	}
	if d.View().Kind != "webdav" {
		t.Fatal("a server that syncs elsewhere was switched to keeping sync data")
	}
	if _, err := d.hostKey(); err == nil {
		t.Fatal("devices could log in to a server that syncs elsewhere")
	}

	// Each kind keeps its key: back on WebDAV, the sync password still counts.
	if err := d.Configure(Config{Kind: "host"}, ""); err != nil {
		t.Fatal(err)
	}
	host := d.View().Config
	if err := d.Configure(newWebDAV(t), ""); err != nil {
		t.Fatalf("the sync password was forgotten: %v", err)
	}
	if k, err := deriveKey("correct horse"); err != nil || string(d.Syncer.conf.key()) != string(k) {
		t.Fatal("WebDAV uses another key than the sync password")
	}
	if err := d.Configure(host, ""); err != nil {
		t.Fatal(err)
	}
	if string(d.Syncer.conf.key()) == string(d.Syncer.conf.Key) {
		t.Fatal("the server gives devices the key of the sync password")
	}
}

func TestHubWrites(t *testing.T) {
	srv := newServer(t)
	token, _, err := logIn(context.Background(), srv.login.Server, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	for name, sp := range map[string]space{"here": srv.data, "far": newRemote(Server{URL: srv.url, Token: token}, http.DefaultTransport)} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			put := func(key, data string, w write) error {
				_, err := sp.put(ctx, key, strings.NewReader(data), int64(len(data)), w)
				return err
			}
			read := func(key string) string {
				data, _, _, err := sp.get(ctx, key, "")
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			ref := "refs/test-" + name
			if err := put(ref, "one", write{absent: true}); err != nil {
				t.Fatal(err)
			}
			if err := put(ref, "two", write{absent: true}); !errors.Is(err, cloud.ErrCloudObjectChanged) {
				t.Fatalf("written over what is there: %v", err)
			}
			_, v, same, err := sp.get(ctx, ref, "")
			if err != nil || same || v == "" {
				t.Fatalf("version %q, same %v, %v", v, same, err)
			}
			if _, _, same, _ := sp.get(ctx, ref, v); !same {
				t.Error("a known version was not recognized")
			}
			if err := put(ref, "two", write{match: v}); err != nil {
				t.Fatal(err)
			}
			if err := put(ref, "three", write{match: v}); !errors.Is(err, cloud.ErrCloudObjectChanged) {
				t.Fatalf("written over a newer version: %v", err)
			}
			if got := read(ref); got != "two" {
				t.Fatalf("ref is %q", got)
			}

			chunk := "abcdef" + name
			obj := "objects/ab/cdef" + name
			if err := put(obj, "first", write{keep: true}); err != nil {
				t.Fatal(err)
			}
			if err := put(obj, "second", write{keep: true}); err != nil || read(obj) != "first" {
				t.Fatalf("an object was replaced: %v", err)
			}
			if missing, err := sp.missing(ctx, []string{chunk, "ab0000"}); err != nil || len(missing) != 1 || missing[0] != "ab0000" {
				t.Fatalf("missing %v, %v", missing, err)
			}
			if list, err := sp.list(ctx, "objects/"); err != nil || list["ab/cdef"+name] != 5 {
				t.Fatalf("list %v, %v", list, err)
			}
			if err := sp.remove(ctx, obj); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := sp.get(ctx, obj, ""); !errors.Is(err, cloud.ErrCloudObjectNotFound) {
				t.Fatalf("removed object: %v", err)
			}
			if err := sp.remove(ctx, obj); err != nil {
				t.Fatalf("removing twice: %v", err)
			}

			for _, bad := range []string{"", "../x", "refs/../../x", "/x", `refs\x`, "C:/x", "refs/./x", "a//b"} {
				if err := put(bad, "x", write{}); err == nil {
					t.Errorf("%q was written", bad)
				}
			}
		})
	}
	for _, f := range []string{filepath.Join(srv.store.Root, "x"), filepath.Join(srv.store.Root, "hub", "x"), filepath.Join(filepath.Dir(srv.store.Root), "x")} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s was written", f)
		}
	}
}
