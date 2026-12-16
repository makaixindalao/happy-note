package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestShortcuts(t *testing.T) {
	ws := t.TempDir()
	os.MkdirAll(filepath.Join(ws, "conf"), 0o755)
	os.MkdirAll(filepath.Join(ws, "data"), 0o755)
	conf := `{"accessAuthCode":"secret","keymap":{"general":{"globalSearch":{"default":"⌘P","custom":"⌘P"},"newFile":{"default":"⌘N","custom":"⌥N"}},
		"editor":{"insert":{"bold":{"default":"⌘B","custom":""},"tag":{"default":"⌘T","custom":"⌘T","bindings":{"version":1,"keys":["⌘T","⌥T"]}},"link":{"default":"⌘K","custom":"⌘K","bindings":{"version":1,"keys":["⌘K"]}}}},
		"plugin":{"x":{"y":{"default":"","custom":"⌘9"}}}}}`
	if err := os.WriteFile(filepath.Join(ws, "conf", "conf.json"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	want := `{"editor":{"insert":{"bold":{"custom":"","default":"⌘B"},"tag":{"bindings":{"keys":["⌘T","⌥T"],"version":1},"custom":"⌘T","default":"⌘T"}}},"general":{"newFile":{"custom":"⌥N","default":"⌘N"}}}`
	for _, source := range []string{ws, filepath.Join(ws, "data")} {
		got, n := Shortcuts(source)
		raw, _ := json.Marshal(got)
		if n != 3 || string(raw) != want {
			t.Errorf("%s: %d changed: %s", source, n, raw)
		}
	}
	if _, n := Shortcuts(t.TempDir()); n != 0 {
		t.Errorf("a folder without settings gave %d shortcuts", n)
	}
}
