package syncer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"golang.org/x/crypto/ssh"

	"happynote/kernel/internal/index"
	"happynote/kernel/internal/store"
	"happynote/kernel/internal/tx"
)

type device struct {
	t *testing.T
	*Syncer
	store *store.Store

	mu      sync.Mutex
	changed []string
	gone    []string
}

func newDevice(t *testing.T, conf Config) *device {
	t.Helper()
	return openDevice(t, t.TempDir(), conf)
}

func openDevice(t *testing.T, dir string, conf Config) *device {
	d := bareDevice(t, dir)
	if err := d.Configure(conf, "correct horse"); err != nil {
		t.Fatal(err)
	}
	d.Syncer.conf.SFTP.HostKey = conf.SFTP.HostKey
	return d
}

// bareDevice has notes and has not been told how to sync.
func bareDevice(t *testing.T, dir string) *device {
	t.Helper()
	ix, err := index.Open(filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := &device{t: t, store: s}
	e := tx.New(s, ix)
	t.Cleanup(func() { e.WaitIndex(); ix.Close() })
	d.Syncer, err = New(e, Events{Status: func(Status) {}, Changed: func(c, g []string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.changed, d.gone = append(d.changed, c...), append(d.gone, g...)
	}})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *device) sync(a Answer) Status {
	d.t.Helper()
	st := d.Sync(context.Background(), a)
	if st.State != "ok" {
		d.t.Fatalf("sync: %+v", st)
	}
	return st
}

func (d *device) box(name string) string {
	b, err := d.store.NewBox(name)
	if err != nil {
		d.t.Fatal(err)
	}
	return b.ID
}

func (d *device) doc(box, parent, title, text string) (id string) {
	d.t.Helper()
	d.store.WithLute(func(l *lute.Lute) {
		doc, err := d.store.NewDoc(box, parent, "", title, paragraph(text), l)
		if err != nil {
			d.t.Fatal(err)
		}
		id = doc.ID
	})
	return
}

func paragraph(text string) []*ast.Node {
	p := &ast.Node{Type: ast.NodeParagraph, ID: ast.NewNodeID()}
	p.SetIALAttr("id", p.ID)
	p.AppendChild(&ast.Node{Type: ast.NodeText, Tokens: []byte(text)})
	return []*ast.Node{p}
}

func (d *device) write(id, text string) {
	d.t.Helper()
	d.store.WithLute(func(l *lute.Lute) {
		tree, err := d.store.Load(id, l)
		if err != nil {
			d.t.Fatal(err)
		}
		tree.Root.FirstChild.FirstChild.Tokens = []byte(text)
		if err := d.store.Save(tree, l); err != nil {
			d.t.Fatal(err)
		}
	})
}

// tree lists "path of titles: text" for every document.
func (d *device) tree() (out []string) {
	d.t.Helper()
	shown := 0 // the tree in the window is built this way
	var walk func(box, parent string)
	walk = func(box, parent string) {
		for _, c := range d.store.Children(box, parent) {
			if shown++; shown > 1000 {
				d.t.Fatal("the tree never ends")
			}
			walk(box, c.ID)
		}
	}
	for _, b := range d.store.Boxes() {
		walk(b.ID, "")
	}
	if n := len(d.store.Docs()); n != shown {
		d.t.Fatalf("%d documents, but the tree shows %d", n, shown)
	}
	for _, doc := range d.store.Docs() {
		d.store.WithLute(func(l *lute.Lute) {
			t, err := d.store.Load(doc.ID, l)
			if err != nil {
				d.t.Fatal(err)
			}
			title, _, _ := strings.Cut(d.store.HPath(doc.ID), "（冲突副本")
			out = append(out, title+": "+t.Root.FirstChild.Text())
		})
	}
	sort.Strings(out)
	return
}

func (d *device) want(docs ...string) {
	d.t.Helper()
	sort.Strings(docs)
	if got := d.tree(); !slices.Equal(got, docs) {
		d.t.Fatalf("documents:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(docs, "\n  "))
	}
	if err := d.store.Rescan(nil); err != nil {
		d.t.Fatal(err)
	}
	if got := d.tree(); !slices.Equal(got, docs) {
		d.t.Fatalf("after reading the folder again:\n  %s", strings.Join(got, "\n  "))
	}
}

func remotes(t *testing.T, f func(t *testing.T, conf Config)) {
	t.Run("sftp", func(t *testing.T) { f(t, newSSH(t).conf) })
	t.Run("webdav", func(t *testing.T) { f(t, newWebDAV(t)) })
	t.Run("s3", func(t *testing.T) { f(t, newS3(t)) })
	t.Run("server", func(t *testing.T) { f(t, newServer(t).login) })
}

func TestTwoDevices(t *testing.T) {
	remotes(t, func(t *testing.T, conf Config) {
		a, b := newDevice(t, conf), newDevice(t, conf)
		box := a.box("Work")
		one, two := a.doc(box, "", "one", "first"), a.doc(box, "", "two", "second")
		asset := filepath.Join(a.store.Data, "assets", "big.bin")
		big := []byte(strings.Repeat("0123456789abcdef", 1<<17)) // 2 MB
		if err := os.WriteFile(asset, big, 0o644); err != nil {
			t.Fatal(err)
		}
		a.sync(Answer{})

		st := b.Sync(context.Background(), Answer{})
		if conf.Kind == "server" { // logging in said to sync with the notes there
			if st.State != "ok" {
				t.Fatalf("first sync with a server: %+v", st)
			}
		} else if st.State != "confirm" || st.Remote == nil || st.Remote.Files < 4 {
			t.Fatalf("a place with data must be confirmed first: %+v", st)
		} else {
			b.want()
		}
		b.sync(Answer{Merge: true})
		b.want("/one: first", "/two: second")
		if got, _ := os.ReadFile(filepath.Join(b.store.Data, "assets", "big.bin")); string(got) != string(big) {
			t.Fatal("attachment differs")
		}
		if len(b.store.Boxes()) != 1 || b.store.Boxes()[0].Name != "Work" {
			t.Fatal("notebook did not arrive")
		}

		b.write(one, "edited on b")
		b.doc(box, one, "child", "new")
		if _, err := b.store.Remove(two); err != nil {
			t.Fatal(err)
		}
		b.sync(Answer{})
		a.sync(Answer{})
		a.want("/one: edited on b", "/one/child: new")
		if !slices.Contains(a.changed, one) || !slices.Contains(a.gone, two) {
			t.Fatalf("windows were not told: changed %v, gone %v", a.changed, a.gone)
		}
		a.sync(Answer{})
		b.sync(Answer{})
		b.want("/one: edited on b", "/one/child: new")
		if n, _, err := b.Clean(context.Background()); err != nil || n == 0 {
			t.Fatalf("clean: %d objects, %v", n, err)
		}
		c := newDevice(t, conf)
		c.sync(Answer{Merge: true})
		c.want("/one: edited on b", "/one/child: new")
	})
}

func pair(t *testing.T) (a, b *device, box, id string) {
	conf := newSSH(t).conf
	a, b = newDevice(t, conf), newDevice(t, conf)
	box = a.box("Work")
	id = a.doc(box, "", "doc", "base")
	a.sync(Answer{})
	b.sync(Answer{Merge: true})
	return
}

func settle(a, b *device) {
	a.t.Helper()
	for range 2 {
		a.sync(Answer{})
		b.sync(Answer{})
	}
}

func TestBothEdited(t *testing.T) {
	a, b, _, id := pair(t)
	a.write(id, "from a")
	b.write(id, "from b")
	a.sync(Answer{})
	if st := b.sync(Answer{}); len(st.Copies) != 1 {
		t.Fatalf("conflict was not reported: %+v", st)
	}
	settle(a, b)
	for _, d := range []*device{a, b} {
		d.want("/doc: from b", "/doc: from a")
	}
}

func TestMovedAndEdited(t *testing.T) {
	for _, moverFirst := range []bool{true, false} {
		a, b, box, id := pair(t)
		other := a.doc(box, "", "folder", "x")
		settle(a, b)
		if err := a.store.Move(id, box, other, -1); err != nil {
			t.Fatal(err)
		}
		b.write(id, "from b")
		if moverFirst {
			settle(a, b)
		} else {
			settle(b, a)
		}
		settle(a, b)
		for _, d := range []*device{a, b} {
			d.want("/folder: x", "/folder/doc: from b")
		}
	}
}

func TestParentDeletedOrMoved(t *testing.T) {
	a, b, box, id := pair(t)
	keep := a.doc(box, "", "keep", "x")
	settle(a, b)
	if _, err := a.store.Remove(id); err != nil {
		t.Fatal(err)
	}
	b.doc(box, id, "orphan", "written on b")
	if err := a.store.Move(keep, a.box("Other"), "", -1); err != nil {
		t.Fatal(err)
	}
	b.doc(box, keep, "late", "also b")
	settle(a, b)
	for _, d := range []*device{a, b} {
		d.want("/orphan: written on b", "/keep: x", "/keep/late: also b")
	}
}

func TestMovedIntoEachOther(t *testing.T) {
	a, b, box, one := pair(t)
	two := a.doc(box, "", "two", "y")
	settle(a, b)
	if err := a.store.Move(one, box, two, -1); err != nil {
		t.Fatal(err)
	}
	if err := b.store.Move(two, box, one, -1); err != nil {
		t.Fatal(err)
	}
	settle(a, b)
	if x, y := a.tree(), b.tree(); len(x) != 2 || !slices.Equal(x, y) {
		t.Fatalf("a %v, b %v", x, y)
	}
}

func TestDeletedNotebook(t *testing.T) {
	a, b, box, id := pair(t)
	if _, err := a.store.RemoveBox(box); err != nil {
		t.Fatal(err)
	}
	b.write(id, "still needed")
	settle(a, b)
	for _, d := range []*device{a, b} {
		d.want("/doc: still needed")
		if d.store.Boxes()[0].Name != "Work" {
			t.Fatal("the notebook lost its name")
		}
	}
}

func TestAnotherPlace(t *testing.T) {
	a, _, _, id := pair(t)
	second := newSSH(t)
	c := newDevice(t, second.conf)
	c.doc(c.box("Home"), "", "theirs", "z")
	c.sync(Answer{})

	if err := a.Configure(second.conf, ""); err == nil {
		// The password field was filled in; leaving it empty must not send the old one.
		next := second.conf
		next.SFTP.Password = ""
		next.SFTP.Port++
		if err := a.Configure(next, ""); err == nil {
			t.Fatal("a saved password was reused for another server")
		}
	} else {
		t.Fatal(err)
	}
	if st := a.Sync(context.Background(), Answer{}); st.State != "host" || st.HostKey != second.fingerprint() {
		t.Fatalf("a new server must be confirmed: %+v", st)
	}
	if st := a.Sync(context.Background(), Answer{HostKey: second.fingerprint()}); st.State != "confirm" {
		t.Fatalf("%+v", st)
	}
	a.sync(Answer{Merge: true})
	a.want("/doc: base", "/theirs: z")
	c.sync(Answer{})
	c.want("/doc: base", "/theirs: z")
	_ = id
}

func TestRefusals(t *testing.T) {
	remotes(t, func(t *testing.T, conf Config) {
		if conf.Kind == "server" {
			t.Skip("a server gives the key; TestServerRefusals tests its own")
		}
		a := newDevice(t, conf)
		a.doc(a.box("Work"), "", "doc", "x")
		a.sync(Answer{})

		b := newDevice(t, conf)
		if err := b.Configure(conf, "another password"); err != nil {
			t.Fatal(err)
		}
		b.Syncer.conf.SFTP.HostKey = conf.SFTP.HostKey
		if st := b.Sync(context.Background(), Answer{Merge: true}); st.State != "error" || !strings.Contains(st.Msg, "同步密码") {
			t.Fatalf("wrong sync password: %+v", st)
		}
		b.want()

		bad := conf
		bad.SFTP.Password, bad.WebDAV.Password, bad.S3.AccessKey = "wrong", "wrong", "wrong"
		c := newDevice(t, bad)
		if st := c.Sync(context.Background(), Answer{}); st.State != "error" {
			t.Fatalf("wrong login: %+v", st)
		} else if !strings.Contains(st.Msg, "登录") {
			t.Fatal(st.Msg)
		}
		a.sync(Answer{})
		a.want("/doc: x")
	})
}

func TestKeyFile(t *testing.T) {
	srv := newSSH(t)
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(key, "", []byte("key password"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	if srv.allow, err = ssh.NewPublicKey(pub); err != nil {
		t.Fatal(err)
	}
	conf := srv.conf
	conf.SFTP.Password, conf.SFTP.KeyFile = "", file
	a := newDevice(t, conf)
	a.doc(a.box("Work"), "", "doc", "x")
	if st := a.Sync(context.Background(), Answer{}); !strings.Contains(st.Msg, "密钥密码") {
		t.Fatalf("%+v", st)
	}
	conf.SFTP.KeyPassword = "key password"
	if err := a.Configure(conf, ""); err != nil {
		t.Fatal(err)
	}
	a.sync(Answer{})
}

func TestServerChangedItsKey(t *testing.T) {
	srv := newSSH(t)
	a := newDevice(t, srv.conf)
	a.doc(a.box("Work"), "", "doc", "x")
	a.sync(Answer{})
	srv.newKey(t)
	if st := a.Sync(context.Background(), Answer{}); st.State != "error" || !strings.Contains(st.Msg, "指纹") {
		t.Fatalf("%+v", st)
	}
}

func TestBrokenConnection(t *testing.T) {
	srv := newSSH(t)
	a := newDevice(t, srv.conf)
	box := a.box("Work")
	for i := range 20 {
		a.doc(box, "", "doc", strings.Repeat("x", i+1))
	}
	tree := a.tree()
	failures := 0
	for cut := int64(3000); ; cut += 2500 {
		srv.cut.Store(cut)
		st := a.Sync(context.Background(), Answer{})
		srv.cut.Store(0)
		if st.State == "ok" {
			break
		}
		failures++
		if failures > 200 {
			t.Fatal("never finished")
		}
	}
	if failures == 0 {
		t.Fatal("the connection never broke")
	}
	b := newDevice(t, srv.conf)
	b.sync(Answer{Merge: true})
	b.want(tree...)
	t.Log("broken connections:", failures)
}

func TestSecretsStayHere(t *testing.T) {
	a := newDevice(t, newSSH(t).conf)
	v := a.View()
	if v.SFTP.Password != "" || v.Key != nil || !v.Has["sftp"] || !v.Has["key"] {
		t.Fatalf("%+v", v)
	}
	if a.Syncer.conf.SFTP.Password != "secret" {
		t.Fatal("the saved password was lost")
	}
}

func TestPlan(t *testing.T) {
	var p plan
	now := time.Now()
	if !p.due(now, 0, -1) {
		t.Fatal("must sync at start")
	}
	p.done(now, true)
	check := func(after time.Duration, edits int64, want bool) {
		t.Helper()
		if got := p.due(now.Add(after), edits, 0); got != want {
			t.Fatalf("after %v: %v", after, got)
		}
	}
	check(time.Minute, 0, false)
	check(time.Minute+time.Second, 1, false)
	check(time.Minute+10*time.Second, 1, false)
	check(time.Minute+17*time.Second, 1, true)
	p.done(now, true)
	for i := range 11 { // typing without a pause
		check(time.Duration(i)*10*time.Second, int64(i+2), false)
	}
	check(longest, 99, true)
	p.done(now, false)
	p.done(now, false)
	check(90*time.Second, 100, false)
	check(2*time.Minute, 100, true)
	p.done(now, true)
	check(interval, 0, false) // no edits: look first, sync only if something changed
	if p.idle(now.Add(interval - time.Second)) {
		t.Fatal("looks too early")
	}
	if !p.idle(now.Add(interval)) {
		t.Fatal("never looks for changes made elsewhere")
	}
	p.looked(now.Add(interval))
	if p.idle(now.Add(interval + time.Minute)) {
		t.Fatal("looks again right after a look")
	}
	check(interval+time.Minute, 101, false)
	check(interval+time.Minute+quiet, 101, true) // an edit after a look still syncs
}

func TestFingerprint(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "box", "one.sy")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour) // a sync writes files with the time of their change
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-time.Minute)
	sum, fresh, err := fingerprint(dir, since)
	if err != nil || fresh {
		t.Fatalf("fresh %v, %v", fresh, err)
	}
	if again, _, _ := fingerprint(dir, since); again != sum {
		t.Fatal("the same folder sums up differently")
	}
	differs := func(why string, wantFresh bool) {
		t.Helper()
		now, fresh, err := fingerprint(dir, since)
		if err != nil || now == sum || fresh != wantFresh {
			t.Fatalf("%s: same sum %v, fresh %v, %v", why, now == sum, fresh, err)
		}
		sum = now
	}
	if err := os.WriteFile(file, []byte("one, edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	differs("edited", true)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	differs("time of change", false)
	ahead := time.Now().Add(time.Hour) // a clock ahead elsewhere
	if err := os.Chtimes(file, ahead, ahead); err != nil {
		t.Fatal(err)
	}
	differs("time ahead", false)
	if err := os.Rename(file, filepath.Join(dir, "box", "two.sy")); err != nil {
		t.Fatal(err)
	}
	differs("renamed", false)
}

// A device looks before it syncs, and finds nothing to do right after a sync.
func TestLook(t *testing.T) {
	remotes(t, func(t *testing.T, conf Config) {
		// File times move in steps of up to 16 ms on Windows: let the clock pass
		// what was just written, or a sync right after cannot tell it was older.
		later := func() { time.Sleep(50 * time.Millisecond) }
		a, b := newDevice(t, conf), newDevice(t, conf)
		box := a.box("Work")
		one := a.doc(box, "", "one", "first")
		a.look(true, "before the first sync")
		later()
		a.sync(Answer{})
		a.look(false, "right after a sync")

		b.sync(Answer{Merge: true})
		b.look(false, "after a sync that brought documents")
		if n := b.engine.Edits(); n != 0 {
			t.Fatalf("what a sync brought counts as %d edits, and would be synced back", n)
		}
		a.sync(Answer{})
		a.look(false, "right after a sync")

		// Another program puts a file in the notes folder.
		if err := os.WriteFile(filepath.Join(a.store.Data, "assets", "photo.png"), []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
		a.look(true, "a file added by another program")
		later()
		a.sync(Answer{})
		a.look(false, "right after a sync")

		b.sync(Answer{})
		b.write(one, "edited on b")
		b.look(true, "edited here")
		later()
		b.sync(Answer{})
		b.look(false, "right after a sync")
		a.look(true, "another device synced")
		a.sync(Answer{})
		a.want("/one: edited on b")
		a.look(false, "right after a sync")

		if err := a.Configure(conf, "correct horse"); err != nil {
			t.Fatal(err)
		}
		a.look(true, "after the settings were saved")
	})
}

func (d *device) look(want bool, why string) {
	d.t.Helper()
	d.Syncer.mu.Lock()
	conf, hub := d.Syncer.conf, d.Syncer.hub
	d.Syncer.mu.Unlock()
	if got := d.Syncer.changed(context.Background(), conf, hub); got != want {
		d.Syncer.mu.Lock()
		here := d.Syncer.here
		d.Syncer.mu.Unlock()
		sum, _, _ := fingerprint(d.store.Data, time.Time{})
		behind, err := d.behind(context.Background(), conf, hub)
		d.t.Fatalf("%s: something to sync is %v (fingerprint kept %v, folder unchanged %v, behind %v %v)",
			why, got, here != "", sum == here, behind, err)
	}
}
