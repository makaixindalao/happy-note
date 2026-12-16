// Package store keeps notebooks on disk in SiYuan's own layout:
//
//	<workspace>/data/<notebook>/.siyuan/{conf,sort}.json
//	<workspace>/data/<notebook>/<doc>/<child>.sy
//	<workspace>/data/assets
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/sy"
)

var (
	ErrNotFound = errors.New("not found")
	ErrReadOnly = errors.New("document uses features this version cannot save; opened read-only")
	ErrBadPath  = errors.New("invalid path")
)

type Box struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	Sort     int    `json:"sort"`
	SortMode int    `json:"sortMode"`
	Closed   bool   `json:"closed"`
}

type Doc struct {
	ID    string `json:"id"`
	Box   string `json:"box"`
	Path  string `json:"path"` // "/parent/child.sy"
	Title string `json:"title"`
	Icon  string `json:"icon"`
	Sort  int    `json:"sort"`
	Mtime int64  `json:"mtime"` // unix milliseconds
	Size  int64  `json:"size"`
}

// Parent returns the parent document ID, or "" at notebook level.
func (d *Doc) Parent() string {
	dir := path.Dir(d.Path)
	if dir == "/" {
		return ""
	}
	return path.Base(dir)
}

type Store struct {
	Root string // workspace folder
	Data string // <workspace>/data

	mu       sync.RWMutex
	boxes    map[string]*Box
	docs     map[string]*Doc
	writable map[string]bool  // documents proven to survive a rewrite
	twice    map[string][]Doc // documents found in more than one file
	pool     sync.Pool
}

func Open(root string) (*Store, error) { return OpenKnown(root, nil) }

// OpenKnown opens a notes folder, reading only documents that changed since known.
func OpenKnown(root string, known map[string]*Doc) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s := &Store{Root: abs, Data: filepath.Join(abs, "data")}
	s.pool.New = func() any { return sy.NewLute() }
	if err := os.MkdirAll(filepath.Join(s.Data, "assets"), 0o755); err != nil {
		return nil, err
	}
	return s, s.Rescan(known)
}

// WithLute lends a configured engine; engines are not safe for concurrent use.
func (s *Store) WithLute(f func(*lute.Lute)) {
	l := s.pool.Get().(*lute.Lute)
	defer s.pool.Put(l)
	f(l)
}

// Rescan rebuilds the document list. known supplies entries from an earlier run;
// those whose size and mtime still match are reused without opening the file.
func (s *Store) Rescan(known map[string]*Doc) error {
	entries, err := os.ReadDir(s.Data)
	if err != nil {
		return err
	}
	boxes, docs, twice := map[string]*Box{}, map[string]*Doc{}, map[string][]Doc{}
	for _, e := range entries {
		if !e.IsDir() || !ast.IsNodeIDPattern(e.Name()) {
			continue
		}
		box, err := readBox(s.Data, e.Name())
		if err != nil {
			continue // not a notebook, or an encrypted one
		}
		boxes[box.ID] = box
		order := readSort(filepath.Join(s.Data, box.ID))
		base := filepath.Join(s.Data, box.ID)
		err = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			id, ok := strings.CutSuffix(d.Name(), ".sy")
			if !ok || !ast.IsNodeIDPattern(id) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil // removed while scanning
			}
			rel, _ := filepath.Rel(base, p)
			doc := &Doc{ID: id, Box: box.ID, Path: "/" + filepath.ToSlash(rel), Mtime: info.ModTime().UnixMilli(), Size: info.Size()}
			if k := known[id]; k != nil && k.Mtime == doc.Mtime && k.Size == doc.Size {
				doc.Title, doc.Icon = k.Title, k.Icon
			} else if props, err := readHeader(p); err == nil {
				doc.Title, doc.Icon = props["title"], props["icon"]
			}
			doc.Sort = order[id]
			if first := docs[id]; first != nil {
				if twice[id] == nil {
					twice[id] = []Doc{*first}
				}
				twice[id] = append(twice[id], *doc)
			}
			docs[id] = doc
			return nil
		})
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.boxes, s.docs, s.twice, s.writable = boxes, docs, twice, map[string]bool{}
	s.mu.Unlock()
	return nil
}

