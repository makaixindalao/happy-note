// Package index keeps a rebuildable SQLite index: the document list, full text
// and block references. Notes never live here; deleting the file loses nothing.
package index

import (
	"database/sql"
	"fmt"
	"html"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"
	_ "modernc.org/sqlite"

	"happynote/kernel/internal/store"
)

const schemaVersion = 2

const schema = `
CREATE TABLE docs(id TEXT PRIMARY KEY, box TEXT, path TEXT, title TEXT, icon TEXT, mtime INTEGER, size INTEGER);
CREATE TABLE blocks(rowid INTEGER PRIMARY KEY, id TEXT, root TEXT, type TEXT, content TEXT, name TEXT, alias TEXT, memo TEXT, updated TEXT);
CREATE INDEX blocks_id ON blocks(id);
CREATE INDEX blocks_root ON blocks(root);
CREATE TABLE refs(block TEXT, root TEXT, def TEXT);
CREATE INDEX refs_root ON refs(root);
CREATE INDEX refs_def ON refs(def);
CREATE TABLE tags(root TEXT, tag TEXT);
CREATE INDEX tags_root ON tags(root);
CREATE VIRTUAL TABLE fts USING fts5(content, content='blocks', content_rowid='rowid', tokenize='trigram');
CREATE TRIGGER blocks_ai AFTER INSERT ON blocks BEGIN INSERT INTO fts(rowid, content) VALUES (new.rowid, new.content); END;
CREATE TRIGGER blocks_ad AFTER DELETE ON blocks BEGIN INSERT INTO fts(fts, rowid, content) VALUES ('delete', old.rowid, old.content); END;
PRAGMA user_version = 2;`

type Index struct{ db *sql.DB }

func Open(file string) (*Index, error) {
	ix, err := open(file)
	if err == nil {
		return ix, nil
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(file + suffix) // unreadable or old: rebuild from the notes
	}
	return open(file)
}

