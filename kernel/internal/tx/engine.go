// Package tx applies editor transactions to documents.
package tx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/index"
	"happynote/kernel/internal/store"
	"happynote/kernel/internal/treenode"
)

type Transaction struct {
	Timestamp int64 `json:"timestamp"`
	Do        []*Op `json:"doOperations"`
	Undo      []*Op `json:"undoOperations"`
}

// snapshot is a document file before and after one edit.
type snapshot struct{ before, after []byte }

type entry struct {
	tx   *Transaction
	docs map[string]*snapshot
	size int
}

type history struct{ undo, redo []*entry }

const (
	historyEntries = 128
	historyBytes   = 64 << 20 // per document
	ownerLimit     = 200_000
)

// Engine is the only writer of documents. Edits are serialized by mu.
type Engine struct {
	Store *store.Store
	Index *index.Index

	mu    sync.Mutex
	owner map[string]string // block ID -> document, for documents used this run
	hist  map[string]*history

	edits atomic.Int64 // counts changes, so sync can tell whether there are any

	queueMu sync.Mutex
	queue   map[string]bool
	busy    bool
	idle    *sync.Cond
	wake    chan struct{}
}

func New(s *store.Store, ix *index.Index) *Engine {
	e := &Engine{Store: s, Index: ix, owner: map[string]string{}, hist: map[string]*history{},
		queue: map[string]bool{}, wake: make(chan struct{}, 1)}
	e.idle = sync.NewCond(&e.queueMu)
	go e.indexLoop()
	return e
}

// Edits grows with every change to a document.
func (e *Engine) Edits() int64 { return e.edits.Load() }

// Hold keeps documents unchanged until resume is called. resume reads again
// what changed on disk meanwhile and returns those documents, and the ones gone.
// It is for sync: what it finds does not count as an edit.
func (e *Engine) Hold() (resume func() (changed, gone []string, err error)) {
	e.mu.Lock()
	known := e.Store.Known()
	return func() (changed, gone []string, err error) {
		defer e.mu.Unlock()
		if err = e.Store.Rescan(known); err != nil {
			return
		}
		now := e.Store.Known()
		for id, d := range now {
			if k := known[id]; k == nil || k.Mtime != d.Mtime || k.Size != d.Size || k.Path != d.Path || k.Box != d.Box {
				changed = append(changed, id)
			}
		}
		for id := range known {
			if now[id] == nil {
				gone = append(gone, id)
			}
		}
		for _, id := range append(append([]string{}, changed...), gone...) {
			delete(e.hist, id) // undoing across another device's edit would drop it
		}
		if len(changed)+len(gone) > 0 {
			e.owner = map[string]string{}
			// Not edits: they came from a sync, which has nothing to send back.
			e.queueIndex(changed)
			e.queueIndex(gone)
		}
		return
	}
}

// Lock keeps documents unchanged while f runs.
func (e *Engine) Lock(f func() error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return f()
}

type run struct {
	e       *Engine
	lute    *lute.Lute
	trees   map[string]*parse.Tree
	before  map[string][]byte
	touched map[string]bool
	lost    []*ast.Node // containers a block was taken from
}

func (r *run) changed(t *parse.Tree) { r.touched[t.Root.ID] = true }

func (r *run) tree(block string) (*parse.Tree, error) {
	for _, t := range r.trees {
		if treenode.Find(t, block) != nil {
			return t, nil
		}
	}
	root := r.e.root(block)
	if root == "" || r.trees[root] != nil {
		return nil, fmt.Errorf("%w: %s", ErrBlockNotFound, block)
	}
	raw, err := r.e.read(root)
	if err != nil {
		return nil, err
	}
	t, err := r.e.Store.Load(root, r.lute)
	if err != nil {
		return nil, err
	}
	r.trees[root], r.before[root] = t, raw
	return t, nil
}

func (e *Engine) root(block string) string {
	if _, ok := e.Store.Doc(block); ok {
		return block
	}
	if r := e.owner[block]; r != "" {
		return r
	}
	if r := e.Index.Root(block); r != "" {
		return r
	}
	e.WaitIndex()
	return e.Index.Root(block)
}

// Root finds the document that holds a block.
func (e *Engine) Root(block string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.root(block)
}

// Read loads a private copy of the document holding block.
func (e *Engine) Read(block string, f func(*parse.Tree, *lute.Lute) error) (err error) {
	root := e.Root(block)
	if root == "" {
		return fmt.Errorf("%w: %s", ErrBlockNotFound, block)
	}
	e.Store.WithLute(func(l *lute.Lute) {
		var t *parse.Tree
		e.mu.Lock()
		if t, err = e.Store.Load(root, l); err == nil {
			e.remember(t)
		}
		e.mu.Unlock()
		if err == nil {
			err = f(t, l)
		}
	})
	return
}

