package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/88250/lute"
	"github.com/88250/lute/ast"
	"github.com/88250/lute/parse"

	"happynote/kernel/internal/index"
	"happynote/kernel/internal/store"
)

type found struct {
	ID       string            `json:"id"`
	Box      string            `json:"box"`
	Path     string            `json:"path"`
	HPath    string            `json:"hPath"`
	RootID   string            `json:"rootID"`
	Type     string            `json:"type"`
	SubType  string            `json:"subType"`
	Content  string            `json:"content"`
	RefText  string            `json:"refText"`
	Name     string            `json:"name"`
	Alias    string            `json:"alias"`
	Memo     string            `json:"memo"`
	IAL      map[string]string `json:"ial"`
	RefCount int               `json:"refCount"`
	Updated  string            `json:"updated"`
}

func (s *Server) found(hits []index.Hit, query string, around int) []found {
	names := map[string]string{}
	for _, b := range s.Store.Boxes() {
		names[b.ID] = b.Name
	}
	words := strings.Fields(query)
	out := []found{}
	for _, h := range hits {
		d, ok := s.Store.Doc(h.Root)
		if !ok {
			continue
		}
		f := found{ID: h.ID, Box: d.Box, Path: d.Path, RootID: h.Root, Type: h.Type, Updated: h.Updated,
			HPath: html.EscapeString(names[d.Box] + html.UnescapeString(s.Store.HPath(d.ID))), IAL: map[string]string{},
			RefText: html.EscapeString(shorten(h.Content, 96)), Content: mark(h.Content, words, around)}
		if h.Type == "NodeDocument" && d.Icon != "" {
			f.IAL["icon"] = d.Icon
		}
		out = append(out, f)
	}
	return out
}

func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}

// mark escapes text, cuts it around the first match and highlights the matches.
func mark(text string, words []string, around int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(words) == 0 {
		return html.EscapeString(shorten(text, around*4))
	}
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	re := regexp.MustCompile("(?i)" + strings.Join(quoted, "|"))
	if at := re.FindStringIndex(text); at != nil {
		if r := []rune(text[:at[0]]); len(r) > around {
			text = "..." + string(r[len(r)-around:]) + text[at[0]:]
		}
	}
	text = shorten(text, around*8)
	b := &strings.Builder{}
	last := 0
	for _, at := range re.FindAllStringIndex(text, -1) {
		b.WriteString(html.EscapeString(text[last:at[0]]) + "<mark>" + html.EscapeString(text[at[0]:at[1]]) + "</mark>")
		last = at[1]
	}
	return b.String() + html.EscapeString(text[last:])
}

var blockID = regexp.MustCompile(`\d{14}-[0-9a-z]{7}`)

