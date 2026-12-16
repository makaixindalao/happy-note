package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"
)

// NewDoc creates a document under parent, or at notebook level when parent is "".
func (s *Store) NewDoc(box, parent, id, title string, blocks []*ast.Node, l *lute.Lute) (Doc, error) {
	s.mu.RLock()
	_, boxOK := s.boxes[box]
	_, taken := s.docs[id]
	last := 0
	for _, d := range s.docs {
		if d.Box == box && d.Parent() == parent && d.Sort >= last {
			last = d.Sort + 1
		}
	}
	s.mu.RUnlock()
	if !boxOK {
		return Doc{}, fmt.Errorf("notebook %s: %w", box, ErrNotFound)
	}
	if id == "" {
		id = ast.NewNodeID()
	}
	if !ast.IsNodeIDPattern(id) || taken {
		return Doc{}, fmt.Errorf("document ID %q cannot be used", id)
	}
	dir := "/"
	if parent != "" {
		p, ok := s.Doc(parent)
		if !ok || p.Box != box {
			return Doc{}, fmt.Errorf("parent document %s: %w", parent, ErrNotFound)
		}
		dir = strings.TrimSuffix(p.Path, ".sy")
	}
	root := &ast.Node{Type: ast.NodeDocument, ID: id, Spec: "2"}
	root.KramdownIAL = [][]string{{"id", id}, {"title", ""}, {"type", "doc"}, {"updated", id[:14]}}
	root.SetIALAttr("title", cleanTitle(title))
	for _, b := range blocks {
		root.AppendChild(b)
	}
	if root.FirstChild == nil {
		p := &ast.Node{Type: ast.NodeParagraph, ID: ast.NewNodeID()}
		p.SetIALAttr("id", p.ID)
		p.SetIALAttr("updated", p.ID[:14])
		root.AppendChild(p)
	}
	tree := &parse.Tree{ID: id, Root: root, Box: box, Path: path.Join(dir, id+".sy"), Context: &parse.Context{ParseOption: l.ParseOptions}}
	if err := s.Save(tree, l); err != nil {
		return Doc{}, err
	}
	if err := s.setSort(box, map[string]int{id: last}); err != nil {
		return Doc{}, err
	}
	d, _ := s.Doc(id)
	return d, nil
}

func cleanTitle(title string) string {
	title = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, title))
	if r := []rune(title); len(r) > 512 {
		title = string(r[:512])
	}
	if title == "" {
		return "Untitled"
	}
	return title
}

func (s *Store) Rename(id, title string, l *lute.Lute) error {
	tree, err := s.Load(id, l)
	if err != nil {
		return err
	}
	tree.Root.DocumentTitle = nil // a plain title replaces a formatted one
	tree.Root.RemoveIALAttr("custom-sy-title-empty")
	tree.Root.SetIALAttr("title", cleanTitle(title))
	tree.Root.SetIALAttr("updated", time.Now().Format("20060102150405"))
	return s.Save(tree, l)
}

// Children lists direct children in display order. parent is "" at notebook level.
func (s *Store) Children(box, parent string) []Doc {
	out := []Doc{}
	for _, d := range s.Docs() {
		if d.Box == box && d.Parent() == parent {
			out = append(out, d)
		}
	}
	sortDocs(out)
	return out
}

