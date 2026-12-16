package sy

import (
	"strings"
	"testing"
)

const doc = `{"ID":"20260101000000-aaaaaaa","Spec":"2","Type":"NodeDocument",%s"Properties":{"id":"20260101000000-aaaaaaa","title":"t","type":"doc","updated":"20260101000000"},"Children":[{"ID":"20260101000000-bbbbbbb","Type":"NodeParagraph",%s"Properties":{"id":"20260101000000-bbbbbbb","updated":"20260101000000"},"Children":[{"Type":"NodeText","Data":"a <b> & c"}]}]}`

func fill(root, child string) []byte {
	return []byte(strings.Replace(strings.Replace(doc, "%s", root, 1), "%s", child, 1))
}

func TestLossless(t *testing.T) {
	l := NewLute()
	if !Lossless(fill("", ""), l) {
		t.Error("plain document should be lossless")
	}
	if Lossless(fill(`"FutureField":"x",`, ""), l) {
		t.Error("unknown root field must be detected")
	}
	if Lossless(fill("", `"FutureField":7,`), l) {
		t.Error("unknown block field must be detected")
	}
}