func (s *Server) miscRoutes() {
	api(s, "block/getRefIDs", func(q blockQuery) (any, error) {
		hits, err := s.Engine.Index.RefBlocks(q.ID)
		if err != nil {
			return nil, err
		}
		refs, original := []obj{}, obj{}
		for _, h := range hits {
			refs = append(refs, obj{"refID": h.ID, "defIDs": []string{q.ID}})
			original[h.ID] = h.ID
		}
		return obj{"refDefs": refs, "originalRefBlockIDs": original}, nil
	})
	api(s, "search/searchAsset", func(q struct {
		K    string   `json:"k"`
		Exts []string `json:"exts"`
	}) (any, error) {
		return s.searchAssets(q.K, q.Exts), nil
	})
	api(s, "asset/statAsset", func(q struct {
		Path string `json:"path"`
	}) (any, error) {
		link, _, _ := strings.Cut(q.Path, "?")
		st, err := os.Stat(s.assetFile(link))
		if err != nil {
			return nil, failure{1, "asset not found"}
		}
		when := st.ModTime().Format("2006-01-02 15:04:05")
		return obj{"size": st.Size(), "hSize": humanSize(st.Size()), "updated": st.ModTime().UnixMilli(), "hUpdated": when,
			"created": st.ModTime().UnixMilli(), "hCreated": when}, nil
	})
	for _, p := range []string{"attr/getBookmarkLabels", "system/getSysFonts", "system/getCustomFonts"} {
		api(s, p, func(struct{}) (any, error) { return []string{}, nil })
	}
	api(s, "search/blocks", func(q struct {
		Query string `json:"query"`
		Root  string `json:"root"`
		Limit int    `json:"limit"`
	}) (any, error) {
		if strings.TrimSpace(q.Query) == "" {
			if q.Root != "" {
				return []found{}, nil
			}
			return s.found(s.recent(32), "", 40), nil
		}
		hits, err := s.Engine.Index.Search(q.Query, q.Root, min(max(q.Limit, 1), 256))
		return s.found(hits, q.Query, 40), err
	})
	api(s, "search/backlinks", func(q blockQuery) (any, error) {
		hits, err := s.Engine.Index.Backlinks(q.ID)
		return s.found(hits, "", 60), err
	})
	api(s, "search/searchRefBlock", func(q struct {
		Key    string `json:"k"`
		ID     string `json:"id"`
		Before int    `json:"beforeLen"`
		ReqID  any    `json:"reqId"`
	}) (any, error) {
		key := strings.TrimSpace(q.Key)
		var hits []index.Hit
		var err error
		exact := false
		if key == "" { // nothing typed yet: offer the documents edited last
			hits = s.recent(16)
		} else if hits, err = s.Engine.Index.Search(key, "", 64); err != nil {
			return nil, err
		}
		keep := hits[:0]
		for _, h := range hits {
			if h.ID != q.ID {
				keep = append(keep, h)
			}
			exact = exact || h.Type == "NodeDocument" && strings.EqualFold(h.Content, key)
		}
		return obj{"reqId": q.ReqID, "blocks": s.found(keep, key, max(8, q.Before)), "newDoc": key != "" && !exact, "k": html.EscapeString(key)}, nil
	})
	api(s, "search/searchTag", func(q struct {
		Key string `json:"k"`
	}) (any, error) {
		tags, err := s.Engine.Index.Tags(strings.TrimSpace(q.Key), 64)
		for i, t := range tags {
			tags[i] = mark(t, strings.Fields(q.Key), 64)
		}
		return obj{"tags": tags, "k": q.Key}, err
	})
	// Embedded blocks are stored as SQL. Only the common form that names blocks
	// by ID is supported; there is no SQL engine behind this.
	api(s, "search/searchEmbedBlock", func(q struct {
		Stmt string `json:"stmt"`
	}) (any, error) {
		return s.embed(blockID.FindAllString(q.Stmt, 64))
	})
	api(s, "search/getEmbedBlock", func(q struct {
		IDs []string `json:"includeIDs"`
	}) (any, error) {
		return s.embed(q.IDs)
	})

	api(s, "lute/html2BlockDOM", func(q struct {
		DOM       string `json:"dom"`
		Preflight bool   `json:"preflight"`
	}) (any, error) {
		var out string
		s.Store.WithLute(func(l *lute.Lute) {
			t := l.HTML2Tree(q.DOM)
			if t == nil || t.Root == nil {
				return
			}
			md, err := lute.FormatNodeSync(t.Root, l.ParseOptions, l.RenderOptions)
			if err == nil {
				out = l.Md2BlockDOM(md, false)
			}
		})
		if out == "" && strings.TrimSpace(q.DOM) != "" {
			return nil, errors.New("无法转换这段内容")
		}
		if q.Preflight {
			return obj{"converted": true, "dom": out, "normalizedHTML": q.DOM, "useHTML": true}, nil
		}
		return out, nil
	})
	markdown := func(q blockQuery) (out string, err error) {
		err = s.read(q.ID, func(_ *parse.Tree, n *ast.Node, l *lute.Lute) (err error) {
			out, err = lute.ProtyleExportMdNodeSync(n, l.ParseOptions, l.RenderOptions)
			return
		})
		return
	}
	api(s, "lute/copyStdMarkdown", func(q blockQuery) (any, error) { return markdown(q) })
	api(s, "export/exportMdContent", func(q blockQuery) (any, error) {
		md, err := markdown(q)
		return obj{"hPath": html.UnescapeString(s.Store.HPath(s.Engine.Root(q.ID))), "content": md}, err
	})
	onBlock(s, "export/preview", func(t *parse.Tree, _ *ast.Node, l *lute.Lute) any {
		return obj{"html": l.ProtylePreview(t, l.RenderOptions, l.ParseOptions), "fillCSSVar": false}
	})
	api(s, "clipboard/preparePasteAssets", func(q struct {
		Assets []string `json:"assets"`
	}) (any, error) {
		m := map[string]string{}
		for _, a := range q.Assets {
			m[a] = a
		}
		return m, nil
	})

	api(s, "system/getEmojiConf", func(struct{}) (any, error) { return s.emojis() })
	api(s, "storage/getLocalStorage", func(struct{}) (any, error) { return s.storage(nil) })
	api(s, "storage/setLocalStorageVal", func(q struct {
		Key string          `json:"key"`
		Val json.RawMessage `json:"val"`
	}) (any, error) {
		_, err := s.storage(func(m map[string]json.RawMessage) { m[q.Key] = q.Val })
		return nil, err
	})
	api(s, "storage/getInlineStyles", func(struct{}) (any, error) { return nil, nil })
	api(s, "notes/import", s.importNotes)
}

