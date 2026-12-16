package sy

import (
	"encoding/json"
	"reflect"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"
)

// restoreRootFields puts back root fields the generic parser does not copy.
func restoreRootFields(data []byte, tree *parse.Tree) error {
	var root struct{ DocumentTitle json.RawMessage }
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	if len(root.DocumentTitle) == 0 {
		return nil
	}
	title, err := ast.ParseDocumentTitleJSON(root.DocumentTitle)
	if err != nil {
		return err
	}
	tree.Root.DocumentTitle = title
	return nil
}

// Lossless reports whether data survives being parsed and written back. Documents
// written by a newer SiYuan may hold fields this build does not know; those must
// never be saved, because saving would silently drop them.
func Lossless(data []byte, l *lute.Lute) bool {
	tree, err := dataparserRaw(data, l)
	if err != nil {
		return false
	}
	out, err := Serialize(tree, l)
	if err != nil {
		return false
	}
	var a, b any
	if json.Unmarshal(data, &a) != nil || json.Unmarshal(out, &b) != nil {
		return false
	}
	return reflect.DeepEqual(canon(a), canon(b))
}
