package syncer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/siyuan-note/dejavu/cloud"
	"github.com/siyuan-note/dejavu/entity"
)

// A Happy Note server keeps the sync data of the devices that log in with its
// account. Its own notes take part like those of any other device, but reach
// the data directly; the devices reach it over HTTP.

// space holds sync data under the names dejavu gives it.
type space interface {
	// get returns an object and its version. same tells that the version is
	// known, and then data may be missing.
	get(ctx context.Context, key, known string) (data []byte, version string, same bool, err error)
	put(ctx context.Context, key string, body io.Reader, size int64, w write) (int64, error)
	remove(ctx context.Context, key string) error
	// missing returns the chunks that are not there yet.
	missing(ctx context.Context, ids []string) ([]string, error)
	// list returns the size of each object under prefix, named from there.
	list(ctx context.Context, prefix string) (map[string]int64, error)
}

// write says what a put may replace.
type write struct {
	keep   bool   // an object that is there stays: objects are named by their content
	match  string // only the version that was read
	absent bool   // only where there is nothing yet
}

var errBadKey = errors.New("invalid object name")

const maxObject = 256 << 20 // dejavu cuts files into chunks of at most 8 MB; indexes grow with the notes

// version names the content of an object. The same content is the same
// version: that is all a conditional write needs to know.
func version(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// Hub keeps the sync data in a folder of this computer.
type Hub struct {
	dir string // holds repo, the data, and tmp, uploads on their way
	// refs is held while anything but a chunk is written, so that a
	// conditional write sees what it replaces.
	refs sync.Mutex
	key  func() ([]byte, error)
	mux  *http.ServeMux
}

func newHub(dir string, key func() ([]byte, error)) (*Hub, error) {
	h := &Hub{dir: dir, key: key, mux: http.NewServeMux()}
	if err := os.MkdirAll(filepath.Join(dir, "tmp"), 0o755); err != nil {
		return nil, err
	}
	h.removeLeftovers()
	h.mux.HandleFunc("GET /hub/o/{key...}", h.serveGet)
	h.mux.HandleFunc("PUT /hub/o/{key...}", h.servePut)
	h.mux.HandleFunc("DELETE /hub/o/{key...}", h.serveDelete)
	h.mux.HandleFunc("POST /hub/missing", h.serveMissing)
	h.mux.HandleFunc("GET /hub/list", h.serveList)
	return h, nil
}

// Key is what the sync data is encrypted with. Devices get it when they log in.
func (h *Hub) Key() ([]byte, error) { return h.key() }

// ServeHTTP answers devices. They have logged in already.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// removeLeftovers deletes uploads that broke off more than a day ago.
func (h *Hub) removeLeftovers() {
	tmp := filepath.Join(h.dir, "tmp")
	list, _ := os.ReadDir(tmp)
	for _, f := range list {
		if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(tmp, f.Name()))
		}
	}
}

// file is where an object is kept. Names come from other computers.
func (h *Hub) file(key string) (string, error) {
	name := filepath.FromSlash(key)
	if key == "" || path.Clean(key) != key || strings.ContainsAny(key, `\:`) || !filepath.IsLocal(name) {
		return "", fmt.Errorf("%w: %q", errBadKey, key)
	}
	return filepath.Join(h.dir, "repo", name), nil
}

// patiently retries what Windows refuses while another request reads the file.
func patiently(f func() error) (err error) {
	for wait := time.Millisecond; ; wait *= 2 {
		if err = f(); err == nil || !os.IsPermission(err) || wait > time.Second {
			return err
		}
		time.Sleep(wait)
	}
}

func (h *Hub) get(_ context.Context, key, known string) ([]byte, string, bool, error) {
	file, err := h.file(key)
	if err != nil {
		return nil, "", false, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", false, cloud.ErrCloudObjectNotFound
	}
	if err != nil {
		return nil, "", false, err
	}
	v := version(data)
	return data, v, v == known, nil
}

