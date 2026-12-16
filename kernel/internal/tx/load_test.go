package tx

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/88250/lute"

	"happynote/kernel/internal/index"
	"happynote/kernel/internal/store"
)

var topID = regexp.MustCompile(`data-node-id="([^"]+)" data-node-index`)

func ids(p *Page) (out []string) {
	for _, m := range topID.FindAllStringSubmatch(p.Content, -1) {
		out = append(out, m[1])
	}
	return
}

// Scrolling through a long document must show every block once, in order.
func TestScrollCoversDocument(t *testing.T) {
	var parts []string
	for i := range 1000 {
		parts = append(parts, para(fmt.Sprintf("%03dx", i), fmt.Sprint("text ", i)))
	}
	e := setup(t, map[string]string{docA: strings.Join(parts, ",")})
	p, err := e.Page(PageRequest{ID: docA, Size: 48, IncludeDocInfo: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.EOF || !p.Scroll || p.DocInfo.Name != "doca" {
		t.Fatalf("first page eof=%v scroll=%v info=%+v", p.EOF, p.Scroll, p.DocInfo)
	}
	got := ids(p)
	for n := 0; !p.EOF && n < 100; n++ {
		if p, err = e.Page(PageRequest{ID: got[len(got)-1], Mode: 2, Size: 48}); err != nil {
			t.Fatal(err)
		}
		got = append(got, ids(p)...)
	}
	if len(got) != 1000 {
		t.Fatalf("scrolling down showed %d blocks", len(got))
	}
	for i, x := range got {
		if x != id(fmt.Sprintf("%03dx", i)) {
			t.Fatalf("block %d is %s", i, x)
		}
	}
	p, _ = e.Page(PageRequest{ID: docA, Mode: 4, Size: 48})
	up := ids(p)
	if up[len(up)-1] != id("999x") {
		t.Fatal("end page does not end at the last block")
	}
	for n := 0; n < 100; n++ {
		p, _ = e.Page(PageRequest{ID: up[0], Mode: 1, Size: 48})
		up = append(ids(p), up...)
		if p.EOF {
			break
		}
	}
	if len(up) != 1000 {
		t.Fatalf("scrolling up showed %d blocks", len(up))
	}
	if p, _ = e.Page(PageRequest{ID: id("500x"), Mode: 3, Size: 48}); !strings.Contains(p.Content, "text 500<") || p.EOF {
		t.Error("jumping to a block")
	}
}

// The editor takes the end flag on a first page as "nothing to show".
func TestShortAndEmptyDocuments(t *testing.T) {
	e := setup(t, map[string]string{docA: para("a", "only"), docB: ""})
	if p, err := e.Page(PageRequest{ID: docA}); err != nil || p.EOF || !strings.Contains(p.Content, "only") {
		t.Fatalf("short document: %v %+v", err, p)
	}
	p, err := e.Page(PageRequest{ID: docB})
	if err != nil || p.EOF || len(ids(p)) != 1 {
		t.Fatalf("empty document: %v %+v", err, p)
	}
	if again, _ := e.Page(PageRequest{ID: docB}); ids(again)[0] != ids(p)[0] {
		t.Fatal("the paragraph of an empty document changes its ID with every load")
	}
}

func TestPageHidesFolded(t *testing.T) {
	e := setup(t, map[string]string{docA: head("h", "head", `"fold":"1",`) + "," + para("x", "hidden") + "," + head("i", "next", "") + "," + para("y", "shown")})
	p, _ := e.Page(PageRequest{ID: docA})
	if strings.Contains(p.Content, "hidden") || !strings.Contains(p.Content, "shown") || p.EOF {
		t.Fatalf("page: eof=%v %s", p.EOF, p.Content)
	}
	if p, _ = e.Page(PageRequest{ID: id("i")}); !strings.Contains(p.Content, "shown") || strings.Contains(p.Content, ">head<") {
		t.Fatal("zooming into a heading shows its own section")
	}
}

func TestDynamicRefShowsCurrentText(t *testing.T) {
	ref := `{"ID":"` + id("r") + `","Type":"NodeParagraph","Properties":{"id":"` + id("r") + `","updated":"20260101000000"},"Children":[{"Type":"NodeTextMark","TextMarkType":"block-ref","TextMarkBlockRefID":"` + docA + `","TextMarkBlockRefSubtype":"d","TextMarkTextContent":"old name"}]}`
	e := setup(t, map[string]string{docA: para("a", "x"), docB: ref})
	e.Store.WithLute(func(l *lute.Lute) {
		if err := e.Store.Rename(docA, "new <name>", l); err != nil {
			t.Fatal(err)
		}
	})
	e.Reindex(docA)
	e.WaitIndex()
	p, _ := e.Page(PageRequest{ID: docB})
	if !strings.Contains(p.Content, "new &lt;name&gt;") {
		t.Fatal(p.Content)
	}
	raw, _ := e.read(docB)
	if !strings.Contains(string(raw), "old name") {
		t.Error("showing a reference must not rewrite the document")
	}
}

func TestOpenEveryRealDoc(t *testing.T) {
	src := os.Getenv("SIYUAN_DATA")
	if src == "" {
		t.Skip("SIYUAN_DATA not set")
	}
	root := t.TempDir()
	s, _ := store.Open(root)
	s.Import(src)
	ix, err := index.Open(root + "/index.db")
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	e := New(s, ix)
	e.Reconcile(nil)
	e.WaitIndex()
	var worst, total time.Duration
	var name string
	for _, d := range s.Docs() {
		t0 := time.Now()
		p, err := e.Page(PageRequest{ID: d.ID, IncludeDocInfo: true})
		el := time.Since(t0)
		if err != nil || p.Content == "" {
			t.Errorf("%s: %v", d.ID, err)
		}
		if total += el; el > worst {
			worst, name = el, d.Title
		}
	}
	t.Logf("opened %d docs, average %v, slowest %v (%s)", len(s.Docs()), total/time.Duration(len(s.Docs())), worst, name)
}