func (e *Engine) remember(t *parse.Tree) {
	if len(e.owner) > ownerLimit {
		e.owner = map[string]string{}
	}
	for _, id := range treenode.BlockIDs(t.Root) {
		e.owner[id] = t.Root.ID
	}
}

// Perform applies a transaction: all of it, or none when any operation fails.
// It returns the documents that changed.
func (e *Engine) Perform(tx *Transaction) (roots []string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	docs, err := e.perform(tx.Do)
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	if len(tx.Undo) == 0 {
		for id := range docs {
			roots = append(roots, id)
		}
		return roots, nil // the editor offers no way back, so neither does the history
	}
	en := &entry{tx: tx, docs: docs}
	for id, s := range docs {
		roots = append(roots, id)
		en.size += len(s.before) + len(s.after)
	}
	for _, id := range roots {
		h := e.hist[id]
		if h == nil {
			h = &history{}
			e.hist[id] = h
		}
		h.redo = nil
		h.undo = trim(append(h.undo, en))
	}
	return roots, nil
}

// Change edits one block outside the undo history.
func (e *Engine) Change(block string, f func(*parse.Tree, *ast.Node, *lute.Lute) error) (root string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Store.WithLute(func(l *lute.Lute) {
		r := &run{e: e, lute: l, trees: map[string]*parse.Tree{}, before: map[string][]byte{}, touched: map[string]bool{}}
		t, n, rerr := r.node(block)
		if err = rerr; err != nil {
			return
		}
		if err = f(t, n, l); err == nil {
			root = t.Root.ID
			r.changed(t)
			_, err = r.commit()
		}
	})
	return
}

// trim keeps the newest entries within the limits, and always the last one.
func trim(list []*entry) []*entry {
	size := 0
	for i := len(list) - 1; i >= 0; i-- {
		size += list[i].size
		if i < len(list)-1 && (len(list)-i > historyEntries || size > historyBytes) {
			return append([]*entry(nil), list[i+1:]...)
		}
	}
	return list
}

func (e *Engine) perform(ops []*Op) (docs map[string]*snapshot, err error) {
	e.Store.WithLute(func(l *lute.Lute) {
		r := &run{e: e, lute: l, trees: map[string]*parse.Tree{}, before: map[string][]byte{}, touched: map[string]bool{}}
		if err = r.applyAll(ops); err == nil {
			docs, err = r.commit()
		}
	})
	return
}

// applyAll changes trees in memory only, so a failure or panic writes nothing.
func (r *run) applyAll(ops []*Op) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("transaction failed: %v", p)
		}
	}()
	for _, op := range ops {
		if err := r.apply(op); err != nil && !errors.Is(err, errSkip) {
			return fmt.Errorf("%s %s: %w", op.Action, op.ID, err)
		}
	}
	r.fixEmpty()
	return nil
}

func (r *run) commit() (map[string]*snapshot, error) {
	docs := map[string]*snapshot{}
	for id := range r.touched {
		err := r.e.Store.Save(r.trees[id], r.lute)
		var after []byte
		if err == nil {
			after, err = r.e.read(id)
		}
		if err != nil {
			for done, s := range docs {
				err = errors.Join(err, r.e.restore(done, s.before))
			}
			return nil, err
		}
		docs[id] = &snapshot{r.before[id], after}
		r.e.remember(r.trees[id])
		r.e.Reindex(id)
	}
	return docs, nil
}

func (e *Engine) file(root string) (string, error) {
	d, ok := e.Store.Doc(root)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrBlockNotFound, root)
	}
	return e.Store.File(d.Box, d.Path)
}

func (e *Engine) read(root string) ([]byte, error) {
	file, err := e.file(root)
	if err != nil {
		return nil, err
	}
	return store.ReadFile(file)
}

func (e *Engine) restore(root string, data []byte) error {
	file, err := e.file(root)
	if err != nil {
		return err
	}
	if err = store.WriteFile(file, data); err != nil {
		return err
	}
	if err = e.Store.Refresh(root); err != nil {
		return err
	}
	e.Store.WithLute(func(l *lute.Lute) {
		if t, lerr := e.Store.Load(root, l); lerr == nil {
			e.remember(t)
		}
	})
	e.Reindex(root)
	return nil
}

// UndoState reports whether a document can undo and redo.
func (e *Engine) UndoState(root string) (canUndo, canRedo bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if h := e.hist[root]; h != nil {
		return len(h.undo) > 0, len(h.redo) > 0
	}
	return
}