func (h *Hub) put(_ context.Context, key string, body io.Reader, _ int64, w write) (int64, error) {
	file, err := h.file(key)
	if err != nil {
		return 0, err
	}
	if w.keep {
		if info, err := os.Stat(file); err == nil && info.Size() > 0 {
			return 0, nil
		}
	}
	// Written beside the target first: a broken upload must not leave half an
	// object under its name. The folder is outside repo, so a listing never
	// shows unfinished uploads.
	tmp, err := os.CreateTemp(filepath.Join(h.dir, "tmp"), "up-")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name()) // still there only when it was not moved
	n, err := io.Copy(tmp, body)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return 0, err
	}
	if !strings.HasPrefix(key, "objects/") {
		h.refs.Lock()
		defer h.refs.Unlock()
	}
	if w.match != "" || w.absent {
		data, err := os.ReadFile(file)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if w.match != "" {
				return 0, cloud.ErrCloudObjectChanged
			}
		case err != nil:
			return 0, err
		case w.absent || version(data) != w.match:
			return 0, cloud.ErrCloudObjectChanged
		}
	}
	if err = os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return 0, err
	}
	return n, patiently(func() error { return os.Rename(tmp.Name(), file) })
}

func (h *Hub) remove(_ context.Context, key string) error {
	file, err := h.file(key)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(key, "objects/") {
		h.refs.Lock()
		defer h.refs.Unlock()
	}
	err = patiently(func() error { return os.Remove(file) })
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (h *Hub) missing(ctx context.Context, ids []string) ([]string, error) {
	out := []string{}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(id) < 3 {
			return nil, fmt.Errorf("%w: %q", errBadKey, id)
		}
		file, err := h.file(path.Join("objects", id[:2], id[2:]))
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err != nil || info.Size() == 0 {
			out = append(out, id)
		}
	}
	return out, nil
}

func (h *Hub) list(ctx context.Context, prefix string) (map[string]int64, error) {
	out := map[string]int64{}
	root := filepath.Join(h.dir, "repo")
	if prefix = strings.Trim(prefix, "/"); prefix != "" {
		var err error
		if root, err = h.file(prefix); err != nil {
			return nil, err
		}
	}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if name == root && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = info.Size()
		return nil
	})
	return out, err
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, cloud.ErrCloudObjectNotFound):
		code = http.StatusNotFound
	case errors.Is(err, cloud.ErrCloudObjectChanged):
		code = http.StatusPreconditionFailed
	case errors.Is(err, errBadKey):
		code = http.StatusBadRequest
	}
	http.Error(w, err.Error(), code)
}

