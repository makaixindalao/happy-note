package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/88250/lute"
)

const (
	boxID = "20260101000000-box0000"
	docID = "20260101000001-doc0000"
)

func sample(extra string) string {
	return `{"ID":"` + docID + `","Spec":"2","Type":"NodeDocument",` + extra + `"Properties":{"id":"` + docID + `","title":"Hello","type":"doc","updated":"20260101000001"},"Children":[{"ID":"20260101000002-par0000","Type":"NodeParagraph","Properties":{"id":"20260101000002-par0000","updated":"20260101000002"},"Children":[{"Type":"NodeText","Data":"body"}]}]}`
}

func source(t *testing.T, doc string) string {
	t.Helper()
	dir := t.TempDir()
	put := func(p, c string) {
		f := filepath.Join(dir, "data", filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(boxID+"/.siyuan/conf.json", `{"name":"Box","sort":3}`)
	put(boxID+"/.siyuan/sort.json", `{"`+docID+`":7}`)
	put(boxID+"/"+docID+".sy", doc)
	put("assets/a.png", "png")
	put("20260101000000-secret0/.siyuan/conf.json", `{"name":"S","encrypted": true}`)
	return dir
}

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestImport(t *testing.T) {
	s, src := open(t), source(t, sample(""))
	rep, err := s.Import(src)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Notebooks != 1 || rep.Docs != 1 || rep.Assets != 1 || len(rep.Encrypted) != 1 || len(rep.Failed) != 0 {
		t.Fatalf("report %+v", rep)
	}
	if d, ok := s.Doc(docID); !ok || d.Title != "Hello" || d.Sort != 7 || s.HPath(docID) != "/Hello" {
		t.Fatalf("doc %+v", d)
	}
	// A second import must not overwrite local edits.
	s.WithLute(func(l *lute.Lute) {
		tree, err := s.Load(docID, l)
		if err != nil {
			t.Fatal(err)
		}
		tree.Root.SetIALAttr("title", "Edited")
		if err := s.Save(tree, l); err != nil {
			t.Fatal(err)
		}
	})
	rep, err = s.Import(src)
	if err != nil || len(rep.Conflicts) != 1 {
		t.Fatalf("conflicts %+v err %v", rep, err)
	}
	if d, _ := s.Doc(docID); d.Title != "Edited" {
		t.Fatalf("local edit lost: %+v", d)
	}
}

func TestUnknownFieldIsReadOnly(t *testing.T) {
	s := open(t)
	if _, err := s.Import(source(t, sample(`"FutureField":"keep me",`))); err != nil {
		t.Fatal(err)
	}
	s.WithLute(func(l *lute.Lute) {
		tree, err := s.Load(docID, l)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Save(tree, l); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("want read-only, got %v", err)
		}
	})
	raw, _ := os.ReadFile(filepath.Join(s.Data, boxID, docID+".sy"))
	if !strings.Contains(string(raw), "keep me") {
		t.Fatal("original content changed")
	}
}

func TestFileRejectsEscape(t *testing.T) {
	s := open(t)
	for _, p := range []string{"/../x.sy", "x.sy", "/a/../../x.sy", "/C:/x.sy"} {
		if f, err := s.File(boxID, p); err == nil {
			t.Errorf("%q allowed as %s", p, f)
		}
	}
	if _, err := s.Import(s.Root); err == nil {
		t.Error("importing the workspace into itself must fail")
	}
}

func TestImportRealWorkspace(t *testing.T) {
	src := os.Getenv("SIYUAN_DATA")
	if src == "" {
		t.Skip("SIYUAN_DATA not set")
	}
	s := open(t)
	t0 := time.Now()
	rep, err := s.Import(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("import %v: boxes=%d docs=%d assets=%d conflicts=%d failed=%v", time.Since(t0), rep.Notebooks, rep.Docs, rep.Assets, len(rep.Conflicts), rep.Failed)
	t0 = time.Now()
	if err := s.Rescan(nil); err != nil {
		t.Fatal(err)
	}
	cold := time.Since(t0)
	known := map[string]*Doc{}
	for _, d := range s.Docs() {
		known[d.ID] = &d
	}
	t0 = time.Now()
	s.Rescan(known)
	t.Logf("docs listed=%d scan reading headers=%v, with known list=%v", len(s.Docs()), cold, time.Since(t0))
}