// subtree returns a document and everything below it.
func (s *Store) subtree(d Doc) []Doc {
	prefix := strings.TrimSuffix(d.Path, ".sy") + "/"
	out := []Doc{d}
	for _, c := range s.Docs() {
		if c.Box == d.Box && strings.HasPrefix(c.Path, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// Move puts a document, with its children, under parent at position index among
// its new siblings (-1 for last).
func (s *Store) Move(id, box, parent string, index int) error {
	d, ok := s.Doc(id)
	if !ok {
		return fmt.Errorf("document %s: %w", id, ErrNotFound)
	}
	s.mu.RLock()
	_, boxOK := s.boxes[box]
	s.mu.RUnlock()
	if !boxOK {
		return fmt.Errorf("notebook %s: %w", box, ErrNotFound)
	}
	dir := "/"
	if parent != "" {
		p, ok := s.Doc(parent)
		if !ok || p.Box != box {
			return fmt.Errorf("parent document %s: %w", parent, ErrNotFound)
		}
		if parent == id || strings.HasPrefix(p.Path, strings.TrimSuffix(d.Path, ".sy")+"/") && p.Box == d.Box {
			return errors.New("a document cannot be moved into itself")
		}
		dir = strings.TrimSuffix(p.Path, ".sy")
	}
	to := path.Join(dir, id+".sy")
	if to != d.Path || box != d.Box {
		moved := s.subtree(d)
		if err := s.renameDoc(d.Box, d.Path, filepath.Join(s.Data, box), to); err != nil {
			return err
		}
		s.mu.Lock()
		oldDir, newDir := strings.TrimSuffix(d.Path, ".sy"), strings.TrimSuffix(to, ".sy")
		for _, m := range moved {
			if x := s.docs[m.ID]; x != nil {
				c := *x
				c.Box, c.Path = box, newDir+strings.TrimPrefix(c.Path, oldDir)
				s.docs[m.ID] = &c
			}
		}
		s.mu.Unlock()
	}
	var ids []string
	for _, c := range s.Children(box, parent) {
		if c.ID != id {
			ids = append(ids, c.ID)
		}
	}
	if index < 0 || index > len(ids) {
		index = len(ids)
	}
	ids = append(ids[:index], append([]string{id}, ids[index:]...)...)
	order := map[string]int{}
	for i, c := range ids {
		order[c] = i
	}
	return s.setSort(box, order)
}

// renameDoc moves the document file and the folder holding its children. If the
// second step fails the first is undone, so they never end up apart.
func (s *Store) renameDoc(box, from, toBase, to string) error {
	src, err := s.File(box, from)
	if err != nil {
		return err
	}
	dst := filepath.Join(toBase, filepath.FromSlash(to[1:]))
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("%s already exists", to)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	srcDir, dstDir := strings.TrimSuffix(src, ".sy"), strings.TrimSuffix(dst, ".sy")
	_, derr := os.Stat(srcDir)
	if derr == nil {
		if err := replace(srcDir, dstDir); err != nil {
			return err
		}
	}
	if err := replace(src, dst); err != nil {
		if derr == nil {
			err = errors.Join(err, replace(dstDir, srcDir))
		}
		return err
	}
	os.Remove(filepath.Dir(src)) // only succeeds once the old parent folder is empty
	return nil
}

// Remove moves a document and its children to <workspace>/trash and returns the
// IDs that are gone.
func (s *Store) Remove(id string) ([]string, error) {
	d, ok := s.Doc(id)
	if !ok {
		return nil, fmt.Errorf("document %s: %w", id, ErrNotFound)
	}
	gone := s.subtree(d)
	base := filepath.Join(s.Root, "trash", time.Now().Format("20060102-150405.000"), d.Box)
	if err := s.renameDoc(d.Box, d.Path, base, d.Path); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(gone))
	s.mu.Lock()
	for _, g := range gone {
		ids = append(ids, g.ID)
		delete(s.docs, g.ID)
		delete(s.writable, g.ID)
	}
	s.mu.Unlock()
	return ids, nil
}

func (s *Store) NewBox(name string) (*Box, error) {
	b := &Box{ID: ast.NewNodeID(), Name: cleanTitle(name)}
	for _, x := range s.Boxes() {
		b.Sort = max(b.Sort, x.Sort+1)
	}
	if err := s.editConf(b.ID, func(m map[string]any) {
		m["name"], m["sort"], m["icon"], m["closed"], m["sortMode"] = b.Name, b.Sort, "", false, 15
	}); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.boxes[b.ID] = b
	s.mu.Unlock()
	return b, nil
}

func (s *Store) RenameBox(id, name string) error {
	s.mu.RLock()
	b := s.boxes[id]
	s.mu.RUnlock()
	if b == nil {
		return fmt.Errorf("notebook %s: %w", id, ErrNotFound)
	}
	name = cleanTitle(name)
	if err := s.editConf(id, func(m map[string]any) { m["name"] = name }); err != nil {
		return err
	}
	c := *b
	c.Name = name
	s.mu.Lock()
	s.boxes[id] = &c
	s.mu.Unlock()
	return nil
}

// RemoveBox moves a whole notebook to the trash folder.
func (s *Store) RemoveBox(id string) ([]string, error) {
	s.mu.RLock()
	b := s.boxes[id]
	s.mu.RUnlock()
	if b == nil {
		return nil, fmt.Errorf("notebook %s: %w", id, ErrNotFound)
	}
	base := filepath.Join(s.Root, "trash", time.Now().Format("20060102-150405.000"))
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, err
	}
	if err := replace(filepath.Join(s.Data, id), filepath.Join(base, id)); err != nil {
		return nil, err
	}
	var ids []string
	s.mu.Lock()
	delete(s.boxes, id)
	for docID, d := range s.docs {
		if d.Box == id {
			ids = append(ids, docID)
			delete(s.docs, docID)
			delete(s.writable, docID)
		}
	}
	s.mu.Unlock()
	return ids, nil
}

// editConf changes conf.json and keeps settings only SiYuan uses.
func (s *Store) editConf(box string, f func(map[string]any)) error {
	return editJSON(filepath.Join(s.Data, box, ".siyuan", "conf.json"), f)
}

func (s *Store) setSort(box string, order map[string]int) error {
	err := editJSON(filepath.Join(s.Data, box, ".siyuan", "sort.json"), func(m map[string]any) {
		for id, n := range order {
			m[id] = n
		}
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	for id, n := range order {
		if d := s.docs[id]; d != nil {
			c := *d
			c.Sort = n
			s.docs[id] = &c
		}
	}
	s.mu.Unlock()
	return nil
}

func editJSON(file string, f func(map[string]any)) error {
	m := map[string]any{}
	raw, err := ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &m)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return err // never replace a file that could not be understood
	}
	f(m)
	if raw, err = json.MarshalIndent(m, "", "  "); err != nil {
		return err
	}
	return WriteFile(file, raw)
}