func (h *Hub) serveGet(w http.ResponseWriter, r *http.Request) {
	data, v, same, err := h.get(r.Context(), r.PathValue("key"), r.Header.Get("If-None-Match"))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("ETag", v)
	if same {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

func (h *Hub) servePut(w http.ResponseWriter, r *http.Request) {
	wr := write{keep: r.URL.Query().Get("keep") == "1", match: r.Header.Get("If-Match"), absent: r.Header.Get("If-None-Match") == "*"}
	n, err := h.put(r.Context(), r.PathValue("key"), http.MaxBytesReader(w, r.Body, maxObject), r.ContentLength, wr)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("X-Written", strconv.FormatInt(n, 10))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) serveDelete(w http.ResponseWriter, r *http.Request) {
	if err := h.remove(r.Context(), r.PathValue("key")); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) serveMissing(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&ids); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := h.missing(r.Context(), ids)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (h *Hub) serveList(w http.ResponseWriter, r *http.Request) {
	out, err := h.list(r.Context(), r.URL.Query().Get("prefix"))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// Answers from a Happy Note server carry this header, so that a page from
// some other server is never taken for sync data.
const (
	hubHeader = "X-Happy-Note"
	hubValue  = "hub"
)

var (
	errLoggedOut = errors.New("这台设备的登录已失效，请在设置 → 同步里重新输入密码")
	errNotHub    = errors.New("这个地址没有 Happy Note 同步服务。请检查服务器地址，并确认服务器是新版本、用 -serve 运行")
)

// noRedirect stops at a redirect: following one turns an upload into a GET.
func noRedirect(r *http.Request, _ []*http.Request) error {
	return fmt.Errorf("服务器把请求转到了 %s，请直接填写这个地址", r.URL.Scheme+"://"+r.URL.Host)
}

// remote reaches the sync data on a Happy Note server.
type remote struct {
	base, token string
	client      *http.Client
}

func newRemote(s Server, transport http.RoundTripper) *remote {
	return &remote{base: s.URL + "/hub/", token: s.Token,
		client: &http.Client{Transport: transport, Timeout: 10 * time.Minute, CheckRedirect: noRedirect}}
}

// object is the address of an object, below base.
func object(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "o/" + strings.Join(parts, "/")
}

func (c *remote) do(ctx context.Context, method, at string, body io.Reader, size int64, header http.Header) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, c.base+at, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		r.ContentLength = size
	}
	for k, v := range header {
		r.Header[k] = v
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	reply, err := c.client.Do(r)
	if err != nil {
		return nil, err
	}
	if reply.Header.Get(hubHeader) != hubValue {
		reply.Body.Close()
		return nil, errNotHub
	}
	if reply.StatusCode < 300 || reply.StatusCode == http.StatusNotModified {
		return reply, nil
	}
	defer reply.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(reply.Body, 1000))
	msg := strings.TrimSpace(string(text))
	switch reply.StatusCode {
	case http.StatusUnauthorized:
		return nil, errLoggedOut
	case http.StatusNotFound:
		return nil, cloud.ErrCloudObjectNotFound
	case http.StatusPreconditionFailed:
		return nil, cloud.ErrCloudObjectChanged
	case http.StatusTooManyRequests:
		return nil, cloud.ErrCloudTooManyRequests
	case http.StatusConflict: // the server keeps no sync data now, and says why
		return nil, errors.New(msg)
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return nil, fmt.Errorf("%w（HTTP %d）", cloud.ErrCloudServiceUnavailable, reply.StatusCode)
	}
	return nil, fmt.Errorf("服务器出错（HTTP %d）：%s", reply.StatusCode, msg)
}

func (c *remote) get(ctx context.Context, key, known string) ([]byte, string, bool, error) {
	h := http.Header{}
	if known != "" {
		h.Set("If-None-Match", known)
	}
	reply, err := c.do(ctx, http.MethodGet, object(key), nil, 0, h)
	if err != nil {
		return nil, "", false, err
	}
	defer reply.Body.Close()
	v := reply.Header.Get("ETag")
	if reply.StatusCode == http.StatusNotModified {
		return nil, v, true, nil
	}
	data, err := io.ReadAll(reply.Body)
	return data, v, false, err
}

func (c *remote) put(ctx context.Context, key string, body io.Reader, size int64, w write) (int64, error) {
	h := http.Header{}
	if w.match != "" {
		h.Set("If-Match", w.match)
	}
	if w.absent {
		h.Set("If-None-Match", "*")
	}
	at := object(key)
	if w.keep {
		at += "?keep=1"
	}
	reply, err := c.do(ctx, http.MethodPut, at, body, size, h)
	if err != nil {
		return 0, err
	}
	reply.Body.Close()
	n, _ := strconv.ParseInt(reply.Header.Get("X-Written"), 10, 64)
	return n, nil
}

func (c *remote) remove(ctx context.Context, key string) error {
	reply, err := c.do(ctx, http.MethodDelete, object(key), nil, 0, nil)
	if err == nil {
		reply.Body.Close()
	}
	return err
}

func (c *remote) missing(ctx context.Context, ids []string) ([]string, error) {
	body, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	reply, err := c.do(ctx, http.MethodPost, "missing", bytes.NewReader(body), int64(len(body)), http.Header{"Content-Type": {"application/json"}})
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	var out []string
	return out, json.NewDecoder(reply.Body).Decode(&out)
}

func (c *remote) list(ctx context.Context, prefix string) (map[string]int64, error) {
	reply, err := c.do(ctx, http.MethodGet, "list?prefix="+url.QueryEscape(prefix), nil, 0, nil)
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	out := map[string]int64{}
	return out, json.NewDecoder(reply.Body).Decode(&out)
}

// logIn asks a Happy Note server for a login of this device and for the key of
// its sync data.
func logIn(ctx context.Context, s Server, password string) (token string, key []byte, err error) {
	body, err := json.Marshal(map[string]string{"user": s.User, "password": password})
	if err != nil {
		return "", nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/hub/login", bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	reply, err := (&http.Client{Timeout: time.Minute, CheckRedirect: noRedirect}).Do(r)
	if err != nil {
		return "", nil, fmt.Errorf("连不上服务器：%w", err)
	}
	defer reply.Body.Close()
	if reply.Header.Get(hubHeader) != hubValue {
		return "", nil, errNotHub
	}
	if reply.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(reply.Body, 1000))
		return "", nil, errors.New(strings.TrimSpace(string(text)))
	}
	var out struct {
		Token string `json:"token"`
		Key   []byte `json:"key"`
	}
	if err = json.NewDecoder(io.LimitReader(reply.Body, 4096)).Decode(&out); err != nil || out.Token == "" || len(out.Key) != 32 {
		return "", nil, errors.New("服务器的回答不正确")
	}
	return out.Token, out.Key, nil
}