// Step undoes or redoes one transaction. It returns the operations that make an
// open editor match, and the documents that changed.
func (e *Engine) Step(root string, redo bool) (ops []*Op, roots []string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	h := e.hist[root]
	if h == nil {
		return nil, nil, nil
	}
	from := h.undo
	if redo {
		from = h.redo
	}
	if len(from) == 0 {
		return nil, nil, nil
	}
	en := from[len(from)-1]
	ops = en.tx.Undo
	if redo {
		ops = en.tx.Do
	}
	// Put the exact file back when nothing else touched it since. The operations
	// alone cannot: content under folded headings is not part of them.
	exact := true
	for id, s := range en.docs {
		want := s.after
		if redo {
			want = s.before
		}
		now, rerr := e.read(id)
		exact = exact && rerr == nil && bytes.Equal(now, want)
	}
	if !exact {
		if _, err = e.perform(ops); err != nil {
			return nil, nil, err
		}
	}
	for id, s := range en.docs {
		roots = append(roots, id)
		if exact {
			data := s.before
			if redo {
				data = s.after
			}
			if err = e.restore(id, data); err != nil {
				return nil, nil, err
			}
		}
		if o := e.hist[id]; o != nil && redo {
			o.redo, o.undo = without(o.redo, en), append(o.undo, en)
		} else if o != nil {
			o.undo, o.redo = without(o.undo, en), append(o.redo, en)
		}
	}
	return ops, roots, nil
}

func without(list []*entry, en *entry) []*entry {
	out := make([]*entry, 0, len(list))
	for _, x := range list {
		if x != en {
			out = append(out, x)
		}
	}
	return out
}

// Reindex queues documents for indexing, and counts as an edit.
func (e *Engine) Reindex(ids ...string) {
	if len(ids) == 0 {
		return
	}
	e.edits.Add(1)
	e.queueIndex(ids)
}

func (e *Engine) queueIndex(ids []string) {
	if len(ids) == 0 {
		return
	}
	e.queueMu.Lock()
	for _, id := range ids {
		e.queue[id] = true
	}
	e.queueMu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// WaitIndex blocks until queued documents are indexed.
func (e *Engine) WaitIndex() {
	e.queueMu.Lock()
	for len(e.queue) > 0 || e.busy {
		e.idle.Wait()
	}
	e.queueMu.Unlock()
}

func (e *Engine) indexLoop() {
	for range e.wake {
		indexed := 0
		for {
			batch := e.nextBatch()
			if batch == nil {
				break
			}
			e.indexBatch(batch)
			indexed += len(batch)
		}
		if indexed >= 64 {
			// Many documents at once (a first start, a sync that brought
			// many) leave memory behind that is not needed any more.
			debug.FreeOSMemory()
		}
		time.Sleep(50 * time.Millisecond) // gather fast typing into fewer writes
	}
}

func (e *Engine) nextBatch() (batch []string) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	for id := range e.queue {
		delete(e.queue, id)
		if batch = append(batch, id); len(batch) == 64 {
			break
		}
	}
	if e.busy = batch != nil; !e.busy {
		e.idle.Broadcast()
	}
	return
}

func (e *Engine) indexBatch(ids []string) {
	var items []index.Item
	var gone []string
	e.Store.WithLute(func(l *lute.Lute) {
		for _, id := range ids {
			d, ok := e.Store.Doc(id)
			if !ok {
				gone = append(gone, id)
				continue
			}
			t, err := e.Store.Load(id, l)
			if err != nil {
				fmt.Fprintln(os.Stderr, "index:", err)
				continue
			}
			items = append(items, index.Item{Doc: d, Tree: t})
		}
	})
	if err := errors.Join(e.Index.Put(items...), e.Index.Remove(gone...)); err != nil {
		fmt.Fprintln(os.Stderr, "index:", err)
	}
}

// Reconcile indexes documents that changed since known and forgets removed ones.
func (e *Engine) Reconcile(known map[string]*store.Doc) int {
	var ids []string
	seen := map[string]bool{}
	for _, d := range e.Store.Docs() {
		seen[d.ID] = true
		if k := known[d.ID]; k == nil || k.Mtime != d.Mtime || k.Size != d.Size || k.Path != d.Path || k.Box != d.Box {
			ids = append(ids, d.ID)
		}
	}
	for id := range known {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	e.Reindex(ids...)
	return len(ids)
}

// RenderVisible renders blocks without the parts folded headings hide.
func RenderVisible(nodes []*ast.Node, l *lute.Lute) string {
	var stack treenode.FoldHeadingStack
	var show []*ast.Node
	for _, n := range nodes {
		stack.Enter(n)
		if !stack.Hidden() && n.Type != ast.NodeKramdownBlockIAL {
			show = append(show, n)
		}
	}
	var b strings.Builder
	for _, n := range show {
		dom := l.RenderNodeBlockDOM(n)
		if len(treenode.CollectFoldHiddenNodes(n)) == 0 {
			b.WriteString(dom)
			continue
		}
		// Trim a copy, so the document itself keeps the hidden blocks.
		t := l.BlockDOM2Tree(dom)
		for _, h := range treenode.CollectFoldHiddenNodes(t.Root) {
			h.Unlink()
		}
		for c := t.Root.FirstChild; c != nil; c = c.Next {
			if c.Type != ast.NodeKramdownBlockIAL {
				b.WriteString(l.RenderNodeBlockDOM(c))
			}
		}
	}
	return b.String()
}