func open(file string) (*Index, error) {
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=cache_size(-16000)")
	if err != nil {
		return nil, err
	}
	var v int
	if err = db.QueryRow(`PRAGMA user_version`).Scan(&v); err == nil {
		switch v {
		case schemaVersion:
		case 0:
			_, err = db.Exec(schema)
		default:
			err = fmt.Errorf("index version %d", v)
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Index{db}, nil
}

func (ix *Index) Close() error { return ix.db.Close() }

// Known returns the documents indexed earlier, for a fast start.
func (ix *Index) Known() (map[string]*store.Doc, error) {
	rows, err := ix.db.Query(`SELECT id, box, path, title, icon, mtime, size FROM docs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]*store.Doc{}
	for rows.Next() {
		d := &store.Doc{}
		if err := rows.Scan(&d.ID, &d.Box, &d.Path, &d.Title, &d.Icon, &d.Mtime, &d.Size); err != nil {
			return nil, err
		}
		m[d.ID] = d
	}
	return m, rows.Err()
}

// Item is one document to index.
type Item struct {
	Doc  store.Doc
	Tree *parse.Tree
}

// Put replaces everything indexed for the given documents in one transaction.
func (ix *Index) Put(items ...Item) error {
	if len(items) == 0 {
		return nil
	}
	return ix.in(func(tx *sql.Tx) error {
		ins, err := tx.Prepare(`INSERT INTO blocks(id, root, type, content, name, alias, memo, updated) VALUES (?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer ins.Close()
		ref, err := tx.Prepare(`INSERT INTO refs(block, root, def) VALUES (?,?,?)`)
		if err != nil {
			return err
		}
		defer ref.Close()
		for _, it := range items {
			d := it.Doc
			if err := remove(tx, d.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO docs VALUES (?,?,?,?,?,?,?)`, d.ID, d.Box, d.Path, d.Title, d.Icon, d.Mtime, d.Size); err != nil {
				return err
			}
			for tag := range docTags(it.Tree.Root) {
				if _, err := tx.Exec(`INSERT INTO tags VALUES (?,?)`, d.ID, tag); err != nil {
					return err
				}
			}
			var werr error
			ast.Walk(it.Tree.Root, func(n *ast.Node, entering bool) ast.WalkStatus {
				if !entering {
					return ast.WalkContinue
				}
				if n.Type == ast.NodeTextMark && n.IsTextMarkType("block-ref") && n.TextMarkBlockRefID != "" {
					if b := ownerBlock(n); b != nil {
						_, werr = ref.Exec(b.ID, d.ID, n.TextMarkBlockRefID)
					}
				} else if n.IsBlock() && n.ID != "" && n.Type != ast.NodeKramdownBlockIAL {
					_, werr = ins.Exec(n.ID, d.ID, n.Type.String(), text(n), n.IALAttr("name"), n.IALAttr("alias"), n.IALAttr("memo"), n.IALAttr("updated"))
				}
				if werr != nil {
					return ast.WalkStop
				}
				return ast.WalkContinue
			})
			if werr != nil {
				return werr
			}
		}
		return nil
	})
}

func (ix *Index) Remove(ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	return ix.in(func(tx *sql.Tx) error {
		for _, id := range ids {
			if err := remove(tx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (ix *Index) in(f func(*sql.Tx) error) error {
	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func remove(tx *sql.Tx, id string) error {
	for _, q := range []string{`DELETE FROM blocks WHERE root=?`, `DELETE FROM refs WHERE root=?`, `DELETE FROM tags WHERE root=?`, `DELETE FROM docs WHERE id=?`} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return nil
}

func ownerBlock(n *ast.Node) *ast.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.IsBlock() && p.ID != "" {
			return p
		}
	}
	return nil
}

// text is the searchable text. Containers hold none, so a hit is listed once.
func text(n *ast.Node) string {
	if n.Type == ast.NodeDocument {
		return html.UnescapeString(n.IALAttr("title"))
	}
	if n.IsContainerBlock() {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(n.Content()))
}

// Root finds the document holding a block.
func (ix *Index) Root(block string) (root string) {
	ix.db.QueryRow(`SELECT root FROM blocks WHERE id=? LIMIT 1`, block).Scan(&root)
	return
}

type Hit struct {
	ID      string `json:"id"`
	Root    string `json:"rootID"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Updated string `json:"updated"`
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Search returns blocks containing every word of query, titles first. A root
// limits it to one document.
func (ix *Index) Search(query, root string, limit int) ([]Hit, error) {
	words := strings.Fields(query)
	if len(words) == 0 {
		return []Hit{}, nil
	}
	var where []string
	var args []any
	for _, w := range words {
		if utf8.RuneCountInString(w) >= 3 { // the trigram index needs three characters
			where = append(where, `b.rowid IN (SELECT rowid FROM fts WHERE fts MATCH ?)`)
			args = append(args, `"`+strings.ReplaceAll(w, `"`, `""`)+`"`)
		} else {
			where = append(where, `b.content LIKE ? ESCAPE '\'`)
			args = append(args, "%"+likeEscape.Replace(w)+"%")
		}
	}
	if root != "" {
		where, args = append(where, `b.root=?`), append(args, root)
	}
	return ix.hits(`SELECT b.id, b.root, b.type, b.content, b.updated FROM blocks b WHERE `+strings.Join(where, " AND ")+
		` ORDER BY b.type='NodeDocument' DESC, b.type='NodeHeading' DESC, b.updated DESC LIMIT ?`, append(args, limit)...)
}

// Backlinks returns the blocks that reference def or any block inside it.
func (ix *Index) Backlinks(def string) ([]Hit, error) {
	return ix.hits(`SELECT DISTINCT b.id, b.root, b.type, b.content, b.updated
FROM refs r JOIN blocks b ON b.id=r.block AND b.root=r.root
WHERE r.def=?1 OR r.def IN (SELECT id FROM blocks WHERE root=?1) ORDER BY b.updated DESC LIMIT 512`, def)
}

func (ix *Index) hits(q string, args ...any) ([]Hit, error) {
	rows, err := ix.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hit{}
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.ID, &h.Root, &h.Type, &h.Content, &h.Updated); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// RefBlocks lists the blocks that refer to exactly this block.
func (ix *Index) RefBlocks(def string) ([]Hit, error) {
	return ix.hits(`SELECT DISTINCT b.id, b.root, b.type, b.content, b.updated
FROM refs r JOIN blocks b ON b.id=r.block AND b.root=r.root WHERE r.def=? ORDER BY b.updated DESC LIMIT 512`, def)
}

// RefCounts counts references to each block of a document.
func (ix *Index) RefCounts(root string) map[string]int {
	m := map[string]int{}
	rows, err := ix.db.Query(`SELECT def, count(*) FROM refs WHERE def IN (SELECT id FROM blocks WHERE root=?) GROUP BY def`, root)
	if err != nil {
		return m
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if rows.Scan(&id, &n) == nil {
			m[id] = n
		}
	}
	return m
}

// Texts returns the text of blocks, preferring a block's own name.
func (ix *Index) Texts(ids []string) map[string]string {
	m := map[string]string{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		rows, err := ix.db.Query(`SELECT id, CASE WHEN name<>'' THEN name ELSE content END FROM blocks WHERE id IN (?`+strings.Repeat(",?", n-1)+`)`, args...)
		if err != nil {
			return m
		}
		for rows.Next() {
			var id, text string
			if rows.Scan(&id, &text) == nil {
				m[id] = text
			}
		}
		rows.Close()
		ids = ids[n:]
	}
	return m
}

func docTags(root *ast.Node) map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Split(html.UnescapeString(root.IALAttr("tags")), ",") {
		if t = strings.TrimSpace(t); t != "" {
			m[t] = true
		}
	}
	ast.Walk(root, func(n *ast.Node, entering bool) ast.WalkStatus {
		if entering && n.Type == ast.NodeTextMark && n.IsTextMarkType("tag") {
			if t := strings.TrimSpace(html.UnescapeString(n.TextMarkTextContent)); t != "" {
				m[t] = true
			}
		}
		return ast.WalkContinue
	})
	return m
}

// Tags lists tags containing key, the most used first.
func (ix *Index) Tags(key string, limit int) ([]string, error) {
	out := []string{}
	rows, err := ix.db.Query(`SELECT tag FROM tags WHERE tag LIKE ? ESCAPE '\' GROUP BY tag ORDER BY count(*) DESC, tag LIMIT ?`, "%"+likeEscape.Replace(key)+"%", limit)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return out, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
