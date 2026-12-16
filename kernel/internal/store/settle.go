package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"

	"happynote/kernel/internal/sy"
)

// Merge describes what a sync did to the notes folder. Paths look like
// "/<notebook>/<doc>.sy". The sync library merges file by file, which can leave
// a document with two files, or in a place where no list shows it.
type Merge struct {
	Arrived map[string]bool          // paths the other side put there
	Base    func(path string) []byte // content both sides last agreed on, or nil
	BaseDoc func(id string) [][]byte // the same for a document, wherever it was
	Lost    []Lost                   // versions that lost against another edit
}

type Lost struct {
	Path string
	Data []byte
}

// Settle repairs the folder after a merge and keeps every losing version as a
// separate document. It returns the copies it made and whether files changed.
func (s *Store) Settle(m Merge) (copies []Doc, changed bool, err error) {
	trash := filepath.Join(s.Root, "trash", time.Now().Format("20060102-150405.000")+"-sync")
	restored, err := s.restoreBoxes(m)
	if err != nil {
		return nil, restored, err
	}
	lost := m.Lost
	s.mu.RLock()
	twice := s.twice
	s.mu.RUnlock()
	for id, places := range twice {
		changed = true
		extra, err := s.joinTwice(id, places, m, trash)
		if err != nil {
			return nil, true, err
		}
		lost = append(lost, extra...)
	}
	if restored || changed {
		if err := s.Rescan(s.Known()); err != nil {
			return nil, true, err
		}
	}
	moved, err := s.rehome()
	changed = changed || restored || moved
	if err != nil {
		return nil, changed, err
	}
	for _, l := range lost {
		if strings.HasSuffix(l.Path, "/.siyuan/sort.json") {
			if err := s.joinSort(l); err != nil {
				return copies, changed, err
			}
			changed = true
		}
		if !strings.HasSuffix(l.Path, ".sy") {
			continue
		}
		used, err := s.follow(l, m)
		if err != nil {
			return copies, changed, err
		}
		if used {
			changed = true
			continue
		}
		d, err := s.keepCopy(l)
		if err != nil {
			return copies, changed, err
		}
		copies, changed = append(copies, d), true
	}
	return copies, changed, nil
}

// stale tells whether content is what both sides last agreed on.
func (m Merge) stale(id string) func([]byte) bool {
	var base [][]byte
	if m.BaseDoc != nil {
		base = m.BaseDoc(id)
	}
	return func(b []byte) bool {
		for _, old := range base {
			if bytes.Equal(b, old) {
				return true
			}
		}
		return false
	}
}

// follow puts an edit into a document that was moved here but not edited.
func (s *Store) follow(l Lost, m Merge) (used bool, err error) {
	id := strings.TrimSuffix(path.Base(l.Path), ".sy")
	d, ok := s.Doc(id)
	if !ok || "/"+d.Box+d.Path == l.Path {
		return false, nil
	}
	file, err := s.File(d.Box, d.Path)
	if err != nil {
		return false, err
	}
	now, err := ReadFile(file)
	if err != nil || bytes.Equal(now, l.Data) {
		return err == nil, err
	}
	if !m.stale(id)(now) {
		return false, nil
	}
	if err = WriteFile(file, l.Data); err != nil {
		return false, err
	}
	return true, s.Refresh(id)
}

// Known lists the documents as they are now, for a later Rescan.
func (s *Store) Known() map[string]*Doc {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]*Doc, len(s.docs))
	for id, d := range s.docs {
		out[id] = d // entries are replaced, never changed
	}
	return out
}

// restoreBoxes brings back the settings of notebooks that were deleted on one
// side while the other side still wrote documents into them.
func (s *Store) restoreBoxes(m Merge) (changed bool, err error) {
	entries, err := os.ReadDir(s.Data)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		dir := filepath.Join(s.Data, e.Name())
		conf := filepath.Join(dir, ".siyuan", "conf.json")
		if !e.IsDir() || !ast.IsNodeIDPattern(e.Name()) {
			continue
		}
		if _, err := os.Stat(conf); !errors.Is(err, fs.ErrNotExist) || !hasDocs(dir) {
			continue
		}
		var data []byte
		if m.Base != nil {
			data = m.Base("/" + e.Name() + "/.siyuan/conf.json")
		}
		if data == nil {
			data, _ = json.MarshalIndent(map[string]any{"name": "恢复的笔记本", "closed": false}, "", "  ")
		}
		if err := WriteFile(conf, data); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

func hasDocs(dir string) (found bool) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".sy") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return
}

// joinTwice leaves one file of a document that one side moved and the other
// edited: the newest content, at the place it was moved to.
func (s *Store) joinTwice(id string, places []Doc, m Merge, trash string) (lost []Lost, err error) {
	full := func(d Doc) string { return "/" + d.Box + d.Path }
	sort.Slice(places, func(i, j int) bool {
		a, b := m.Arrived[full(places[i])], m.Arrived[full(places[j])]
		if a != b {
			return a
		}
		return full(places[i]) < full(places[j])
	})
	data := make([][]byte, len(places))
	newest := 0
	for i, d := range places {
		file, err := s.File(d.Box, d.Path)
		if err != nil {
			return nil, err
		}
		if data[i], err = ReadFile(file); err != nil {
			return nil, err
		}
		if d.Mtime > places[newest].Mtime {
			newest = i
		}
	}
	stale := m.stale(id)
	if stale(data[newest]) { // an edit counts for more than a newer date
		for i := range data {
			if !stale(data[i]) {
				newest = i
				break
			}
		}
	}
	for i := range places {
		if i != newest && !bytes.Equal(data[i], data[newest]) && !stale(data[i]) {
			lost = append(lost, Lost{Path: full(places[0]), Data: data[i]})
		}
	}
	// Every step leaves the content on disk, so stopping midway loses nothing.
	for i, d := range places {
		if err := WriteFile(filepath.Join(trash, d.Box, filepath.FromSlash(d.Path)), data[i]); err != nil {
			return nil, err
		}
	}
	keep, _ := s.File(places[0].Box, places[0].Path)
	if newest != 0 {
		if err := WriteFile(keep, data[newest]); err != nil {
			return nil, err
		}
	}
	for _, d := range places[1:] {
		file, _ := s.File(d.Box, d.Path)
		if err := os.Remove(file); err != nil {
			return nil, err
		}
		os.Remove(filepath.Dir(file)) // only when empty
	}
	return lost, nil
}

