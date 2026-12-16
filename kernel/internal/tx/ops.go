package tx

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/88250/lute/ast"
	"github.com/88250/lute/editor"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/treenode"
)

// Op is one editor operation, in the format SiYuan's editor sends.
type Op struct {
	Action     string         `json:"action"`
	Data       any            `json:"data"`
	ID         string         `json:"id"`
	RootID     string         `json:"rootID"`
	ParentID   string         `json:"parentID"`
	PreviousID string         `json:"previousID"`
	NextID     string         `json:"nextID"`
	RetData    any            `json:"retData"`
	BlockIDs   []string       `json:"blockIDs,omitempty"`
	Context    map[string]any `json:"context,omitempty"`
}

var ErrBlockNotFound = errors.New("block not found")

// errSkip marks a move that would change nothing or make a loop.
var errSkip = errors.New("skip")

func (r *run) apply(op *Op) error {
	switch op.Action {
	case "insert":
		return r.insert(op)
	case "prependInsert":
		op.PreviousID, op.NextID = "", ""
		return r.insert(op)
	case "appendInsert":
		return r.appendInsert(op)
	case "update":
		return r.update(op)
	case "delete":
		return r.delete(op)
	case "move":
		return r.move(op)
	case "append":
		return r.append(op)
	case "foldHeading", "unfoldHeading":
		return r.fold(op)
	case "setAttrs":
		return r.setAttrs(op)
	case "doUpdateUpdated":
		return r.setUpdated(op)
	}
	return fmt.Errorf("unsupported operation %q", op.Action)
}

func (r *run) node(id string) (*parse.Tree, *ast.Node, error) {
	tree, err := r.tree(id)
	if err != nil {
		return nil, nil, err
	}
	n := treenode.Find(tree, id)
	if n == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrBlockNotFound, id)
	}
	return tree, n, nil
}

// blocks parses editor DOM into detached blocks.
func (r *run) blocks(op *Op) ([]*ast.Node, error) {
	dom, _ := op.Data.(string)
	dom = strings.ReplaceAll(dom, editor.FrontEndCaret, "")
	if strings.TrimSpace(dom) == "" {
		return nil, errors.New("operation has no content")
	}
	sub := r.lute.BlockDOM2Tree(dom)
	var empty []*ast.Node
	ast.Walk(sub.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.Type == ast.NodeTextMark && n.IsTextMarkType("inline-math") && strings.TrimSpace(n.TextMarkInlineMathContent) == "" {
			empty = append(empty, n)
		}
		return ast.WalkContinue
	})
	for _, n := range empty {
		n.Unlink()
	}
	var out []*ast.Node
	for n := sub.Root.FirstChild; n != nil; n = n.Next {
		if n.Type != ast.NodeKramdownBlockIAL {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("operation has no blocks")
	}
	for _, n := range out {
		n.Unlink()
		treenode.FillIDs(n)
	}
	return out, nil
}

func insertAfter(anchor *ast.Node, nodes []*ast.Node) {
	for _, n := range nodes {
		anchor.InsertAfter(n)
		anchor = n
	}
}

// prepend puts nodes first in a container, after the markers some containers need.
func prepend(parent *ast.Node, nodes []*ast.Node) {
	var anchor *ast.Node
	first := parent.FirstChild
	switch {
	case first == nil:
	case parent.Type == ast.NodeSuperBlock:
		anchor = first.Next // open marker, then layout marker
	case first.Type == ast.NodeTaskListItemMarker, first.Type == ast.NodeBlockquoteMarker:
		anchor = first
	}
	if anchor != nil {
		insertAfter(anchor, nodes)
		return
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		parent.PrependChild(nodes[i])
	}
}

// lastHidden skips past the content a folded heading hides.
func lastHidden(n *ast.Node) *ast.Node {
	if n.Type == ast.NodeHeading && treenode.IsSelfFolded(n) {
		if c := treenode.HeadingChildren(n); len(c) > 0 {
			return c[len(c)-1]
		}
	}
	return n
}

func (r *run) insert(op *Op) error {
	anchorID := op.NextID
	if anchorID == "" {
		anchorID = op.PreviousID
	}
	lookup := anchorID
	if lookup == "" {
		lookup = op.ParentID
	}
	tree, at, err := r.node(lookup)
	if err != nil {
		return err
	}
	if anchorID != "" && at.Parent == nil {
		return errors.New("a document cannot have sibling blocks")
	}
	nodes, err := r.blocks(op)
	if err != nil {
		return err
	}
	parent := at
	if anchorID != "" {
		parent = at.Parent
	}
	if parent.Type == ast.NodeList {
		if nodes = unwrapItems(nodes); len(nodes) == 0 {
			return errors.New("no list item to insert")
		}
	}
	if err := unique(tree, nodes, nil); err != nil {
		return err
	}
	switch {
	case op.NextID != "":
		for _, n := range nodes {
			at.InsertBefore(n)
		}
	case op.PreviousID != "":
		insertAfter(lastHidden(at), nodes)
	case at.Type == ast.NodeDocument || at.IsContainerBlock():
		prepend(at, nodes)
	default:
		insertAfter(at, nodes)
	}
	for _, n := range nodes {
		treenode.Touch(n)
	}
	op.ID, op.ParentID = nodes[0].ID, nodes[0].Parent.ID
	r.changed(tree)
	return nil
}

