package tx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/index"
	"happynote/kernel/internal/store"
	"happynote/kernel/internal/treenode"
)

const (
	box  = "20260101000000-box0000"
	docA = "20260101000000-doca000"
	docB = "20260101000000-docb000"
)

func id(s string) string { return "20260101000000-" + (s + "0000000")[:7] }

func setup(t *testing.T, docs map[string]string) *Engine {
	t.Helper()
	root := t.TempDir()
	put := func(p, c string) {
		f := filepath.Join(root, "data", box, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(".siyuan/conf.json", `{"name":"Box"}`)
	for doc, children := range docs {
		put(doc+".sy", `{"ID":"`+doc+`","Spec":"2","Type":"NodeDocument","Properties":{"id":"`+doc+`","title":"`+doc[15:19]+`","type":"doc","updated":"20260101000000"},"Children":[`+children+`]}`)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(filepath.Join(root, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	e := New(s, ix)
	e.Reconcile(nil)
	e.WaitIndex()
	t.Cleanup(func() { e.WaitIndex(); ix.Close() })
	return e
}

func para(name, text string) string {
	return `{"ID":"` + id(name) + `","Type":"NodeParagraph","Properties":{"id":"` + id(name) + `","updated":"20260101000000"},"Children":[{"Type":"NodeText","Data":"` + text + `"}]}`
}

func head(name, text, fold string) string {
	return `{"ID":"` + id(name) + `","Type":"NodeHeading","HeadingLevel":2,"Properties":{` + fold + `"id":"` + id(name) + `","updated":"20260101000000"},"Children":[{"Type":"NodeText","Data":"` + text + `"}]}`
}

func quote(name, children string) string {
	return `{"ID":"` + id(name) + `","Type":"NodeBlockquote","Properties":{"id":"` + id(name) + `","updated":"20260101000000"},"Children":[{"Type":"NodeBlockquoteMarker","Data":">"},` + children + `]}`
}

func dom(name, text string) string {
	return `<div data-node-id="` + id(name) + `" data-type="NodeParagraph" class="p"><div contenteditable="true" spellcheck="false">` + text + `</div><div class="protyle-attr" contenteditable="false"></div></div>`
}

// outline prints the block structure, so a test can state it in one line.
func outline(t *testing.T, e *Engine, doc string) string {
	t.Helper()
	var b strings.Builder
	err := e.Read(doc, func(tree *parse.Tree, _ *lute.Lute) error {
		var show func(*ast.Node)
		show = func(p *ast.Node) {
			for n := p.FirstChild; n != nil; n = n.Next {
				if !n.IsBlock() || n.ID == "" {
					continue
				}
				if b.Len() > 0 && !strings.HasSuffix(b.String(), "(") {
					b.WriteByte(' ')
				}
				if n.IsContainerBlock() {
					b.WriteString(strings.TrimRight(n.ID[15:], "0") + "(")
					show(n)
					b.WriteByte(')')
				} else {
					b.WriteString(strings.TrimSpace(n.Content())) // Content may end in a separator
				}
			}
		}
		show(tree.Root)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func do(t *testing.T, e *Engine, ops ...*Op) {
	t.Helper()
	// The editor always sends a way back; undo prefers the saved file over it.
	back := []*Op{{Action: "doUpdateUpdated", ID: ops[0].ID}}
	if _, err := e.Perform(&Transaction{Do: ops, Undo: back}); err != nil {
		t.Fatal(err)
	}
}

func want(t *testing.T, e *Engine, doc, exp string) {
	t.Helper()
	if got := outline(t, e, doc); got != exp {
		t.Fatalf("got  %q\nwant %q", got, exp)
	}
}

func TestEditAndUndo(t *testing.T) {
	e := setup(t, map[string]string{docA: para("a", "one") + "," + para("b", "two")})
	before, _ := e.read(docA)
	do(t, e, &Op{Action: "insert", Data: dom("c", "three"), PreviousID: id("a")})
	want(t, e, docA, "one three two")
	do(t, e, &Op{Action: "update", ID: id("a"), Data: dom("a", "ONE")})
	do(t, e, &Op{Action: "move", ID: id("a"), PreviousID: id("b")})
	want(t, e, docA, "three two ONE")
	do(t, e, &Op{Action: "delete", ID: id("c")})
	want(t, e, docA, "two ONE")
	for range 4 {
		if _, _, err := e.Step(docA, false); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := e.read(docA)
	if string(before) != string(after) {
		t.Fatal("undoing everything must give back the original file")
	}
	if u, r := e.UndoState(docA); u || !r {
		t.Fatal("undo state", u, r)
	}
	for range 4 {
		e.Step(docA, true)
	}
	want(t, e, docA, "two ONE")
}

func TestNoWayBackIsNotHistory(t *testing.T) {
	e := setup(t, map[string]string{docA: para("a", "one")})
	if _, err := e.Perform(&Transaction{Do: []*Op{{Action: "update", ID: id("a"), Data: dom("a", "two")}}}); err != nil {
		t.Fatal(err)
	}
	want(t, e, docA, "two")
	if u, _ := e.UndoState(docA); u {
		t.Fatal("a change the editor cannot show being undone must not be offered")
	}
}

func TestFailureWritesNothing(t *testing.T) {
	e := setup(t, map[string]string{docA: para("a", "one") + "," + para("b", "two")})
	before, _ := e.read(docA)
	for name, bad := range map[string]*Op{
		"unknown block":  {Action: "update", ID: id("zz"), Data: dom("zz", "x")},
		"unknown action": {Action: "explode", ID: id("a")},
		"duplicate ID":   {Action: "insert", Data: dom("b", "x"), PreviousID: id("a")},
		"wrong ID":       {Action: "update", ID: id("a"), Data: dom("q", "x")},
		"empty":          {Action: "update", ID: id("a"), Data: ""},
		"document":       {Action: "delete", ID: docA},
	} {
		if _, err := e.Perform(&Transaction{Do: []*Op{{Action: "update", ID: id("a"), Data: dom("a", "changed")}, bad}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	after, _ := e.read(docA)
	if string(before) != string(after) {
		t.Fatal("a failed transaction changed the file")
	}
}

// The editor never sees blocks under a folded heading, so no edit may lose them.
func TestFoldedContentSurvives(t *testing.T) {
	folded := quote("q", para("p", "intro")+","+head("h", "head", `"fold":"1",`)+","+para("x", "hidden"))
	e := setup(t, map[string]string{docA: folded + "," + para("z", "end")})
	want(t, e, docA, "q(intro head hidden) end")

	var shown string
	e.Read(docA, func(tree *parse.Tree, l *lute.Lute) error {
		shown = RenderVisible([]*ast.Node{treenode.Find(tree, id("q"))}, l)
		return nil
	})
	if strings.Contains(shown, "hidden") || !strings.Contains(shown, "intro") {
		t.Fatalf("editor content: %s", shown)
	}
	do(t, e, &Op{Action: "update", ID: id("q"), Data: strings.Replace(shown, "intro", "INTRO", 1)})
	want(t, e, docA, "q(INTRO head hidden) end")

	if _, err := e.Perform(&Transaction{
		Do:   []*Op{{Action: "delete", ID: id("q")}},
		Undo: []*Op{{Action: "insert", ID: id("q"), NextID: id("z"), Data: shown}},
	}); err != nil {
		t.Fatal(err)
	}
	want(t, e, docA, "end")
	if _, _, err := e.Step(docA, false); err != nil {
		t.Fatal(err)
	}
	want(t, e, docA, "q(INTRO head hidden) end")
}

func TestFoldAndMoveHeading(t *testing.T) {
	e := setup(t, map[string]string{docA: head("h", "head", "") + "," + para("a", "under"), docB: para("b", "other")})
	op := &Op{Action: "foldHeading", ID: id("h")}
	do(t, e, op)
	if ids := op.RetData.([]string); len(ids) != 1 || ids[0] != id("a") {
		t.Fatalf("fold returned %v", op.RetData)
	}
	do(t, e, &Op{Action: "move", ID: id("h"), PreviousID: id("b")})
	want(t, e, docB, "other head under")
	if got := outline(t, e, docA); strings.TrimSpace(got) != "" {
		t.Fatalf("source should hold one empty paragraph, got %q", got)
	}
	op = &Op{Action: "unfoldHeading", ID: id("h")}
	do(t, e, op)
	if !strings.Contains(op.RetData.(string), "under") {
		t.Fatalf("unfold returned %v", op.RetData)
	}
	// A block cannot move into itself.
	e2 := setup(t, map[string]string{docA: quote("q", para("a", "in"))})
	do(t, e2, &Op{Action: "move", ID: id("q"), PreviousID: id("a")})
	want(t, e2, docA, "q(in)")
}

func TestSearchAndBacklinks(t *testing.T) {
	ref := `{"ID":"` + id("r") + `","Type":"NodeParagraph","Properties":{"id":"` + id("r") + `","updated":"20260101000000"},"Children":[{"Type":"NodeTextMark","TextMarkType":"block-ref","TextMarkBlockRefID":"` + id("a") + `","TextMarkBlockRefSubtype":"s","TextMarkTextContent":"see"}]}`
	e := setup(t, map[string]string{docA: para("a", "思源笔记同步 a \\u0026lt; b"), docB: ref})
	for q, n := range map[string]int{"笔记同步": 1, "笔记": 1, "同步 思源": 1, "没有的": 0, "a < b": 1, `"`: 0, "%": 0} {
		hits, err := e.Index.Search(q, "", 10)
		if err != nil || len(hits) != n {
			t.Errorf("%q: %d hits, want %d (%v)", q, len(hits), n, err)
		}
	}
	if b, err := e.Index.Backlinks(docA); err != nil || len(b) != 1 || b[0].ID != id("r") {
		t.Fatalf("backlinks %v %v", b, err)
	}
	do(t, e, &Op{Action: "update", ID: id("a"), Data: dom("a", "全新内容")})
	e.WaitIndex()
	if h, _ := e.Index.Search("笔记同步", "", 10); len(h) != 0 {
		t.Error("old text still found")
	}
	if h, _ := e.Index.Search("全新内容", "", 10); len(h) != 1 {
		t.Error("new text not found")
	}
}

func TestReadDuringWrite(t *testing.T) {
	e := setup(t, map[string]string{docA: para("a", "one")})
	stop := make(chan struct{})
	for range 4 {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					e.read(docA)
				}
			}
		}()
	}
	defer close(stop)
	for range 100 {
		do(t, e, &Op{Action: "update", ID: id("a"), Data: dom("a", "x")})
	}
}

func TestRealWorkspaceSpeed(t *testing.T) {
	src := os.Getenv("SIYUAN_DATA")
	if src == "" {
		t.Skip("SIYUAN_DATA not set")
	}
	root := t.TempDir()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(src); err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(filepath.Join(root, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	e := New(s, ix)
	t0 := time.Now()
	n := e.Reconcile(nil)
	e.WaitIndex()
	t.Logf("first index of %d docs: %v", n, time.Since(t0))
	known, _ := ix.Known()
	t0 = time.Now()
	if err := s.Rescan(known); err != nil {
		t.Fatal(err)
	}
	t.Logf("restart: %d docs to reindex, %v", e.Reconcile(known), time.Since(t0))
	for _, q := range []string{"database", "数据库", "同步", "block reference"} {
		t0 = time.Now()
		h, err := ix.Search(q, "", 64)
		t.Logf("search %q: %d hits in %v %v", q, len(h), time.Since(t0), err)
	}
	var big store.Doc
	for _, d := range s.Docs() {
		if d.Size > big.Size {
			big = d
		}
	}
	var pid string
	e.Read(big.ID, func(tree *parse.Tree, _ *lute.Lute) error {
		for n := tree.Root.FirstChild; n != nil; n = n.Next {
			if n.Type == ast.NodeParagraph {
				pid = n.ID
				break
			}
		}
		return nil
	})
	data := strings.Replace(dom("a", "edited"), id("a"), pid, 1)
	for i := range 3 {
		t0 = time.Now()
		do(t, e, &Op{Action: "update", ID: pid, Data: data})
		t.Logf("edit %d in largest doc (%d KB): %v", i+1, big.Size>>10, time.Since(t0))
	}
	if _, err := e.Perform(&Transaction{Do: []*Op{{Action: "update", ID: "20200101000000-nothere", Data: data}}}); !errors.Is(err, ErrBlockNotFound) {
		t.Errorf("missing block: %v", err)
	}
}