// rehome moves documents whose folder does not match their parent any more: the
// parent was moved away, or deleted, on the other side.
func (s *Store) rehome() (changed bool, err error) {
	for range len(s.Docs()) + 1 {
		id, box, parent, found := s.misplaced()
		if !found {
			return changed, nil
		}
		if err := s.Move(id, box, parent, -1); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, errors.New("the document tree could not be put in order")
}

func (s *Store) misplaced() (id, box, parent string, found bool) {
	docs := s.Known()
	ids := make([]string, 0, len(docs))
	for id := range docs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := docs[ids[i]], docs[ids[j]]
		if x, y := strings.Count(a.Path, "/"), strings.Count(b.Path, "/"); x != y {
			return x < y
		}
		return a.ID < b.ID
	})
	for _, id := range ids {
		d := docs[id]
		p := d.Parent()
		if p == "" {
			continue
		}
		// Two documents moved into each other have no way up; the first goes on top.
		seen := map[string]bool{id: true}
		for up := docs[p]; up != nil && up.Parent() != ""; up = docs[up.Parent()] {
			if up.Parent() == id {
				return id, d.Box, "", true
			}
			if seen[up.ID] {
				break
			}
			seen[up.ID] = true
		}
		if at := docs[p]; at != nil {
			if at.Box != d.Box || path.Dir(d.Path) != strings.TrimSuffix(at.Path, ".sy") {
				return id, at.Box, p, true
			}
			continue
		}
		for dir := path.Dir(path.Dir(d.Path)); dir != "/"; dir = path.Dir(dir) {
			if at := docs[path.Base(dir)]; at != nil {
				return id, at.Box, at.ID, true
			}
		}
		return id, d.Box, "", true
	}
	return
}

// joinSort adds positions only the losing list knows.
func (s *Store) joinSort(l Lost) error {
	box := strings.Split(l.Path, "/")[1]
	var other map[string]int
	if json.Unmarshal(l.Data, &other) != nil {
		return nil
	}
	order := map[string]int{}
	have := readSort(filepath.Join(s.Data, box))
	for id, n := range other {
		if _, ok := have[id]; !ok {
			order[id] = n
		}
	}
	s.mu.RLock()
	_, ok := s.boxes[box]
	s.mu.RUnlock()
	if !ok || len(order) == 0 {
		return nil
	}
	return s.setSort(box, order)
}

// keepCopy stores a losing version as its own document next to the winner.
func (s *Store) keepCopy(l Lost) (d Doc, err error) {
	parts := strings.SplitN(l.Path, "/", 3)
	if len(parts) != 3 {
		return d, ErrBadPath
	}
	box, parent := parts[1], ""
	if len(s.Boxes()) == 0 {
		return d, ErrNotFound
	}
	docs := s.Known()
	if at := docs[strings.TrimSuffix(path.Base(l.Path), ".sy")]; at != nil {
		box, parent = at.Box, at.Parent()
	} else {
		for dir := path.Dir("/" + parts[2]); dir != "/"; dir = path.Dir(dir) {
			if at := docs[path.Base(dir)]; at != nil {
				box, parent = at.Box, at.ID
				break
			}
		}
	}
	known := false
	for _, b := range s.Boxes() {
		known = known || b.ID == box
	}
	if !known {
		box, parent = s.Boxes()[0].ID, ""
	}
	s.WithLute(func(lu *lute.Lute) {
		tree, _, perr := sy.Parse(l.Data, lu)
		if perr != nil {
			err = perr
			return
		}
		title := tree.Root.IALAttr("title") + "（冲突副本 " + time.Now().Format("01-02 15:04") + "）"
		newIDs(tree.Root)
		var blocks []*ast.Node
		for n := tree.Root.FirstChild; n != nil; n = n.Next {
			blocks = append(blocks, n)
		}
		d, err = s.NewDoc(box, parent, "", title, blocks, lu)
	})
	return
}

// newIDs gives blocks fresh IDs and points references among them to those.
func newIDs(root *ast.Node) {
	ids := map[string]string{}
	ast.Walk(root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.Type != ast.NodeDocument && n.IsBlock() && n.ID != "" {
			ids[n.ID] = ast.NewNodeID()
			n.ID = ids[n.ID]
			n.SetIALAttr("id", n.ID)
		}
		return ast.WalkContinue
	})
	ast.Walk(root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.Type == ast.NodeTextMark && ids[n.TextMarkBlockRefID] != "" {
			n.TextMarkBlockRefID = ids[n.TextMarkBlockRefID]
		}
		return ast.WalkContinue
	})
}

// LockFiles keeps other readers away while a tool replaces files itself.
func LockFiles() (unlock func()) {
	files.Lock()
	return files.Unlock
}