// unwrapItems takes list items out of the list the editor wraps them in.
func unwrapItems(nodes []*ast.Node) (items []*ast.Node) {
	for _, n := range nodes {
		if n.Type != ast.NodeList {
			items = append(items, n)
			continue
		}
		for c := n.FirstChild; c != nil; {
			next := c.Next
			if c.Type == ast.NodeListItem {
				c.Unlink()
				items = append(items, c)
			}
			c = next
		}
	}
	return
}

func (r *run) appendInsert(op *Op) error {
	_, parent, err := r.node(op.ParentID)
	if err != nil {
		return err
	}
	op.NextID = ""
	if last := lastBlock(parent); last != nil {
		op.PreviousID = last.ID
	}
	return r.insert(op)
}

func lastBlock(parent *ast.Node) *ast.Node {
	for n := parent.LastChild; n != nil; n = n.Previous {
		if n.IsBlock() && n.ID != "" {
			return n
		}
	}
	return nil
}

// unique rejects content whose block IDs already exist in the document, other
// than inside replaced. Two blocks with one ID would corrupt later edits.
func unique(tree *parse.Tree, nodes []*ast.Node, replaced *ast.Node) error {
	have := map[string]bool{}
	for _, id := range treenode.BlockIDs(tree.Root) {
		have[id] = true
	}
	if replaced != nil {
		for _, id := range treenode.BlockIDs(replaced) {
			delete(have, id)
		}
	}
	for _, n := range nodes {
		for _, id := range treenode.BlockIDs(n) {
			if have[id] {
				return fmt.Errorf("duplicate block ID %s", id)
			}
			have[id] = true
		}
	}
	return nil
}

func (r *run) update(op *Op) error {
	tree, old, err := r.node(op.ID)
	if err != nil {
		return err
	}
	if old.Type == ast.NodeDocument {
		return errors.New("a document cannot be replaced by a block update")
	}
	nodes, err := r.blocks(op)
	if err != nil {
		return err
	}
	fresh := nodes[0]
	if (old.Type == ast.NodeListItem && fresh.Type == ast.NodeList) || (old.Type == ast.NodeMindmapItem && fresh.Type == ast.NodeMindmap) {
		item := fresh.FirstChild
		for item != nil && item.Type != old.Type {
			item = item.Next
		}
		if item == nil {
			return errors.New("list block has no list item")
		}
		item.Unlink()
		fresh = item
	}
	if fresh.ID != old.ID {
		return fmt.Errorf("update for %s carries block %s", old.ID, fresh.ID)
	}
	// Check before MoveFoldHeading takes blocks out of the old tree.
	if err := unique(tree, []*ast.Node{fresh}, old); err != nil {
		return err
	}
	if old.IsContainerBlock() {
		// Content under folded headings is not in the editor; carry it over.
		treenode.MoveFoldHeading(fresh, old)
	}
	old.InsertAfter(fresh)
	old.Unlink()
	treenode.Touch(fresh)
	r.changed(tree)
	return nil
}

func (r *run) delete(op *Op) error {
	tree, n, err := r.node(op.ID)
	if errors.Is(err, ErrBlockNotFound) {
		return nil // already gone, e.g. moved earlier in the same transaction
	}
	if err != nil {
		return err
	}
	if n.Type == ast.NodeDocument {
		return errors.New("a document cannot be deleted by a block operation")
	}
	parent := n.Parent
	treenode.Touch(parent)
	n.Unlink()
	r.lost = append(r.lost, parent)
	r.changed(tree)
	return nil
}

// fixEmpty repairs containers that lost their last block. It runs after all
// operations, because an editor may delete first and insert afterwards.
func (r *run) fixEmpty() {
	for i := 0; i < len(r.lost); i++ {
		p := r.lost[i]
		if lastBlock(p) != nil {
			continue
		}
		switch p.Type {
		case ast.NodeListItem, ast.NodeDocument:
			p.AppendChild(treenode.NewParagraph())
		default:
			if up := p.Parent; up != nil {
				p.Unlink()
				r.lost = append(r.lost, up)
			}
		}
	}
}

// group is the moved block plus whatever it hides when it is a folded heading.
func group(n *ast.Node) []*ast.Node {
	nodes := []*ast.Node{n}
	if n.Type == ast.NodeHeading && treenode.IsSelfFolded(n) {
		nodes = append(nodes, treenode.HeadingChildren(n)...)
	}
	return nodes
}

