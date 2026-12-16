package server

import (
	"errors"
	"html"
	"path"
	"sort"
	"strings"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/store"
	"happynote/kernel/internal/tx"
)

// pushTree tells open windows to refresh their document tree.
func (s *Server) pushTree() { s.hub.push(event{Cmd: "reloadTree"}, "") }

type treeNode struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Icon     string `json:"icon"`
	Path     string `json:"path"`
	Notebook string `json:"notebook"`
	Children int    `json:"children"`
}

// docPath finds a document by the path the editor knows it by.
func (s *Server) docPath(box, p string) (store.Doc, error) {
	d, ok := s.Store.Doc(strings.TrimSuffix(path.Base(p), ".sy"))
	if !ok || box != "" && d.Box != box {
		return d, errors.New("找不到这篇文档，它可能已被移动或删除")
	}
	return d, nil
}

func notebookList(boxes []*store.Box) []obj {
	list := []obj{}
	for _, b := range boxes {
		list = append(list, obj{"id": b.ID, "name": b.Name, "icon": b.Icon, "sort": b.Sort, "closed": false, "sortMode": 6})
	}
	return list
}

// docsUnder groups the documents by what holds them, in tree order: "box:"
// and a notebook for those at notebook level, otherwise the parent document.
func (s *Server) docsUnder() map[string][]store.Doc {
	under := map[string][]store.Doc{}
	for _, d := range s.Store.Docs() {
		key := d.Parent()
		if key == "" {
			key = "box:" + d.Box
		}
		under[key] = append(under[key], d)
	}
	for _, list := range under {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Sort != list[j].Sort {
				return list[i].Sort < list[j].Sort
			}
			return list[i].ID < list[j].ID
		})
	}
	return under
}

func treeNodes(under map[string][]store.Doc, key string) []treeNode {
	list := under[key]
	out := make([]treeNode, len(list))
	for i, d := range list {
		out[i] = treeNode{d.ID, html.UnescapeString(d.Title), d.Icon, d.Path, d.Box, len(under[d.ID])}
	}
	return out
}

// Documents sent ahead of time by tree/view, at most.
const treeAhead = 1000

