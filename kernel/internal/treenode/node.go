// Package treenode holds block tree helpers. heading.go comes unchanged from
// SiYuan (AGPL-3.0); this file follows the behaviour of its node.go.
package treenode

import (
	"time"

	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"
)

func Now() string { return time.Now().Format("20060102150405") }

func Find(tree *parse.Tree, id string) (ret *ast.Node) {
	if id == "" {
		return nil
	}
	if tree.Root.ID == id {
		return tree.Root
	}
	ast.Walk(tree.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.ID == id {
			ret = n
			return ast.WalkStop
		}
		return ast.WalkContinue
	})
	return
}

// BlockIDs lists the IDs of node and every block below it.
func BlockIDs(node *ast.Node) (ids []string) {
	ast.Walk(node, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.IsBlock() && n.ID != "" {
			ids = append(ids, n.ID)
		}
		return ast.WalkContinue
	})
	return
}

// CountBlocks counts the blocks that loading node costs; folded content is one.
func CountBlocks(node *ast.Node) (ret int) {
	ast.Walk(node, func(n *ast.Node, entering bool) ast.WalkStatus {
		if !entering || !n.IsBlock() {
			return ast.WalkContinue
		}
		switch n.Type {
		case ast.NodeList, ast.NodeMindmap, ast.NodeBlockquote, ast.NodeSuperBlock, ast.NodeCallout:
			return ast.WalkContinue
		}
		ret++
		if IsSelfFolded(n) {
			return ast.WalkSkipChildren
		}
		return ast.WalkContinue
	})
	return
}

// Touch marks node, its containers and the headings above it as updated now.
func Touch(node *ast.Node) {
	now := Now()
	set := func(n *ast.Node) {
		if n.ID != "" {
			n.SetIALAttr("updated", now)
		}
	}
	set(node)
	for n := node; n != nil && n.Parent != nil; n = n.Parent {
		level := 7
		if n.Type == ast.NodeHeading {
			level = n.HeadingLevel
		}
		for prev := n.Previous; prev != nil; prev = prev.Previous {
			if prev.Type == ast.NodeHeading && prev.HeadingLevel < level {
				level = prev.HeadingLevel
				set(prev)
			}
		}
		set(n.Parent)
	}
}

// FillIDs gives every block an ID and an updated time.
func FillIDs(node *ast.Node) {
	ast.Walk(node, func(n *ast.Node, entering bool) ast.WalkStatus {
		if !entering || !n.IsBlock() || n.Type == ast.NodeKramdownBlockIAL {
			return ast.WalkContinue
		}
		if !ast.IsNodeIDPattern(n.ID) {
			n.ID = ast.NewNodeID()
			n.SetIALAttr("id", n.ID)
		}
		if n.IALAttr("updated") == "" {
			n.SetIALAttr("updated", n.ID[:14])
		}
		return ast.WalkContinue
	})
}

func NewParagraph() *ast.Node {
	n := &ast.Node{Type: ast.NodeParagraph, ID: ast.NewNodeID()}
	n.SetIALAttr("id", n.ID)
	n.SetIALAttr("updated", n.ID[:14])
	return n
}
