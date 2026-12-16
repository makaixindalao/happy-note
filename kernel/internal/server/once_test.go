package server

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOnce(t *testing.T) {
	var runs atomic.Int32
	var o once
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := runs.Add(1)
		body, _ := io.ReadAll(r.Body)
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("X-Run", string('0'+rune(n)))
		w.Write(append([]byte("done "), body...))
	})
	call := func(id string, body io.Reader) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/transactions", body)
		if id != "" {
			r.Header.Set("X-Save", id)
		}
		w := httptest.NewRecorder()
		o.serve(w, r, next)
		return w
	}

	var wg sync.WaitGroup
	for range 5 { // the same save, again and again, also while the first runs
		wg.Go(func() {
			if w := call("a", strings.NewReader("x")); w.Code != 200 || w.Body.String() != "done x" || w.Header().Get("X-Run") != "1" {
				t.Errorf("answer: %d %q", w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	if runs.Load() != 1 {
		t.Fatalf("a repeated save ran %d times", runs.Load())
	}

	// A request that broke off does not count.
	if w := call("b", io.MultiReader(strings.NewReader("ha"), broken{})); w.Code != 400 || runs.Load() != 1 {
		t.Fatalf("broken request: %d, %d runs", w.Code, runs.Load())
	}
	if w := call("b", strings.NewReader("half")); w.Body.String() != "done half" || runs.Load() != 2 {
		t.Fatalf("after a broken request: %q, %d runs", w.Body, runs.Load())
	}

	call("", strings.NewReader("y"))
	call("", strings.NewReader("y"))
	if runs.Load() != 4 {
		t.Fatalf("requests without a number ran %d times, want 2", runs.Load()-2)
	}
	if len(o.saves) != 2 || len(o.order) != 2 {
		t.Fatalf("kept %d answers", len(o.saves))
	}
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, errors.New("cut off") }