func (s *Server) treeRoutes() {
	api(s, "notebook/lsNotebooks", func(struct{}) (any, error) {
		return obj{"notebooks": notebookList(s.Store.Boxes())}, nil
	})
	api(s, "notebook/createNotebook", func(q struct {
		Name string `json:"name"`
	}) (any, error) {
		b, err := s.Store.NewBox(q.Name)
		if err == nil {
			s.pushTree()
		}
		return b, err
	})
	api(s, "notebook/renameNotebook", func(q struct {
		ID   string `json:"notebook"`
		Name string `json:"name"`
	}) (any, error) {
		err := s.Store.RenameBox(q.ID, q.Name)
		if err == nil {
			s.hub.push(event{Cmd: "renamenotebook", Data: obj{"box": q.ID, "name": q.Name}}, "")
			s.pushTree()
		}
		return nil, err
	})
	api(s, "notebook/removeNotebook", func(q struct {
		ID string `json:"notebook"`
	}) (any, error) {
		var gone []string
		err := s.Engine.Lock(func() (err error) {
			gone, err = s.Store.RemoveBox(q.ID)
			return
		})
		if err == nil {
			s.Engine.Reindex(gone...)
			s.hub.push(event{Cmd: "removeDoc", Data: obj{"ids": gone}}, "")
			s.pushTree()
		}
		return nil, err
	})

	// The children of one document or notebook.
	api(s, "tree/children", func(q struct {
		Notebook string `json:"notebook"`
		Parent   string `json:"parent"`
	}) (any, error) {
		key := q.Parent
		if key == "" {
			key = "box:" + q.Notebook
		}
		return treeNodes(s.docsUnder(), key), nil
	})
	// Everything the document tree shows, in one answer, however deep it is
	// open: the notebooks and the children of each open one ("box:" and its
	// ID) or open document. Closed ones that have children come along too, up
	// to treeAhead documents, so unfolding them needs no wait. Huge trees
	// still open at once, because closed ones send only one level.
	api(s, "tree/view", func(q struct {
		Open []string `json:"open"`
	}) (any, error) {
		open := map[string]bool{}
		for _, key := range q.Open {
			open[key] = true
		}
		under := s.docsUnder()
		lists := map[string][]treeNode{}
		var closed []string
		var show func(key string, ahead bool)
		show = func(key string, ahead bool) {
			if _, done := lists[key]; done {
				return // a broken folder structure could otherwise go round forever
			}
			lists[key] = treeNodes(under, key)
			for _, d := range under[key] {
				if len(under[d.ID]) == 0 {
					continue
				}
				if open[d.ID] {
					show(d.ID, ahead) // shown as soon as its closed ancestor opens
				} else if !ahead {
					closed = append(closed, d.ID)
				}
			}
		}
		boxes := s.Store.Boxes()
		for _, b := range boxes {
			if key := "box:" + b.ID; open[key] {
				show(key, false)
			} else {
				closed = append(closed, key)
			}
		}
		sent := 0
		for _, key := range closed {
			if n := len(under[key]); sent+n <= treeAhead {
				sent += n
				show(key, true)
			}
		}
		return obj{"notebooks": notebookList(boxes), "lists": lists}, nil
	})
	// The documents above one, to open the tree at it.
	api(s, "tree/ancestors", func(q blockQuery) (any, error) {
		d, ok := s.Store.Doc(q.ID)
		if !ok {
			return nil, errors.New("找不到这篇文档，它可能已被移动或删除")
		}
		ids := strings.Split(strings.Trim(strings.TrimSuffix(d.Path, ".sy"), "/"), "/")
		return obj{"notebook": d.Box, "ids": ids}, nil
	})

	api(s, "filetree/getHPathByID", func(q blockQuery) (any, error) {
		return html.UnescapeString(s.Store.HPath(s.Engine.Root(q.ID))), nil
	})
	api(s, "filetree/getFullHPathByID", func(q blockQuery) (any, error) {
		d, ok := s.Store.Doc(s.Engine.Root(q.ID))
		if !ok {
			return nil, store.ErrNotFound
		}
		name := ""
		for _, b := range s.Store.Boxes() {
			if b.ID == d.Box {
				name = b.Name
			}
		}
		return name + html.UnescapeString(s.Store.HPath(d.ID)), nil
	})
	api(s, "filetree/createDocByParent", func(q struct {
		Notebook string `json:"notebook"`
		Parent   string `json:"parentID"`
		ID       string `json:"id"`
		Title    struct {
			Text string `json:"text"`
		} `json:"title"`
		Markdown string `json:"markdown"`
	}) (any, error) {
		var d store.Doc
		err := s.Engine.Lock(func() (err error) {
			s.Store.WithLute(func(l *lute.Lute) {
				var blocks []*ast.Node
				if strings.TrimSpace(q.Markdown) != "" {
					blocks = markdownBlocks(q.Markdown, l)
				}
				d, err = s.Store.NewDoc(q.Notebook, q.Parent, q.ID, q.Title.Text, blocks, l)
			})
			return
		})
		if err != nil {
			return nil, err
		}
		s.Engine.Reindex(d.ID)
		s.pushTree()
		return obj{"id": d.ID, "commitState": "committed", "document": obj{"id": d.ID, "notebook": d.Box, "path": d.Path, "title": html.UnescapeString(d.Title)}}, nil
	})
	api(s, "filetree/renameDoc", func(q struct {
		Notebook string `json:"notebook"`
		Path     string `json:"path"`
		Title    string `json:"title"`
	}) (any, error) {
		d, err := s.docPath(q.Notebook, q.Path)
		if err != nil {
			return nil, err
		}
		err = s.Engine.Lock(func() (err error) {
			s.Store.WithLute(func(l *lute.Lute) { err = s.Store.Rename(d.ID, q.Title, l) })
			return
		})
		if err != nil {
			return nil, err
		}
		s.Engine.Reindex(d.ID)
		d, _ = s.Store.Doc(d.ID)
		title := html.UnescapeString(d.Title)
		s.hub.push(event{Cmd: "rename", Data: obj{"box": d.Box, "id": d.ID, "path": d.Path, "title": title,
			"refText": html.EscapeString(tx.RefText(title)), "empty": false}}, "")
		s.pushTree()
		return nil, nil
	})
	api(s, "filetree/removeDoc", func(q struct {
		Notebook string `json:"notebook"`
		Path     string `json:"path"`
	}) (any, error) {
		d, err := s.docPath(q.Notebook, q.Path)
		if err != nil {
			return nil, err
		}
		var gone []string
		err = s.Engine.Lock(func() (err error) {
			gone, err = s.Store.Remove(d.ID)
			return
		})
		if err != nil {
			return nil, err
		}
		s.Engine.Reindex(gone...)
		s.hub.push(event{Cmd: "removeDoc", Data: obj{"ids": gone}}, "")
		s.pushTree()
		return nil, nil
	})
	api(s, "tree/move", func(q struct {
		ID       string `json:"id"`
		Notebook string `json:"notebook"`
		Parent   string `json:"parent"`
		Index    int    `json:"index"`
	}) (any, error) {
		return nil, s.move(q.ID, q.Notebook, q.Parent, q.Index)
	})
	api(s, "filetree/moveDocs", func(q struct {
		From []string `json:"fromPaths"`
		Box  string   `json:"toNotebook"`
		To   string   `json:"toPath"`
	}) (any, error) {
		parent := strings.TrimSuffix(path.Base(q.To), ".sy")
		if q.To == "/" {
			parent = ""
		}
		for _, p := range q.From {
			if err := s.move(strings.TrimSuffix(path.Base(p), ".sy"), q.Box, parent, -1); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	api(s, "tree/find", func(q struct {
		Query     string   `json:"query"`
		Notebooks bool     `json:"notebooks"`
		Without   []string `json:"without"` // these documents and everything below them
	}) (any, error) {
		return s.findDocs(q.Query, q.Notebooks, q.Without), nil
	})

	// Headings of a document, for the outline.
	onBlock(s, "outline/getDocOutline", func(t *parse.Tree, _ *ast.Node, _ *lute.Lute) any {
		out := []obj{}
		ast.Walk(t.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
			if entering && n.Type == ast.NodeHeading {
				out = append(out, obj{"id": n.ID, "name": plain(n), "level": n.HeadingLevel})
				return ast.WalkSkipChildren
			}
			return ast.WalkContinue
		})
		return out
	})
}

// markdownBlocks turns Markdown into blocks with IDs.
func markdownBlocks(md string, l *lute.Lute) (out []*ast.Node) {
	t := l.BlockDOM2Tree(l.Md2BlockDOM(md, false))
	for c := t.Root.FirstChild; c != nil; {
		next := c.Next
		if c.Type != ast.NodeKramdownBlockIAL {
			c.Unlink()
			out = append(out, c)
		}
		c = next
	}
	return
}

func (s *Server) move(id, box, parent string, index int) error {
	from, ok := s.Store.Doc(id)
	if !ok {
		return errors.New("找不到这篇文档，它可能已被移动或删除")
	}
	old := map[string]store.Doc{}
	for _, d := range s.Store.Docs() {
		if d.Box == from.Box && strings.HasPrefix(d.Path, strings.TrimSuffix(from.Path, ".sy")) {
			old[d.ID] = d
		}
	}
	if err := s.Engine.Lock(func() error { return s.Store.Move(id, box, parent, index) }); err != nil {
		return err
	}
	for id, was := range old {
		if d, _ := s.Store.Doc(id); d.Path != was.Path || d.Box != was.Box {
			s.Engine.Reindex(id)
			s.hub.push(event{Cmd: "moveDoc", Data: obj{"fromNotebook": was.Box, "fromPath": was.Path, "toNotebook": d.Box, "newPath": d.Path}}, "")
		}
	}
	s.pushTree()
	return nil
}

// findDocs lists documents whose title contains every word, best matches first.
func (s *Server) findDocs(query string, notebooks bool, without []string) []obj {
	words := strings.Fields(strings.ToLower(query))
	matches := func(title string) bool {
		title = strings.ToLower(title)
		for _, w := range words {
			if !strings.Contains(title, w) {
				return false
			}
		}
		return true
	}
	out, names := []obj{}, map[string]string{}
	for _, b := range s.Store.Boxes() {
		names[b.ID] = b.Name
		if notebooks && matches(b.Name) {
			out = append(out, obj{"title": b.Name, "hPath": "笔记本", "path": "/", "notebook": b.ID, "icon": b.Icon})
		}
	}
	docs := s.Store.Docs()
	whole := strings.ToLower(strings.TrimSpace(query))
	exact := func(d store.Doc) bool { return strings.ToLower(html.UnescapeString(d.Title)) == whole }
	sort.Slice(docs, func(i, j int) bool {
		if a, b := exact(docs[i]), exact(docs[j]); a != b {
			return a
		}
		return docs[i].Mtime > docs[j].Mtime
	})
next:
	for _, d := range docs {
		if len(out) == 64 {
			break
		}
		if title := html.UnescapeString(d.Title); matches(title) {
			for _, id := range without {
				if strings.Contains(d.Path, id) {
					continue next
				}
			}
			out = append(out, obj{"title": title, "hPath": names[d.Box] + html.UnescapeString(s.Store.HPath(d.ID)), "path": d.Path, "notebook": d.Box, "icon": d.Icon})
		}
	}
	return out
}
