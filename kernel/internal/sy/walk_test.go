package sy

import (
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"
)

func blockIDs(t *parse.Tree) map[string]bool {
	m := map[string]bool{}
	ast.Walk(t.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.IsBlock() && n.ID != "" {
			m[n.ID] = true
		}
		return ast.WalkContinue
	})
	return m
}

func want2type(t *parse.Tree, id string) (typ string) {
	ast.Walk(t.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.ID == id {
			typ = n.Type.String()
			return ast.WalkStop
		}
		return ast.WalkContinue
	})
	return
}