// hubCloud lets dejavu keep its data in a space.
type hubCloud struct {
	*cloud.BaseCloud
	space space
}

func (c *hubCloud) GetConcurrentReqs() int { return 8 }

// GetAvailableSize sets no limit; a full disk shows up as a failed upload.
func (c *hubCloud) GetAvailableSize() int64 { return 1 << 50 }

func (c *hubCloud) UploadObject(key string, overwrite bool) (int64, error) {
	f, err := os.Open(filepath.Join(c.Conf.RepoPath, filepath.FromSlash(key)))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return c.space.put(c.Context(), key, f, info.Size(), write{keep: !overwrite})
}

func (c *hubCloud) UploadBytes(key string, data []byte, overwrite bool) (int64, error) {
	return c.space.put(c.Context(), key, bytes.NewReader(data), int64(len(data)), write{keep: !overwrite})
}

func (c *hubCloud) DownloadObject(key string) ([]byte, error) {
	data, _, _, err := c.space.get(c.Context(), key, "")
	return data, err
}

// DownloadObjectIfChanged and UploadBytesIfUnchanged let two devices that
// sync at the same moment notice each other.
func (c *hubCloud) DownloadObjectIfChanged(key, known string) ([]byte, string, bool, error) {
	data, v, same, err := c.space.get(c.Context(), key, known)
	if same {
		data = nil
	}
	return data, v, same, err
}

func (c *hubCloud) UploadBytesIfUnchanged(key string, data []byte, v string, exists bool) (int64, error) {
	if exists && v == "" {
		return 0, cloud.ErrCloudConditionalWriteUnsupported
	}
	return c.space.put(c.Context(), key, bytes.NewReader(data), int64(len(data)), write{match: v, absent: !exists})
}

func (c *hubCloud) RemoveObject(key string) error { return c.space.remove(c.Context(), key) }

func (c *hubCloud) GetChunks(ids []string) ([]string, error) {
	return c.space.missing(c.Context(), ids)
}

func (c *hubCloud) ListObjects(prefix string) (map[string]*entity.ObjectInfo, error) {
	list, err := c.space.list(c.Context(), prefix)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*entity.ObjectInfo, len(list))
	for key, size := range list {
		out[key] = &entity.ObjectInfo{Path: key, Size: size}
	}
	return out, nil
}