func readBox(data, id string) (*Box, error) {
	raw, err := os.ReadFile(filepath.Join(data, id, ".siyuan", "conf.json"))
	if err != nil {
		return nil, err
	}
	var conf struct {
		Box
		Encrypted bool `json:"encrypted"`
	}
	if err := json.Unmarshal(raw, &conf); err != nil {
		return nil, err
	}
	if conf.Encrypted {
		return nil, errEncrypted
	}
	conf.Box.ID = id
	return &conf.Box, nil
}

var errEncrypted = errors.New("encrypted notebook")

func readSort(boxDir string) map[string]int {
	m := map[string]int{}
	if raw, err := os.ReadFile(filepath.Join(boxDir, ".siyuan", "sort.json")); err == nil {
		json.Unmarshal(raw, &m)
	}
	return m
}

// readHeader reads the root properties and stops before the document body.
func readHeader(file string) (map[string]string, error) {
	files.RLock()
	defer files.RUnlock()
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if key == "Properties" {
			var props map[string]string
			err := dec.Decode(&props)
			return props, err
		}
		if key == "Children" {
			break
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, err
		}
	}
	return nil, ErrNotFound
}

func (s *Store) Boxes() []*Box {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Box, 0, len(s.boxes))
	for _, b := range s.boxes {
		c := *b
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Store) Doc(id string) (Doc, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if d := s.docs[id]; d != nil {
		return *d, true
	}
	return Doc{}, false
}

func (s *Store) Docs() []Doc {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Doc, 0, len(s.docs))
	for _, d := range s.docs {
		out = append(out, *d)
	}
	return out
}

// HPath is the readable path, such as "/Project/Plan".
func (s *Store) HPath(id string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := s.docs[id]
	if d == nil {
		return ""
	}
	var b strings.Builder
	for _, part := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(d.Path, "/"), ".sy"), "/") {
		b.WriteByte('/')
		if p := s.docs[part]; p != nil {
			b.WriteString(p.Title)
		} else {
			b.WriteString(part)
		}
	}
	return b.String()
}

// File resolves a document path and refuses anything outside its notebook.
func (s *Store) File(box, p string) (string, error) {
	if !ast.IsNodeIDPattern(box) || !strings.HasPrefix(p, "/") || !filepath.IsLocal(filepath.FromSlash(p[1:])) {
		return "", fmt.Errorf("%w: %s%s", ErrBadPath, box, p)
	}
	return filepath.Join(s.Data, box, filepath.FromSlash(p[1:])), nil
}

func (s *Store) Load(id string, l *lute.Lute) (*parse.Tree, error) {
	d, ok := s.Doc(id)
	if !ok {
		return nil, fmt.Errorf("document %s: %w", id, ErrNotFound)
	}
	file, err := s.File(d.Box, d.Path)
	if err != nil {
		return nil, err
	}
	data, err := ReadFile(file)
	if err != nil {
		return nil, err
	}
	tree, _, err := sy.Parse(data, l)
	if err != nil {
		return nil, fmt.Errorf("document %s: %w", id, err)
	}
	tree.ID, tree.Box, tree.Path = id, d.Box, d.Path
	return tree, nil
}

// Save writes a document atomically. An existing file is checked once per run to
// be certain that rewriting it loses nothing.
func (s *Store) Save(tree *parse.Tree, l *lute.Lute) error {
	file, err := s.File(tree.Box, tree.Path)
	if err != nil {
		return err
	}
	id := tree.Root.ID
	s.mu.RLock()
	checked := s.writable[id]
	s.mu.RUnlock()
	if !checked {
		old, err := ReadFile(file)
		if err == nil && !sy.Lossless(old, l) {
			return fmt.Errorf("document %s: %w", id, ErrReadOnly)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	data, err := sy.Serialize(tree, l)
	if err != nil {
		return err
	}
	if err := WriteFile(file, data); err != nil {
		return err
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writable[id] = true
	d := &Doc{ID: id, Box: tree.Box, Path: tree.Path, Title: tree.Root.IALAttr("title"), Icon: tree.Root.IALAttr("icon"),
		Mtime: info.ModTime().UnixMilli(), Size: info.Size()}
	if old := s.docs[id]; old != nil {
		d.Sort = old.Sort
	}
	s.docs[id] = d
	return nil
}

// WriteFile replaces a file in one step, so a crash leaves the old or new content.
func WriteFile(file string, data []byte) error {
	return WriteFrom(file, strings.NewReader(string(data)))
}

func WriteFrom(file string, r io.Reader) (err error) {
	dir := filepath.Dir(file)
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err = io.Copy(tmp, r); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return replace(tmp.Name(), file)
}
