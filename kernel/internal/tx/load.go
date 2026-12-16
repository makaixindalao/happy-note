package tx

import (
	"html"
	"strconv"
	"strings"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/treenode"
)

// Page is the part of a document an editor asked for, in SiYuan's getDoc format.
type Page struct {
	ID             string            `json:"id"`
	Mode           int               `json:"mode"`
	ParentID       string            `json:"parentID"`
	Parent2ID      string            `json:"parent2ID"`
	RootID         string            `json:"rootID"`
	Type           string            `json:"type"`
	Content        string            `json:"content"`
	BlockCount     int               `json:"blockCount"`
	EOF            bool              `json:"eof"`
	Scroll         bool              `json:"scroll"`
	Box            string            `json:"box"`
	Path           string            `json:"path"`
	IsSyncing      bool              `json:"isSyncing"`
	Keywords       []string          `json:"keywords"`
	HeadingNumbers map[string]string `json:"headingNumbers"`
	ReqID          any               `json:"reqId"`
	DocInfo        *DocInfo          `json:"docInfo,omitempty"`
}

type DocInfo struct {
	ID           string            `json:"id"`
	RootID       string            `json:"rootID"`
	Name         string            `json:"name"`
	RefCount     int               `json:"refCount"`
	SubFileCount int               `json:"subFileCount"`
	RefIDs       []string          `json:"refIDs"`
	IAL          map[string]string `json:"ial"`
	Icon         string            `json:"icon"`
	AttrViews    []any             `json:"attrViews"`
}

type PageRequest struct {
	ID             string `json:"id"`
	Mode           int    `json:"mode"` // 0 only this, 1 before, 2 after, 3 both, 4 end
	Size           int    `json:"size"`
	Index          int    `json:"index"`
	StartID        string `json:"startID"`
	EndID          string `json:"endID"`
	ReqID          any    `json:"reqId"`
	IncludeDocInfo bool   `json:"includeDocInfo"`
}

const defaultPage = 192

// Page loads part of a document. Long documents arrive in pieces as the reader
// scrolls, so opening one costs the same whatever its length.
func (e *Engine) Page(req PageRequest) (p *Page, err error) {
	if req.Size <= 0 {
		req.Size = defaultPage
	}
	err = e.Read(req.ID, func(t *parse.Tree, l *lute.Lute) error {
		p = e.page(t, l, req)
		if req.IncludeDocInfo {
			p.DocInfo = e.docInfo(t)
		}
		return nil
	})
	return
}

func (e *Engine) page(t *parse.Tree, l *lute.Lute, req PageRequest) *Page {
	p := &Page{ID: req.ID, Mode: req.Mode, RootID: t.Root.ID, Box: t.Box, Path: t.Path, ReqID: req.ReqID,
		Keywords: []string{}, HeadingNumbers: map[string]string{}, BlockCount: t.DocBlockCount()}
	node := treenode.Find(t, req.ID)
	if node == nil {
		node = t.Root
	}
	isDoc := node.Type == ast.NodeDocument
	p.Type = node.Type.String()
	index := req.Index
	order := blockOrder(t)
	if isDoc {
		if req.Mode == 4 {
			node, index = node.LastChild, len(order)
		} else {
			node = node.FirstChild
			if index > 1 && index <= len(order) {
				node = topLevel(order[index-1])
				if h := treenode.GetParentFoldedHeading(node); h != nil {
					node = h
				}
			}
		}
	} else if index == 0 && req.Mode != 0 {
		for i, n := range order {
			if n == node {
				index, node = i+1, topLevel(n)
				break
			}
		}
	}
	p.ParentID = node.Parent.ID
	p.Parent2ID = p.ParentID
	above := node
	if node.Type == ast.NodeListItem || node.Type == ast.NodeMindmapItem {
		above = node.Parent
	}
	if h := treenode.HeadingParent(above); h != nil {
		p.Parent2ID = h.ID
	}
	p.Scroll = treenode.CountBlocks(t.Root) > defaultPage

	var nodes []*ast.Node
	if req.StartID != "" && req.EndID != "" && p.Scroll {
		if nodes, p.EOF = between(t, req.StartID, req.EndID); len(nodes) > 0 {
			for i, n := range order {
				if n == nodes[0] {
					index = i + 1
					break
				}
			}
		}
	}
	if len(nodes) == 0 {
		nodes, p.EOF = around(node, req.Mode, req.Size, isDoc)
	}
	p.Content = e.dom(t, nodes, l, index)
	return p
}

// blockOrder lists every block below the document in reading order.
func blockOrder(t *parse.Tree) (out []*ast.Node) {
	ast.Walk(t.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n != t.Root && n.IsBlock() && n.ID != "" {
			out = append(out, n)
		}
		return ast.WalkContinue
	})
	return
}

func topLevel(n *ast.Node) *ast.Node {
	for n.Parent != nil && n.Parent.Type != ast.NodeDocument {
		n = n.Parent
	}
	return n
}

// visible lists the siblings of n that no folded heading hides.
func visible(n *ast.Node) (out []*ast.Node, at int) {
	var stack treenode.FoldHeadingStack
	at = -1
	for c := n.Parent.FirstChild; c != nil; c = c.Next {
		if c.Type == ast.NodeKramdownBlockIAL || !c.IsBlock() || c.ID == "" {
			continue
		}
		stack.Enter(c)
		if c == n {
			at = len(out)
		}
		if !stack.Hidden() || c == n {
			out = append(out, c)
		}
	}
	return
}

