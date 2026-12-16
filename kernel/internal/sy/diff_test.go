package sy

import (
	"fmt"
	"reflect"
)

// firstDiff describes the first difference between two decoded JSON values.
func firstDiff(path string, a, b any) string {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			break
		}
		typ, _ := x["Type"].(string)
		for k := range x {
			if _, ok := y[k]; !ok {
				return fmt.Sprintf("%s[%s]: key %q dropped (was %.80v)", path, typ, k, x[k])
			}
		}
		for k := range y {
			if _, ok := x[k]; !ok {
				return fmt.Sprintf("%s[%s]: key %q added (%.80v)", path, typ, k, y[k])
			}
		}
		for k := range x {
			if d := firstDiff(path+"."+k, x[k], y[k]); d != "" {
				return d
			}
		}
		return ""
	case []any:
		y, ok := b.([]any)
		if !ok {
			break
		}
		if len(x) != len(y) {
			return fmt.Sprintf("%s: %d children became %d", path, len(x), len(y))
		}
		for i := range x {
			if d := firstDiff(fmt.Sprintf("%s[%d]", path, i), x[i], y[i]); d != "" {
				return d
			}
		}
		return ""
	}
	if reflect.DeepEqual(a, b) {
		return ""
	}
	return fmt.Sprintf("%s: %.120q became %.120q", path, fmt.Sprint(a), fmt.Sprint(b))
}
