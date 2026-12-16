// Package sy reads and writes SiYuan .sy documents using SiYuan's own Lute engine.
package sy

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/fnv"
	"strconv"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"
	"github.com/88250/lute/render"
	"github.com/siyuan-note/dataparser"
)

// NewLute returns an engine configured the same way SiYuan configures its editor engine.
func NewLute() *lute.Lute {
	l := lute.New()
	l.ParseOptions.KeepEscaped = true
	l.SetTextMark(true)
	l.SetProtyleWYSIWYG(true)
	l.SetBlockRef(true)
	l.SetFileAnnotationRef(true)
	l.SetKramdownIAL(true)
	l.SetTag(true)
	l.SetSuperBlock(true)
	l.SetCustomBlock(true)
	l.SetImgPathAllowSpace(true)
	l.SetGitConflict(true)
	l.SetInlineAsterisk(true)
	l.SetInlineUnderscore(true)
	l.SetSup(true)
	l.SetSub(true)
	l.SetInlineMath(true)
	l.SetGFMStrikethrough(true)
	l.SetFullWidthStrikethrough(true)
	l.SetMark(true)
	l.SetInlineMathAllowDigitAfterOpenMarker(true)
	l.SetGFMStrikethrough1(false)
	l.SetFootnotes(false)
	l.SetToC(false)
	l.SetIndentCodeBlock(false)
	l.SetParagraphBeginningSpace(true)
	l.SetAutoSpace(false)
	l.SetHeadingID(false)
	l.SetSetext(false)
	l.SetYamlFrontMatter(false)
	l.SetLinkRef(false)
	l.SetCodeSyntaxHighlight(false)
	l.SetSanitize(true)
	l.SetUnorderedListMarker("-")
	l.SetCallout(true)
	l.SetTabs(true)
	l.SetDataTask(true)
	l.SetArbitraryTaskListItemMarker(true)
	l.SetExportNormalizeTaskListMarker(false)
	l.SetEnsureListItemParagraph(true)
	return l
}

// Parse decodes a .sy document. needFix reports that Lute repaired the tree while
// reading; callers decide whether to persist that.
func Parse(data []byte, l *lute.Lute) (tree *parse.Tree, needFix bool, err error) {
	tree, needFix, err = dataparser.ParseJSON(data, l.ParseOptions)
	if err == nil && (tree == nil || tree.Root == nil) {
		err = errors.New("empty document tree")
	}
	if err == nil {
		err = restoreRootFields(data, tree)
		stableParagraph(data, tree)
	}
	return
}

// stableParagraph fixes the ID of the paragraph Lute adds to an empty document.
// Lute picks a new one on every load, so an edit would not find its block.
func stableParagraph(data []byte, tree *parse.Tree) {
	p := tree.Root.FirstChild
	if p == nil || p.Type != ast.NodeParagraph || p.FirstChild != nil || len(tree.Root.ID) != 22 || bytes.Contains(data, []byte(p.ID)) {
		return
	}
	h := fnv.New64a()
	h.Write([]byte(tree.Root.ID))
	s := strconv.FormatUint(h.Sum64(), 36)
	p.ID = tree.Root.ID[:15] + (s + "0000000")[:7]
	p.SetIALAttr("id", p.ID)
	p.SetIALAttr("updated", p.ID[:14])
}

// dataparserRaw parses without Lute repairing legacy content.
func dataparserRaw(data []byte, l *lute.Lute) (*parse.Tree, error) {
	tree, err := dataparser.ParseJSONWithoutFix(data, l.ParseOptions)
	if err == nil && (tree == nil || tree.Root == nil) {
		err = errors.New("empty document tree")
	}
	if err == nil {
		err = restoreRootFields(data, tree)
	}
	return tree, err
}

// Serialize encodes a tree the way SiYuan stores it: tab-indented JSON.
func Serialize(tree *parse.Tree, l *lute.Lute) ([]byte, error) {
	raw := render.NewJSONRenderer(tree, l.RenderOptions, l.ParseOptions).Render()
	var buf bytes.Buffer
	buf.Grow(len(raw) * 2)
	if err := json.Indent(&buf, raw, "", "\t"); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderDOM renders a tree to the block DOM the protyle editor consumes.
func RenderDOM(tree *parse.Tree, l *lute.Lute) string {
	return string(render.NewProtyleRenderer(tree, l.RenderOptions, l.ParseOptions).Render())
}