// recent lists the documents changed last.
func (s *Server) recent(n int) (hits []index.Hit) {
	docs := s.Store.Docs()
	sort.Slice(docs, func(i, j int) bool { return docs[i].Mtime > docs[j].Mtime })
	for _, d := range docs[:min(n, len(docs))] {
		hits = append(hits, index.Hit{ID: d.ID, Root: d.ID, Type: "NodeDocument", Content: html.UnescapeString(d.Title)})
	}
	return
}

func (s *Server) embed(ids []string) (any, error) {
	out := []obj{}
	for _, b := range ids {
		err := s.read(b, func(t *parse.Tree, n *ast.Node, l *lute.Lute) error {
			nodes := []*ast.Node{n}
			if n.Type == ast.NodeDocument {
				nodes = nil
				for c := n.FirstChild; c != nil && len(nodes) < 64; c = c.Next {
					if isBlock(c) {
						nodes = append(nodes, c)
					}
				}
			}
			out = append(out, obj{"block": obj{"id": n.ID, "rootID": t.Root.ID, "box": t.Box, "path": t.Path, "type": n.Type.String(),
				"content": s.Engine.DOM(t, nodes, l), "ial": attrs(n)}, "blockPaths": []any{}, "allowChildOperation": false})
			return nil
		})
		if err != nil {
			continue // the embedded block is gone
		}
	}
	return obj{"blocks": out}, nil
}

var storageMu sync.Mutex

// storage reads or changes view settings of this machine, such as the last
// scroll positions. They stay outside the notes, so they are never synced.
func (s *Server) storage(change func(map[string]json.RawMessage)) (map[string]json.RawMessage, error) {
	storageMu.Lock()
	defer storageMu.Unlock()
	file := filepath.Join(s.Store.Root, "conf", "view.json")
	m := map[string]json.RawMessage{}
	if raw, err := store.ReadFile(file); err == nil {
		json.Unmarshal(raw, &m)
	}
	if change == nil {
		return m, nil
	}
	change(m)
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return m, store.WriteFile(file, raw)
}

func (s *Server) emojis() (any, error) {
	raw, err := os.ReadFile(filepath.Join(s.Web, "appearance", "emojis", "conf.json"))
	if err != nil {
		return nil, err
	}
	var groups []any
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, err
	}
	items := []obj{}
	dir := filepath.Join(s.Store.Data, "emojis")
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
			name, _ := filepath.Rel(dir, p)
			name = filepath.ToSlash(name)
			label := strings.TrimSuffix(name, path.Ext(name))
			items = append(items, obj{"unicode": name, "description": label, "description_zh_cn": label, "description_ja_jp": label, "keywords": label})
		}
		return nil
	})
	return append([]any{obj{"id": "custom", "title": "Custom", "title_zh_cn": "自定义", "title_ja_jp": "Custom", "items": items}}, groups...), nil
}

