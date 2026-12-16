package server

import (
	"errors"
	"fmt"
	"html"
	"strings"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/editor"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/treenode"
	"happynote/kernel/internal/tx"
)

type blockQuery struct {
	ID string `json:"id"`
}

type blocksQuery struct {
	IDs []string `json:"ids"`
}

// onBlock registers an endpoint that looks at one block.
func onBlock(s *Server, path string, f func(t *parse.Tree, n *ast.Node, l *lute.Lute) any) {
	api(s, path, func(q blockQuery) (out any, err error) {
		err = s.read(q.ID, func(t *parse.Tree, n *ast.Node, l *lute.Lute) error {
			out = f(t, n, l)
			return nil
		})
		return
	})
}

func (s *Server) read(id string, f func(*parse.Tree, *ast.Node, *lute.Lute) error) error {
	return s.Engine.Read(id, func(t *parse.Tree, l *lute.Lute) error {
		n := treenode.Find(t, id)
		if n == nil {
			return fmt.Errorf("%w: %s", tx.ErrBlockNotFound, id)
		}
		return f(t, n, l)
	})
}

type obj = map[string]any

func (s *Server) blockRoutes() {
	api(s, "transactions", s.transactions)
	api(s, "transactions/undo", func(q stepQuery) (any, error) { return s.step(q, false) })
	api(s, "transactions/redo", func(q stepQuery) (any, error) { return s.step(q, true) })
	api(s, "transactions/undoState", func(q stepQuery) (any, error) {
		u, r := s.Engine.UndoState(q.RootID)
		return obj{"canUndo": u, "canRedo": r, "peekMutatedRootIDs": []string{q.RootID}}, nil
	})

	api(s, "filetree/getDoc", func(q tx.PageRequest) (any, error) {
		p, err := s.Engine.Page(q)
		if errors.Is(err, tx.ErrBlockNotFound) {
			return nil, failure{3, "找不到这个内容块，它可能已被删除"}
		}
		return p, err
	})
	api(s, "block/getDocInfo", func(q blockQuery) (any, error) { return s.Engine.DocInfo(q.ID) })
	api(s, "block/checkBlockExist", func(q blockQuery) (any, error) { return s.Engine.Root(q.ID) != "", nil })
	api(s, "block/checkBlocksExist", func(q blocksQuery) (any, error) {
		m := map[string]bool{}
		for _, id := range q.IDs {
			m[id] = s.Engine.Root(id) != ""
		}
		return m, nil
	})
	api(s, "block/getBlockInfo", func(q blockQuery) (out any, err error) {
		err = s.read(q.ID, func(t *parse.Tree, n *ast.Node, _ *lute.Lute) error {
			top := n
			for top.Parent != nil && top.Parent.Type != ast.NodeDocument {
				top = top.Parent
			}
			out = obj{"box": t.Box, "path": t.Path, "rootID": t.Root.ID, "rootTitle": html.UnescapeString(t.Root.IALAttr("title")),
				"rootTitleEmpty": false, "rootIcon": t.Root.IALAttr("icon"), "rootChildID": top.ID}
			return nil
		})
		if errors.Is(err, tx.ErrBlockNotFound) {
			err = failure{3, "找不到这个内容块，它可能已被删除"}
		}
		return
	})

	onBlock(s, "block/getBlockDOM", func(t *parse.Tree, n *ast.Node, l *lute.Lute) any {
		return obj{"id": n.ID, "dom": s.Engine.DOM(t, []*ast.Node{n}, l)}
	})
	onBlock(s, "block/getRefText", func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		return html.EscapeString(tx.RefText(plain(n)))
	})
	onBlock(s, "block/getDocTitle", func(t *parse.Tree, _ *ast.Node, _ *lute.Lute) any {
		title := html.UnescapeString(t.Root.IALAttr("title"))
		return obj{"id": t.Root.ID, "notebook": t.Box, "format": "plain", "text": title, "empty": false, "blockDOM": "", "source": title, "revision": ""}
	})
	onBlock(s, "asset/getDocPreviewImages", func(t *parse.Tree, _ *ast.Node, _ *lute.Lute) any {
		list := []obj{}
		ast.Walk(t.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
			if entering && n.Type == ast.NodeImage {
				if d := n.ChildByType(ast.NodeLinkDest); d != nil {
					list = append(list, obj{"notebook": t.Box, "src": d.TokensStr()})
				}
			}
			return ast.WalkContinue
		})
		return list
	})
	onBlock(s, "block/getBlockIndex", func(t *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		for n.Parent != nil && n.Parent.Type != ast.NodeDocument {
			n = n.Parent
		}
		i := 0
		for c := t.Root.FirstChild; c != nil; c = c.Next {
			if isBlock(c) {
				i++
			}
			if c == n {
				break
			}
		}
		return i
	})
	onBlock(s, "block/getTreeStat", func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		blocks := treenode.CountBlocks(n)
		runes, words, links, images, refs := n.Stat()
		return obj{"reqId": nil, "stat": obj{"runeCount": runes, "wordCount": words, "linkCount": links, "imageCount": images, "refCount": refs, "blockCount": blocks}}
	})
	onBlock(s, "block/getBlockRelevantIDs", func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		return obj{"parentID": id(n.Parent), "previousID": id(before(n)), "nextID": id(after(n))}
	})
	onBlock(s, "block/getBlockSiblingID", func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		// Moving between siblings of a list item, or of the block around this one.
		at := n
		for p := n; p != nil; p = p.Parent {
			if p.Type == ast.NodeListItem && p != n {
				at = p
				break
			}
		}
		if at == n && n.Type != ast.NodeListItem && n.Parent != nil && n.Parent.Type != ast.NodeDocument {
			at = n.Parent
		}
		parent := n.Parent
		if parent != nil && parent.Type == ast.NodeList {
			parent = parent.Parent
		}
		return obj{"parent": id(parent), "previous": id(before(at)), "next": id(after(at))}
	})
	onBlock(s, "block/getUnfoldedParentID", func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		out := n.ID
		for p := treenode.HeadingParent(n); p != nil && p.Type != ast.NodeDocument; p = treenode.HeadingParent(p) {
			if treenode.IsSelfFolded(p) {
				out = p.ID
			}
		}
		return obj{"parentID": out}
	})
	onBlock(s, "block/checkBlockFold", func(t *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		hidden := treenode.IsInFoldedHeading(n, nil)
		for p := n.Parent; p != nil && p.Type != ast.NodeDocument; p = p.Parent {
			hidden = hidden || treenode.IsSelfFolded(p) || treenode.IsInFoldedHeading(p, nil)
		}
		return obj{"isFolded": hidden || treenode.IsSelfFolded(n), "isRoot": n == t.Root, "isHidden": hidden}
	})
	onBlock(s, "block/getBlockBreadcrumb", s.breadcrumb)
	onBlock(s, "block/getOrderedListContinueStart", func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		none := obj{"start": 0, "found": false}
		if n.Type != ast.NodeList || n.ListData == nil || n.ListData.Typ != 1 {
			return none
		}
		for p := n.Previous; p != nil; p = p.Previous {
			if p.Type != ast.NodeList || p.ListData == nil || p.ListData.Typ != 1 {
				continue
			}
			for i := p.LastChild; i != nil; i = i.Previous {
				if i.Type == ast.NodeListItem && i.ListData != nil {
					return obj{"start": i.ListData.Num + 1, "found": true}
				}
			}
			break
		}
		return none
	})
	api(s, "block/getTailChildBlocks", func(q struct {
		ID string `json:"id"`
		N  int    `json:"n"`
	}) (any, error) {
		out := []obj{}
		err := s.read(q.ID, func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) error {
			for c := n.LastChild; c != nil && len(out) < max(1, q.N); c = c.Previous {
				if isBlock(c) {
					out = append(out, obj{"id": c.ID, "type": abbr(c), "subType": subType(c)})
				}
			}
			return nil
		})
		return out, err
	})
	api(s, "block/getBlockTreeInfos", func(q blocksQuery) (any, error) {
		out := map[string]any{}
		byRoot := map[string][]string{}
		for _, b := range q.IDs {
			if root := s.Engine.Root(b); root != "" {
				byRoot[root] = append(byRoot[root], b)
			}
		}
		for root, ids := range byRoot {
			err := s.Engine.Read(root, func(t *parse.Tree, _ *lute.Lute) error {
				for _, b := range ids {
					if n := treenode.Find(t, b); n != nil {
						out[b] = treeInfo(n)
					}
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	})
	api(s, "block/getDOMText", func(q struct {
		DOM string `json:"dom"`
	}) (out any, err error) {
		s.Store.WithLute(func(l *lute.Lute) { out = l.BlockDOM2Content(q.DOM) })
		return
	})
	// Deleting referenced content is allowed without a warning.
	api(s, "block/checkBlockRef", func(struct{}) (any, error) { return obj{"blocks": []any{}, "count": 0}, nil })

	api(s, "attr/getBlockAttrs", func(q blockQuery) (out any, err error) {
		err = s.read(q.ID, func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) error {
			out = attrs(n)
			return nil
		})
		return
	})
	api(s, "attr/setBlockAttrs", func(q struct {
		ID    string             `json:"id"`
		Attrs map[string]*string `json:"attrs"`
	}) (any, error) {
		set := map[string]string{}
		for k, v := range q.Attrs {
			if set[k] = ""; v != nil {
				set[k] = *v
			}
		}
		var old, now map[string]string
		root, err := s.Engine.Change(q.ID, func(t *parse.Tree, n *ast.Node, _ *lute.Lute) error {
			old = attrs(n)
			if err := tx.SetAttrs(n, set); err != nil {
				return err
			}
			treenode.Touch(n)
			now = attrs(n)
			return nil
		})
		if err != nil {
			return nil, err
		}
		op := &tx.Op{Action: "updateAttrs", ID: q.ID, Data: obj{"old": old, "new": now}}
		s.pushOps([]*tx.Transaction{{Do: []*tx.Op{op}}}, []string{root}, "", false)
		if q.ID == root {
			s.pushTree()
		}
		return nil, nil
	})

	s.headingRoutes()
}

func isBlock(n *ast.Node) bool {
	return n.IsBlock() && n.ID != "" && n.Type != ast.NodeKramdownBlockIAL
}

func id(n *ast.Node) string {
	if n == nil {
		return ""
	}
	return n.ID
}

func before(n *ast.Node) *ast.Node {
	for n = n.Previous; n != nil && !isBlock(n); n = n.Previous {
	}
	return n
}

func after(n *ast.Node) *ast.Node {
	for n = n.Next; n != nil && !isBlock(n); n = n.Next {
	}
	return n
}

func attrs(n *ast.Node) map[string]string {
	m := parse.IAL2Map(n.KramdownIAL)
	for k, v := range m {
		m[k] = html.UnescapeString(strings.ReplaceAll(v, editor.IALValEscNewLine, "\n"))
	}
	return m
}

// plain is the text that stands for a block: its name, title or first line.
func plain(n *ast.Node) string {
	if name := n.IALAttr("name"); name != "" {
		return html.UnescapeString(name)
	}
	if n.Type == ast.NodeDocument {
		return html.UnescapeString(n.IALAttr("title"))
	}
	for n.IsContainerBlock() {
		c := n.FirstChild
		for c != nil && !isBlock(c) {
			c = c.Next
		}
		if c == nil {
			break
		}
		n = c
	}
	return strings.TrimSpace(html.UnescapeString(n.Content()))
}

func subType(n *ast.Node) string {
	switch n.Type {
	case ast.NodeHeading:
		return fmt.Sprintf("h%d", n.HeadingLevel)
	case ast.NodeList, ast.NodeListItem:
		if n.ListData != nil {
			return map[int]string{0: "u", 1: "o", 3: "t"}[n.ListData.Typ]
		}
	}
	return ""
}

// abbr is SiYuan's one-letter block type.
func abbr(n *ast.Node) string { return typeAbbr[n.Type.String()] }

func treeInfo(n *ast.Node) obj {
	typ := func(n *ast.Node) string {
		if n == nil {
			return ""
		}
		return n.Type.String()
	}
	out := obj{"id": n.ID, "type": typ(n), "parentID": id(n.Parent), "parentType": typ(n.Parent),
		"previousID": id(before(n)), "previousType": typ(before(n)), "nextID": id(after(n)), "nextType": typ(after(n))}
	if n.Type == ast.NodeHeading {
		out["headingChildren"] = len(treenode.HeadingChildren(n)) > 0
	}
	return out
}

func (s *Server) breadcrumb(t *parse.Tree, n *ast.Node, _ *lute.Lute) any {
	out := []obj{}
	add := func(x *ast.Node, name string) {
		if r := []rune(name); len(r) > 128 {
			name = string(r[:128])
		}
		out = append([]obj{{"id": x.ID, "name": html.EscapeString(name), "type": x.Type.String(), "subType": subType(x), "children": nil}}, out...)
	}
	level := 16
	for x := n; x != nil; x = x.Parent {
		if x.ID == "" {
			continue
		}
		if x.Type == ast.NodeDocument {
			name := s.Store.HPath(x.ID)
			for _, b := range s.Store.Boxes() {
				if b.ID == t.Box {
					name = b.Name + name
				}
			}
			add(x, name)
			break
		}
		if x == n || x.Type != ast.NodeList && x.Type != ast.NodeSuperBlock && x.Type != ast.NodeBlockquote && x.Type != ast.NodeCallout {
			name := ""
			if x != n { // the last entry shows only its icon
				name = plain(x)
			}
			add(x, name)
		}
		if x.Type == ast.NodeHeading {
			level = min(level, x.HeadingLevel)
		}
		for b := x.Previous; b != nil; b = b.Previous { // headings above it
			if b.Type == ast.NodeHeading && b.HeadingLevel < level {
				add(b, plain(b))
				level = b.HeadingLevel
			}
		}
	}
	return out
}

func (s *Server) headingRoutes() {
	section := func(n *ast.Node) []*ast.Node { return append([]*ast.Node{n}, treenode.HeadingChildren(n)...) }
	onBlock(s, "block/getHeadingChildrenIDs", func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) any {
		ids := []string{}
		if n.Type == ast.NodeHeading {
			for _, c := range treenode.HeadingChildren(n) {
				ids = append(ids, c.ID)
			}
		}
		return ids
	})
	api(s, "block/getHeadingChildrenDOM", func(q struct {
		ID     string `json:"id"`
		Unfold bool   `json:"removeFoldAttr"`
	}) (any, error) {
		b := &strings.Builder{}
		err := s.read(q.ID, func(_ *parse.Tree, n *ast.Node, l *lute.Lute) error {
			if n.Type == ast.NodeHeading {
				for _, c := range section(n) {
					if q.Unfold && c.Type == ast.NodeHeading {
						treenode.SetSelfFolded(c, false)
					}
					b.WriteString(l.RenderNodeBlockDOM(c))
				}
			}
			return nil
		})
		return b.String(), err
	})
	onBlock(s, "block/getHeadingDeleteTransaction", func(_ *parse.Tree, n *ast.Node, l *lute.Lute) any {
		if n.Type != ast.NodeHeading {
			return nil
		}
		hidden := map[string]bool{}
		for _, h := range treenode.CollectFoldHiddenNodes(n.Parent) {
			hidden[h.ID] = true
		}
		out := &tx.Transaction{}
		for _, c := range section(n) {
			out.Do = append(out.Do, &tx.Op{Action: "delete", ID: c.ID})
			op := &tx.Op{Action: "insert", ID: c.ID, ParentID: id(c.Parent), PreviousID: id(before(c)), Data: l.RenderNodeBlockDOM(c)}
			if hidden[c.ID] {
				op.Context = obj{"ignoreProcess": "true"}
			}
			out.Undo = append(out.Undo, op)
		}
		return out
	})
	onBlock(s, "block/getHeadingInsertTransaction", func(_ *parse.Tree, n *ast.Node, l *lute.Lute) any {
		if n.Type != ast.NodeHeading {
			return nil
		}
		out := &tx.Transaction{}
		for _, c := range section(n) {
			c.ID = ast.NewNodeID()
			c.SetIALAttr("id", c.ID)
			out.Do = append(out.Do, &tx.Op{Action: "insert", ID: c.ID, Data: l.RenderNodeBlockDOM(c), Context: obj{"ignoreProcess": "true"}})
			out.Undo = append(out.Undo, &tx.Op{Action: "delete", ID: c.ID})
		}
		return out
	})
	api(s, "block/getHeadingFoldTransaction", func(q struct {
		ID    string `json:"id"`
		Scope string `json:"scope"`
	}) (any, error) {
		out := &tx.Transaction{}
		err := s.read(q.ID, func(_ *parse.Tree, n *ast.Node, _ *lute.Lute) error {
			if n.Type != ast.NodeHeading {
				return nil
			}
			list := treenode.HeadingSiblings(n)
			if q.Scope == "children" {
				if list = treenode.HeadingDirectChildren(n); treenode.IsSelfFolded(n) {
					list = []*ast.Node{n}
				}
			}
			fold := false
			for _, h := range list {
				fold = fold || !treenode.IsSelfFolded(h)
			}
			do, undo := "unfoldHeading", "foldHeading"
			if fold {
				do, undo = undo, do
			}
			for i := len(list) - 1; i >= 0; i-- {
				if treenode.IsSelfFolded(list[i]) != fold {
					out.Do = append(out.Do, &tx.Op{Action: do, ID: list[i].ID})
					out.Undo = append(out.Undo, &tx.Op{Action: undo, ID: list[i].ID})
				}
			}
			return nil
		})
		return out, err
	})
	api(s, "block/getHeadingLevelTransaction", func(q struct {
		ID    string   `json:"id"`
		IDs   []string `json:"ids"`
		Level int      `json:"level"`
	}) (any, error) {
		if len(q.IDs) == 0 {
			q.IDs = []string{q.ID}
		}
		out := &tx.Transaction{}
		if q.Level < 1 || q.Level > 6 {
			return out, nil
		}
		err := s.read(q.IDs[0], func(t *parse.Tree, first *ast.Node, l *lute.Lute) error {
			diff := q.Level - first.HeadingLevel
			if first.Type != ast.NodeHeading || diff == 0 {
				return nil
			}
			seen := map[*ast.Node]bool{}
			var list []*ast.Node
			for _, b := range q.IDs {
				h := treenode.Find(t, b)
				if h == nil || h.Type != ast.NodeHeading || h.HeadingLevel != first.HeadingLevel {
					return nil
				}
				if treenode.IsSelfFolded(h) {
					treenode.SetSelfFolded(h, false)
					out.Do = append(out.Do, &tx.Op{Action: "unfoldHeading", ID: h.ID})
				}
				for _, c := range section(h) {
					for _, sub := range append(c.ChildrenByType(ast.NodeHeading), c) {
						if sub.Type == ast.NodeHeading && !seen[sub] {
							seen[sub] = true
							list = append(list, sub)
						}
					}
				}
			}
			for _, h := range list {
				out.Undo = append(out.Undo, &tx.Op{Action: "update", ID: h.ID, Data: l.RenderNodeBlockDOM(h)})
				h.HeadingLevel = min(6, max(1, h.HeadingLevel+diff))
				out.Do = append(out.Do, &tx.Op{Action: "update", ID: h.ID, Data: l.RenderNodeBlockDOM(h)})
			}
			return nil
		})
		return out, err
	})
}

func (s *Server) transactions(q struct {
	Transactions []*tx.Transaction `json:"transactions"`
	Session      string            `json:"session"`
}) (any, error) {
	var roots []string
	var done []*tx.Transaction
	var failed error
	for _, t := range q.Transactions {
		changed, err := s.Engine.Perform(t)
		if err != nil {
			failed = err
			break
		}
		done, roots = append(done, t), append(roots, changed...)
	}
	if len(done) > 0 {
		s.pushOps(done, roots, q.Session, false)
	}
	if failed != nil {
		return nil, fmt.Errorf("没有保存这次修改：%w", failed)
	}
	return done, nil
}

// pushOps tells other windows which operations to apply.
func (s *Server) pushOps(list []*tx.Transaction, roots []string, except string, replay bool) {
	state := obj{}
	for _, r := range roots {
		u, d := s.Engine.UndoState(r)
		state[r] = obj{"canUndo": u, "canRedo": d}
	}
	s.hub.push(event{Cmd: "transactions", Data: list, Context: obj{"rootIDs": roots, "undoState": state, "isUndoReplay": replay}}, except)
}

type stepQuery struct {
	RootID  string `json:"rootID"`
	Session string `json:"session"`
}

func (s *Server) step(q stepQuery, redo bool) (any, error) {
	ops, roots, err := s.Engine.Step(q.RootID, redo)
	if err != nil {
		return obj{"failed": true, "msg": err.Error()}, nil
	}
	if len(roots) == 0 {
		return obj{"canUndo": false, "canRedo": false}, nil
	}
	// The editor applies these itself only when one document changed.
	except := q.Session
	if len(roots) > 1 {
		except = ""
	}
	s.pushOps([]*tx.Transaction{{Do: ops, Undo: ops}}, roots, except, true)
	u, r := s.Engine.UndoState(q.RootID)
	return obj{"doOperations": ops, "undoOperations": ops, "mutatedRootIDs": roots, "canUndo": u, "canRedo": r, "isUndo": !redo}, nil
}