func inside(at *ast.Node, nodes []*ast.Node) bool {
	for p := at; p != nil; p = p.Parent {
		for _, m := range nodes {
			if p == m {
				return true
			}
		}
	}
	return false
}

func (r *run) move(op *Op) error {
	src, n, err := r.node(op.ID)
	if err != nil {
		return err
	}
	if n.Type == ast.NodeDocument {
		return errors.New("a document cannot be moved by a block operation")
	}
	targetID := op.NextID
	if targetID == "" {
		targetID = op.PreviousID
	}
	sibling := targetID != ""
	if !sibling {
		targetID = op.ParentID
	}
	dst, at, err := r.node(targetID)
	if err != nil {
		return err
	}
	if sibling && at.Parent == nil {
		return errors.New("a document cannot have sibling blocks")
	}
	nodes := group(n)
	if sibling && op.NextID == "" {
		at = lastHidden(at)
	}
	if inside(at, nodes) {
		return errSkip
	}
	if op.Context["removeFold"] == "true" {
		treenode.SetSelfFolded(n, false)
	}
	from := n.Parent
	for _, m := range nodes {
		m.Unlink()
	}
	switch {
	case op.NextID != "":
		for _, m := range nodes {
			at.InsertBefore(m)
		}
	case sibling:
		insertAfter(at, nodes)
	default:
		prepend(at, nodes)
	}
	r.moved(src, dst, from, n)
	return nil
}

func (r *run) append(op *Op) error {
	src, n, err := r.node(op.ID)
	if err != nil {
		return err
	}
	if n.Type == ast.NodeDocument {
		return errors.New("a document cannot be moved by a block operation")
	}
	dst, at, err := r.node(op.ParentID)
	if err != nil {
		return err
	}
	nodes := group(n)
	if inside(at, nodes) {
		return errSkip
	}
	from := n.Parent
	for _, m := range nodes {
		m.Unlink()
	}
	if n.Type == ast.NodeListItem && at.Type != ast.NodeList {
		list := lastBlock(at)
		if list == nil || list.Type != ast.NodeList {
			list = &ast.Node{Type: ast.NodeList, ID: ast.NewNodeID(), ListData: &ast.ListData{Typ: n.ListData.Typ}}
			list.SetIALAttr("id", list.ID)
			at.AppendChild(list)
		}
		at = list
	}
	for _, m := range nodes {
		at.AppendChild(m)
	}
	r.moved(src, dst, from, n)
	return nil
}

func (r *run) moved(src, dst *parse.Tree, from, n *ast.Node) {
	treenode.Touch(from)
	treenode.Touch(n)
	r.lost = append(r.lost, from)
	r.changed(src)
	r.changed(dst)
}

func (r *run) fold(op *Op) error {
	tree, n, err := r.node(op.ID)
	if err != nil {
		return err
	}
	if n.Type != ast.NodeHeading {
		return errors.New("only headings can be folded this way")
	}
	children := treenode.HeadingChildren(n)
	if op.Action == "foldHeading" {
		ids := []string{}
		for _, c := range children {
			ids = append(ids, c.ID)
		}
		treenode.SetSelfFolded(n, true)
		op.RetData = ids
	} else {
		treenode.SetSelfFolded(n, false)
		op.RetData = RenderVisible(children, r.lute)
	}
	r.changed(tree)
	return nil
}

func (r *run) setAttrs(op *Op) error {
	tree, n, err := r.node(op.ID)
	if err != nil {
		return err
	}
	attrs := map[string]string{}
	switch d := op.Data.(type) {
	case string:
		if err := json.Unmarshal([]byte(d), &attrs); err != nil {
			return fmt.Errorf("attributes: %w", err)
		}
	case map[string]any:
		for k, v := range d {
			attrs[k] = fmt.Sprint(v)
		}
	}
	if err := SetAttrs(n, attrs); err != nil {
		return err
	}
	treenode.Touch(n)
	r.changed(tree)
	return nil
}

// SetAttrs changes block attributes; an empty value removes one.
func SetAttrs(n *ast.Node, attrs map[string]string) error {
	for k := range attrs {
		if k == "" || k == "id" || k == "type" || strings.ContainsAny(k, " \t\r\n\"'<>=/{}") {
			return fmt.Errorf("attribute name %q is not allowed", k)
		}
	}
	for k, v := range attrs {
		if v == "" {
			n.RemoveIALAttr(k)
		} else {
			n.SetIALAttr(k, strings.ReplaceAll(v, "\n", editor.IALValEscNewLine))
		}
	}
	return nil
}

func (r *run) setUpdated(op *Op) error {
	tree, n, err := r.node(op.ID)
	if errors.Is(err, ErrBlockNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if v, _ := op.Data.(string); len(v) == 14 {
		n.SetIALAttr("updated", v)
		r.changed(tree)
	}
	return nil
}
