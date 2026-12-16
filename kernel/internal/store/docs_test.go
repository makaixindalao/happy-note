package store

import (
	"html"
	"os"
	"path/filepath"
	"testing"

	"github.com/88250/lute"
)

func TestDocLifecycle(t *testing.T) {
	s := open(t)
	b, err := s.NewBox("Work")
	if err != nil {
		t.Fatal(err)
	}
	s.WithLute(func(l *lute.Lute) {
		mk := func(parent, title string) Doc {
			d, err := s.NewDoc(b.ID, parent, "", title, nil, l)
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		a, c := mk("", "A"), mk("", "C")
		kid := mk(a.ID, "Kid")
		grand := mk(kid.ID, "Grand")
		title := `1 < 2 & "q" {x}`
		if err := s.Rename(kid.ID, title, l); err != nil {
			t.Fatal(err)
		}
		if d, _ := s.Doc(kid.ID); html.UnescapeString(d.Title) != title {
			t.Fatalf("title %q", d.Title)
		}
		if err := s.Move(a.ID, b.ID, kid.ID, -1); err == nil {
			t.Fatal("moved into its own child")
		}
		if err := s.Move(kid.ID, b.ID, c.ID, 0); err != nil {
			t.Fatal(err)
		}
		if err := s.Move(c.ID, b.ID, "", 0); err != nil {
			t.Fatal(err)
		}
		check := func() {
			top := s.Children(b.ID, "")
			if len(top) != 2 || top[0].ID != c.ID || top[1].ID != a.ID {
				t.Fatalf("order %v", top)
			}
			if d, ok := s.Doc(grand.ID); !ok || d.Parent() != kid.ID || d.Path != "/"+c.ID+"/"+kid.ID+"/"+grand.ID+".sy" {
				t.Fatalf("grandchild %+v", d)
			}
		}
		check()
		if err := s.Rescan(nil); err != nil { // memory and disk must agree
			t.Fatal(err)
		}
		check()
		if _, err := os.Stat(filepath.Join(s.Data, b.ID, a.ID)); err == nil {
			t.Error("empty folder left behind")
		}
		gone, err := s.Remove(c.ID)
		if err != nil || len(gone) != 3 {
			t.Fatalf("removed %v %v", gone, err)
		}
		kept, _ := filepath.Glob(filepath.Join(s.Root, "trash", "*", b.ID, c.ID, kid.ID, grand.ID+".sy"))
		if len(kept) != 1 {
			t.Error("removed documents must stay in the trash folder")
		}
		s.Rescan(nil)
		if n := len(s.Docs()); n != 1 {
			t.Errorf("%d documents left", n)
		}
	})
}
