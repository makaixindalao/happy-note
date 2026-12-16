package server

import (
	"bytes"
	"io"
	"net/http"
	"sync"
)

// once carries out a numbered save a single time. A page that got no answer
// sends the save again, and then receives the answer to the first one.
type once struct {
	mu    sync.Mutex
	saves map[string]*answer
	order []string // oldest first
	size  int
}

type answer struct {
	ready  chan struct{}
	header http.Header
	status int
	body   bytes.Buffer
}

const (
	maxAnswers    = 500
	maxAnswerSize = 32 << 20 // of all together
	maxBody       = 256 << 20
)

func (a *answer) Header() http.Header         { return a.header }
func (a *answer) Write(b []byte) (int, error) { return a.body.Write(b) }
func (a *answer) WriteHeader(status int)      { a.status = status }

func (o *once) serve(w http.ResponseWriter, r *http.Request, next http.Handler) {
	id := r.Header.Get("X-Save")
	if id == "" || len(id) > 64 {
		next.ServeHTTP(w, r)
		return
	}
	// A request that was cut off halfway must not count as carried out.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	o.mu.Lock()
	a, again := o.saves[id]
	if !again {
		a = &answer{ready: make(chan struct{}), header: http.Header{}, status: http.StatusOK}
		if o.saves == nil {
			o.saves = map[string]*answer{}
		}
		o.saves[id] = a
	}
	o.mu.Unlock()
	if again {
		select {
		case <-a.ready:
		case <-r.Context().Done():
			return
		}
	} else {
		func() {
			defer o.keep(id, a)
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(a, r)
		}()
	}
	for name, values := range a.header {
		w.Header()[name] = values
	}
	w.WriteHeader(a.status)
	w.Write(a.body.Bytes())
}

// keep offers an answer to repeated requests and forgets the oldest ones.
func (o *once) keep(id string, a *answer) {
	close(a.ready)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.order = append(o.order, id)
	o.size += a.body.Len()
	for len(o.order) > 1 && (len(o.order) > maxAnswers || o.size > maxAnswerSize) {
		o.size -= o.saves[o.order[0]].body.Len()
		delete(o.saves, o.order[0])
		o.order = o.order[1:]
	}
}
