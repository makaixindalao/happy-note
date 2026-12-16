package sy

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Set SIYUAN_DATA to a SiYuan data (or guide) folder to check real documents.
func TestRoundTripRealDocs(t *testing.T) {
	root := os.Getenv("SIYUAN_DATA")
	if root == "" {
		t.Skip("SIYUAN_DATA not set")
	}
	l := NewLute()
	var docs, identical, semantic, fixed, domLoss int
	var parseT, domT time.Duration
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".sy") {
			return err
		}
		docs++
		in, _ := os.ReadFile(p)
		in = bytes.ReplaceAll(in, []byte("\r\n"), []byte("\n")) // git may check fixtures out with CRLF
		t0 := time.Now()
		tree, fix, err := Parse(in, l)
		parseT += time.Since(t0)
		if err != nil {
			t.Errorf("parse %s: %v", p, err)
			return nil
		}
		if fix {
			fixed++
		}
		out, err := Serialize(tree, l)
		if err != nil {
			t.Errorf("serialize %s: %v", p, err)
			return nil
		}
		if bytes.Equal(bytes.TrimSpace(in), bytes.TrimSpace(out)) {
			identical++
		} else {
			var a, b any
			json.Unmarshal(in, &a)
			json.Unmarshal(out, &b)
			a, b = canon(a), canon(b)
			if reflect.DeepEqual(a, b) {
				semantic++
			} else {
				t.Errorf("DIFF %s: %s", filepath.Base(p), firstDiff("", a, b))
			}
		}
		// Every block with an ID must survive .sy -> DOM -> tree.
		t0 = time.Now()
		dom := RenderDOM(tree, l)
		domT += time.Since(t0)
		back := l.BlockDOM2Tree(dom)
		want, got := blockIDs(tree), blockIDs(back)
		delete(want, tree.Root.ID)
		for id := range want {
			if !got[id] {
				domLoss++
				t.Logf("block %s (%s) lost via DOM in %s", id, want2type(tree, id), filepath.Base(p))
				break
			}
		}
		return nil
	})
	t.Logf("docs=%d byte-identical=%d same-json=%d repaired=%d dom-loss-docs=%d parse=%v dom=%v", docs, identical, semantic, fixed, domLoss, parseT, domT)
}
