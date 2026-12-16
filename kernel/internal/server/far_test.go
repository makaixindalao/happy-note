package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestZippedAnswers(t *testing.T) {
	long := strings.Repeat("笔记", 2000)
	s := &Server{mux: http.NewServeMux()}
	api(s, "echo", func(q struct{ N int }) (any, error) { return long[:q.N], nil })
	call := func(n, from, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/echo", strings.NewReader(`{"N":`+n+`}`))
		r.RemoteAddr = from + ":5000"
		r.Header.Set("Accept-Encoding", accept)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	for _, c := range []struct {
		n, from, accept string
		far, zipped     bool
	}{
		{"6000", "192.168.1.9", "gzip, br", false, true},
		{"6000", "192.168.1.9", "", false, false},
		{"30", "192.168.1.9", "gzip", false, false},
		{"6000", "127.0.0.1", "gzip", false, false},
		{"6000", "127.0.0.1", "gzip", true, true}, // through a tunnel
	} {
		s.Far = c.far
		w := call(c.n, c.from, c.accept)
		var body io.Reader = w.Body
		if got := w.Header().Get("Content-Encoding") == "gzip"; got != c.zipped {
			t.Errorf("%+v: zipped %v", c, got)
			continue
		}
		if c.zipped {
			z, err := gzip.NewReader(w.Body)
			if err != nil {
				t.Fatal(err)
			}
			body = z
		}
		raw, err := io.ReadAll(body)
		if err != nil || !strings.HasPrefix(string(raw), `{"code":0,"msg":"","data":"笔记`) || !strings.HasSuffix(string(raw), "\"}\n") {
			t.Errorf("%+v: %v, %d bytes", c, err, len(raw))
		}
	}
}
