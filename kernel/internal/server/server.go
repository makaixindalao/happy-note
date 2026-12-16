// Package server offers the kernel to the editor over HTTP and WebSocket, using
// the subset of SiYuan's API that the trimmed editor calls.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/88250/lute/ast"

	"happynote/kernel/internal/store"
	"happynote/kernel/internal/syncer"
	"happynote/kernel/internal/tx"
)

type Server struct {
	Engine *tx.Engine
	Store  *store.Store
	Web    string // folder with the built user interface
	Sync   *syncer.Syncer
	Far    bool // pages may be on other computers, even when a tunnel makes them look local

	mux  *http.ServeMux
	hub  hub
	once once
	show atomic.Pointer[func()]
}

// Windows takes file types from the registry, where other programs change them.
func init() {
	for ext, kind := range map[string]string{
		".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".html": "text/html; charset=utf-8",
		".json": "application/json", ".svg": "image/svg+xml", ".wasm": "application/wasm", ".woff2": "font/woff2", ".woff": "font/woff",
	} {
		mime.AddExtensionType(ext, kind)
	}
}

func New(e *tx.Engine, web string) (*Server, error) {
	s := &Server{Engine: e, Store: e.Store, Web: web, mux: http.NewServeMux()}
	s.hub.clients = map[*client]bool{}
	s.mux.HandleFunc("GET /ws", s.socket)
	s.mux.HandleFunc("POST /show", s.showWindow)
	s.mux.HandleFunc("POST /upload", s.upload)
	s.mux.HandleFunc("GET /assets/", s.asset)
	s.mux.HandleFunc("GET /emojis/", s.emoji)
	s.mux.HandleFunc("GET /", s.static)
	s.mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "this app has no "+r.URL.Path, http.StatusNotFound)
	})
	s.blockRoutes()
	s.treeRoutes()
	s.miscRoutes()
	return s, s.syncRoutes()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.once.serve(w, r, s.mux) }

// OnShow sets what a second start of the app does to the window of this one;
// nil when there is no window.
func (s *Server) OnShow(f func()) { s.show.Store(&f) }

func (s *Server) showWindow(w http.ResponseWriter, r *http.Request) {
	if f := s.show.Load(); f != nil && *f != nil {
		(*f)()
		return
	}
	w.WriteHeader(http.StatusGone)
}

// Disconnect ends every open connection; pages that may still be here return.
func (s *Server) Disconnect() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	for c := range s.hub.clients {
		c.stop()
	}
}

type reply struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data"`
}

// failure is an error with the code the editor expects.
type failure struct {
	code int
	msg  string
}

func (f failure) Error() string { return f.msg }

// api registers a JSON endpoint.
func api[T any](s *Server, path string, f func(T) (any, error)) {
	s.mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
		var q T
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&q)
		var data any
		if err == nil || errors.Is(err, io.EOF) { // some calls send no body
			data, err = f(q)
		} else {
			err = fmt.Errorf("request: %w", err)
		}
		if s.far(r) && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			z := &zipped{ResponseWriter: w}
			defer z.Close()
			w = z
		}
		send(w, data, err)
	})
}

func send(w http.ResponseWriter, data any, err error) {
	out := reply{Data: data}
	if err != nil {
		out = reply{Code: -1, Msg: err.Error(), Data: data}
		if f := (failure{}); errors.As(err, &f) {
			out.Code = f.code
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(out)
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache") // revalidate, so updates show at once
	}
	if !s.packed(w, r) {
		http.FileServer(http.Dir(s.Web)).ServeHTTP(w, r)
	}
}

// far tells whether an answer travels over a network. On one computer,
// compressing takes longer than it saves.
func (s *Server) far(r *http.Request) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return s.Far || ip == nil || !ip.IsLoopback() || r.Header.Get("X-Forwarded-For") != ""
}

// packed sends the compressed copy of a file to other computers.
func (s *Server) packed(w http.ResponseWriter, r *http.Request) bool {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	kind := mime.TypeByExtension(path.Ext(name))
	if !s.far(r) || kind == "" || !filepath.IsLocal(filepath.FromSlash(name)) || !strings.Contains(r.Header.Get("Accept-Encoding"), "br") {
		return false
	}
	f, err := os.Open(filepath.Join(s.Web, filepath.FromSlash(name)+".br"))
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Encoding", "br")
	h.Set("Vary", "Accept-Encoding")
	http.ServeContent(w, r, "", st.ModTime(), f)
	return true
}

// asset serves attachments. Documents inside the folder of a notebook may keep
// their own assets, so those are tried when the shared folder has no match.
func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	if file := s.assetFile(strings.TrimPrefix(r.URL.Path, "/")); file != "" {
		serveFile(w, r, file)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) assetFile(link string) string { return AssetFile(s.Store.Data, link) }

// AssetFile finds an attachment by its path in a note, such as assets/a.png.
func AssetFile(data, link string) string {
	name := filepath.FromSlash(link)
	if !filepath.IsLocal(name) || !strings.HasPrefix(link, "assets/") {
		return ""
	}
	isFile := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && st.Mode().IsRegular()
	}
	if p := filepath.Join(data, name); isFile(p) {
		return p
	}
	// SiYuan also accepts assets folders inside notebooks, at any depth.
	found := ""
	boxes, _ := os.ReadDir(data)
	for _, b := range boxes {
		if !b.IsDir() || !ast.IsNodeIDPattern(b.Name()) {
			continue
		}
		filepath.WalkDir(filepath.Join(data, b.Name()), func(p string, d os.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if d.Name() == "assets" {
				if f := filepath.Join(filepath.Dir(p), name); isFile(f) {
					found = f
					return filepath.SkipAll
				}
				return filepath.SkipDir
			}
			return nil
		})
		if found != "" {
			break
		}
	}
	return found
}

func (s *Server) emoji(w http.ResponseWriter, r *http.Request) {
	name := filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/emojis/"))
	if !filepath.IsLocal(name) {
		http.NotFound(w, r)
		return
	}
	serveFile(w, r, filepath.Join(s.Store.Data, "emojis", name))
}

// serveFile sends a file from the notes. Such files are not part of the app, so
// any script in them runs without access to it.
func serveFile(w http.ResponseWriter, r *http.Request, file string) {
	w.Header().Set("Content-Security-Policy", "sandbox; script-src 'none'")
	if strings.EqualFold(filepath.Ext(file), ".pdf") {
		w.Header().Del("Content-Security-Policy") // the browser's PDF viewer refuses to run sandboxed
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, file)
}
