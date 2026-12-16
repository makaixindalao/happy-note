package sy

// canon drops fields that hold Go zero values, which Lute omits when writing.
// Anything else that differs after canon is a real content change.
func canon(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for k, e := range x {
			switch c := canon(e).(type) {
			case nil:
			case string:
				if c != "" {
					m[k] = c
				}
			case float64:
				if c != 0 {
					m[k] = c
				}
			case bool:
				if c {
					m[k] = c
				}
			case []any:
				if len(c) > 0 {
					m[k] = c
				}
			case map[string]any:
				if len(c) > 0 {
					m[k] = c
				}
			}
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = canon(e)
		}
		return out
	}
	return v
}