func between(t *parse.Tree, start, end string) ([]*ast.Node, bool) {
	a := treenode.Find(t, start)
	if a == nil || a.Parent == nil {
		return nil, false
	}
	all, i := visible(a)
	for j := i; j < len(all) && j-i < defaultPage; j++ {
		if all[j].ID == end {
			return all[i : j+1], j == len(all)-1
		}
	}
	return all[i:min(len(all), i+defaultPage)], i+defaultPage >= len(all)
}

// around picks the blocks for one request. The flag tells the editor that there
// was nothing left in the direction it asked for, or that mode 4 was served.
func around(node *ast.Node, mode, size int, isDoc bool) ([]*ast.Node, bool) {
	all, i := visible(node)
	back := func(from, budget int) int {
		for n := 0; from > 0 && n <= budget; {
			from--
			n += max(1, treenode.CountBlocks(all[from]))
		}
		return from
	}
	ahead := func(from, budget int) int { // returns the end, exclusive
		for n := 0; from < len(all) && n <= budget; from++ {
			n += max(1, treenode.CountBlocks(all[from]))
		}
		return from
	}
	switch mode {
	case 1:
		from := back(i, size)
		return all[from:i], from == i
	case 2:
		to := ahead(i+1, size)
		return all[i+1 : to], to == i+1
	case 3:
		from, to := back(i, size/2), ahead(i, size/2)
		return all[from:to], false
	case 4:
		return all[back(len(all), size):], true
	}
	if isDoc {
		to := ahead(i, size)
		return all[i:to], false
	}
	if node.Type == ast.NodeHeading && !treenode.IsSelfFolded(node) {
		to := i + 1
		for to < len(all) && to-i <= size && (all[to].Type != ast.NodeHeading || all[to].HeadingLevel > node.HeadingLevel) {
			to++
		}
		return all[i:to], false
	}
	if node.Type == ast.NodeTabItem {
		return []*ast.Node{node.Parent}, false
	}
	return []*ast.Node{node}, false
}

// dom renders blocks of a private tree for the editor. It changes the tree.
func (e *Engine) dom(t *parse.Tree, nodes []*ast.Node, l *lute.Lute, index int) string {
	e.fillRefs(nodes, t.Root.ID)
	sub := &parse.Tree{ID: t.Root.ID, Root: &ast.Node{Type: ast.NodeDocument}, Context: t.Context}
	for _, n := range nodes {
		for _, h := range treenode.CollectFoldHiddenNodes(n) {
			h.Unlink()
		}
		sub.Root.AppendChild(n)
	}
	l.RenderOptions.NodeIndexStart = index
	defer func() { l.RenderOptions.NodeIndexStart = 0 }()
	return l.Tree2BlockDOM(sub, l.RenderOptions, l.ParseOptions)
}

// DOM renders blocks for the editor. The nodes must belong to a private tree.
func (e *Engine) DOM(t *parse.Tree, nodes []*ast.Node, l *lute.Lute) string {
	return e.dom(t, nodes, l, 0)
}

// fillRefs adds reference counts and refreshes the text of dynamic references,
// so renamed targets show their current name without rewriting other documents.
func (e *Engine) fillRefs(nodes []*ast.Node, root string) {
	counts := e.Index.RefCounts(root)
	dynamic := map[string][]*ast.Node{}
	for _, top := range nodes {
		ast.Walk(top, func(n *ast.Node, entering bool) ast.WalkStatus {
			if !entering {
				return ast.WalkContinue
			}
			if n.IsBlock() && n.ID != "" {
				treenode.ClearLegacyHeadingFold(n)
				if c := counts[n.ID]; c > 0 {
					n.SetIALAttr("refcount", strconv.Itoa(c))
				}
			} else if n.Type == ast.NodeTextMark && n.TextMarkBlockRefSubtype == "d" && n.IsTextMarkType("block-ref") {
				dynamic[n.TextMarkBlockRefID] = append(dynamic[n.TextMarkBlockRefID], n)
			}
			return ast.WalkContinue
		})
	}
	ids := make([]string, 0, len(dynamic))
	for id := range dynamic {
		ids = append(ids, id)
	}
	for id, text := range e.Index.Texts(ids) {
		if text = RefText(text); text != "" {
			for _, n := range dynamic[id] {
				n.TextMarkTextContent = html.EscapeString(text)
			}
		}
	}
}

// RefText shortens block text for use as a link.
func RefText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 96 {
		return string(r[:96]) + "..."
	}
	return s
}

func (e *Engine) docInfo(t *parse.Tree) *DocInfo {
	ial := parse.IAL2Map(t.Root.KramdownIAL)
	ial["title"] = html.UnescapeString(ial["title"])
	return &DocInfo{ID: t.Root.ID, RootID: t.Root.ID, Name: ial["title"], Icon: ial["icon"], IAL: ial,
		RefCount: e.Index.RefCounts(t.Root.ID)[t.Root.ID], SubFileCount: len(e.Store.Children(t.Box, t.Root.ID)),
		RefIDs: []string{}, AttrViews: []any{}}
}

func (e *Engine) DocInfo(id string) (info *DocInfo, err error) {
	err = e.Read(id, func(t *parse.Tree, _ *lute.Lute) error {
		info = e.docInfo(t)
		return nil
	})
	return
}