var unsafeName = regexp.MustCompile(`[\x00-\x1f\\/:*?"<>|%#&'()\[\]{}\s]+`)

// assetName keeps a readable name and makes it unique, as SiYuan does.
func assetName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	ext := unsafeName.ReplaceAllString(strings.ToLower(path.Ext(name)), "")
	base := strings.Trim(unsafeName.ReplaceAllString(strings.TrimSuffix(name, path.Ext(name)), "-"), "-. ")
	if r := []rune(base); len(r) > 60 {
		base = string(r[:60])
	}
	if base == "" {
		base = "file"
	}
	return base + "-" + ast.NewNodeID() + ext
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	parts, err := r.MultipartReader()
	if err != nil {
		send(w, nil, err)
		return
	}
	errFiles, failedFiles, okFiles, okMap := []string{}, []obj{}, []obj{}, map[string]string{}
	for i := 0; ; {
		p, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			send(w, nil, fmt.Errorf("上传中断：%w", err))
			return
		}
		if p.FileName() == "" {
			continue
		}
		name := assetName(p.FileName())
		if err := store.WriteFrom(filepath.Join(s.Store.Data, "assets", name), p); err != nil {
			errFiles = append(errFiles, p.FileName())
			failedFiles = append(failedFiles, obj{"index": i, "name": p.FileName(), "error": err.Error()})
		} else {
			okMap[p.FileName()] = "assets/" + name
			okFiles = append(okFiles, obj{"index": i, "name": p.FileName(), "path": "assets/" + name})
		}
		i++
	}
	send(w, obj{"errFiles": errFiles, "failedFiles": failedFiles, "succFiles": okFiles, "succMap": okMap}, nil)
}

func (s *Server) importNotes(q struct {
	Path string `json:"path"`
}) (any, error) {
	src := strings.Trim(strings.TrimSpace(q.Path), `"`)
	if src == "" {
		return nil, errors.New("请填写思源工作空间文件夹或导出压缩包的位置")
	}
	known, err := s.Engine.Index.Known()
	if err != nil {
		return nil, err
	}
	var rep *store.ImportReport
	err = s.Engine.Lock(func() (err error) {
		rep, err = s.Store.Import(src)
		return
	})
	s.Engine.Reconcile(known)
	s.pushTree()
	if err == nil {
		if keys, n := store.Shortcuts(src); n > 0 {
			raw, _ := json.Marshal(keys)
			if _, err := s.storage(func(m map[string]json.RawMessage) { m["happy-note-keymap"] = raw }); err == nil {
				rep.Shortcuts = n
			}
		}
	}
	return rep, err
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.2f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.2f KB", float64(n)/(1<<10))
	}
	return fmt.Sprint(n, " B")
}

var assetID = regexp.MustCompile(`-\d{14}-[0-9a-z]{7}(\.[^.]*)?$`)

// searchAssets lists attachments whose name contains every word, newest first.
func (s *Server) searchAssets(key string, exts []string) []obj {
	type hit struct {
		path string
		mod  int64
	}
	var hits []hit
	words := strings.Fields(strings.ToLower(key))
	base := filepath.Join(s.Store.Data, "assets")
	filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".sya") {
			return nil
		}
		name := strings.ToLower(d.Name())
		for _, w := range words {
			if !strings.Contains(name, w) {
				return nil
			}
		}
		ok := len(exts) == 0
		for _, e := range exts {
			ok = ok || strings.HasSuffix(name, strings.ToLower(e))
		}
		if info, err := d.Info(); ok && err == nil {
			rel, _ := filepath.Rel(s.Store.Data, p)
			hits = append(hits, hit{filepath.ToSlash(rel), info.ModTime().UnixMilli()})
		}
		return nil
	})
	sort.Slice(hits, func(i, j int) bool { return hits[i].mod > hits[j].mod })
	out := []obj{}
	for _, h := range hits[:min(len(hits), 128)] {
		name := path.Base(h.path)
		out = append(out, obj{"hName": html.EscapeString(assetID.ReplaceAllString(name, "$1")), "path": h.path, "updated": h.mod})
	}
	return out
}
