package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Shortcuts reads the shortcuts that were changed in SiYuan, the only part of
// its settings this app takes over. The source is a workspace or the data
// folder in one; exports have no settings.
func Shortcuts(source string) (changed any, count int) {
	places := []string{filepath.Join(source, "conf", "conf.json")}
	if filepath.Base(source) == "data" {
		places = append(places, filepath.Join(filepath.Dir(source), "conf", "conf.json"))
	}
	for _, p := range places {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var conf struct {
			Keymap map[string]any `json:"keymap"`
		}
		if json.Unmarshal(raw, &conf) != nil {
			continue
		}
		delete(conf.Keymap, "plugin")
		return changedKeys(conf.Keymap)
	}
	return nil, 0
}

// changedKeys keeps the entries whose keys differ from the default ones.
func changedKeys(m map[string]any) (any, int) {
	if custom, ok := m["custom"].(string); ok {
		keys := []any{custom}
		if b, ok := m["bindings"].(map[string]any); ok {
			keys, _ = b["keys"].([]any)
		}
		if len(keys) == 1 && keys[0] == m["default"] {
			return nil, 0
		}
		return m, 1
	}
	out, count := map[string]any{}, 0
	for name, v := range m {
		if child, ok := v.(map[string]any); ok {
			if kept, n := changedKeys(child); n > 0 {
				out[name] = kept
				count += n
			}
		}
	}
	return out, count
}
