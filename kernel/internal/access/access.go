// Package access decides who may use the kernel: the app's own window, a
// browser that logged in with the account, or, when there is neither a window
// nor an account, programs on this computer. Devices that log in with the
// account may sync with the notes here.
package access

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/argon2"

	"happynote/kernel/internal/store"
)

const (
	lifetime = 30 * 24 * time.Hour // of a login, counted from its last use
	shortest = 8                   // characters in a password
)

//go:embed login.html
var loginPage []byte

// Hub keeps sync data for the devices that log in with the account.
type Hub interface {
	http.Handler
	// Key returns what the sync data is encrypted with, or why devices cannot
	// sync here.
	Key() ([]byte, error)
}

// Answers on the way to a Hub carry this header, so that devices can tell
// them from pages of other servers.
const hubHeader, hubValue = "X-Happy-Note", "hub"

const noHub = "这台电脑没有开启同步服务。服务器要用 -serve 运行"

var errChanged = errors.New("账号刚刚被修改，请重新登录")

type Access struct {
	// Window is set when the app shows its own window. Others then need to log in.
	Window bool
	// Changed runs when logins were ended.
	Changed func()
	// Hub is set when devices may sync with the notes here.
	Hub Hub

	file   string
	cookie string // its name
	key    string // lets the app's own window in, new at every start

	mu    sync.Mutex
	saved saved
	read  time.Time // modification time of the file when it was read
	tries map[string]*tries

	hashing sync.Mutex // one at a time: it takes memory
}

type saved struct {
	User     string               `json:"user,omitempty"` // empty when set by an older version, which asked for a password only
	Password string               `json:"password"`
	Logins   map[string]time.Time `json:"logins"` // hash of the cookie or device token: when it ends
}

// Cookie names the cookie of a notes folder. Browsers share cookies between the
// ports of a computer, so two folders need two names.
func Cookie(root string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return "happynote-" + hex.EncodeToString(sum[:4])
}

// File is where a notes folder keeps its password.
func File(root string) string { return filepath.Join(root, "conf", "access.json") }

func Open(root string) (*Access, error) {
	a := &Access{file: File(root), cookie: Cookie(root), key: token(), tries: map[string]*tries{}, Changed: func() {}}
	return a, a.load()
}

func token() string {
	raw := make([]byte, 32)
	rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// load reads the file again when it changed: the password may be set by another
// process while this one runs.
func (a *Access) load() error {
	st, err := os.Stat(a.file)
	if errors.Is(err, os.ErrNotExist) {
		a.saved, a.read = saved{Logins: map[string]time.Time{}}, time.Time{}
		return nil
	}
	if err != nil {
		return err
	}
	if st.ModTime().Equal(a.read) {
		return nil
	}
	raw, err := os.ReadFile(a.file)
	if err != nil {
		return err
	}
	next := saved{}
	if err = json.Unmarshal(raw, &next); err != nil {
		return fmt.Errorf("%s: %w", a.file, err)
	}
	if next.Logins == nil {
		next.Logins = map[string]time.Time{}
	}
	a.saved, a.read = next, st.ModTime()
	return nil
}

func (a *Access) save() error {
	now := time.Now()
	for id, end := range a.saved.Logins {
		if now.After(end) {
			delete(a.saved.Logins, id)
		}
	}
	raw, err := json.MarshalIndent(a.saved, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(a.file), 0o755); err != nil {
		return err
	}
	if err = store.WriteFile(a.file, raw); err != nil {
		return err
	}
	if st, err := os.Stat(a.file); err == nil {
		a.read = st.ModTime()
	}
	return nil
}

// SetAccount saves the user name and password, and ends every login.
func (a *Access) SetAccount(user, password string) error {
	user = strings.TrimSpace(user)
	if user == "" || len([]rune(user)) > 64 || strings.ContainsFunc(user, unicode.IsControl) {
		return errors.New("用户名不能为空，最多 64 个字符")
	}
	if len([]rune(password)) < shortest {
		return fmt.Errorf("密码至少要 %d 个字符", shortest)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.saved = saved{User: user, Password: hash(password), Logins: map[string]time.Time{}}
	return a.save()
}

// User is the name of the account, "" when there is none.
func (a *Access) User() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saved.User
}

func (a *Access) HasPassword() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saved.Password != ""
}

// Key lets a window in: open /enter?key=…
func (a *Access) Key() string { return a.key }

// Memory, passes and threads are part of the saved form, so they can change later.
func hash(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	const memory, passes = 19 * 1024, 2
	sum := argon2.IDKey([]byte(password), salt, passes, memory, 1, 32)
	return fmt.Sprintf("argon2id$%d$%d$%x$%x", memory, passes, salt, sum)
}

func matches(password, saved string) bool {
	var memory, passes uint32
	parts := strings.Split(saved, "$")
	if len(parts) != 5 || parts[0] != "argon2id" {
		return false
	}
	if _, err := fmt.Sscan(parts[1], &memory); err != nil {
		return false
	}
	if _, err := fmt.Sscan(parts[2], &passes); err != nil || passes == 0 {
		return false
	}
	salt, err1 := hex.DecodeString(parts[3])
	want, err2 := hex.DecodeString(parts[4])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, passes, memory, 1, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func loginID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func loopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// signedIn tells whether value is a login that has not ended, and makes it
// last longer. a.mu is held.
func (a *Access) signedIn(value string) (bool, error) {
	before := a.saved.Password
	if err := a.load(); err != nil {
		return false, err
	}
	if before != a.saved.Password {
		go a.Changed()
	}
	id := loginID(value)
	if end, found := a.saved.Logins[id]; found && time.Now().Before(end) {
		if time.Until(end) < lifetime-24*time.Hour { // at most one write a day
			a.saved.Logins[id] = time.Now().Add(lifetime)
			a.save()
		}
		return true, nil
	}
	return false, nil
}

// allowed reports whether a request may go on, and whether it uses a login that
// can be ended.
func (a *Access) allowed(r *http.Request) (ok, login bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c, err := r.Cookie(a.cookie); err == nil && c.Value != "" {
		if same(c.Value, a.key) {
			return true, false
		}
		ok, err := a.signedIn(c.Value)
		if err != nil {
			return false, false
		}
		if ok {
			return true, true
		}
	}
	// The Host check keeps out web pages whose name was pointed at this computer.
	return !a.Window && a.saved.Password == "" && loopback(r.Host), false
}

// Guard lets only allowed requests through to next.
func (a *Access) Guard(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /enter", a.enter)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("POST /hub/login", a.hubLogin)
	mux.HandleFunc("/hub/", a.hub)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if ok, login := a.allowed(r); ok {
			if login {
				w.Header().Set("X-Login", "1") // the page offers to log out
			}
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet && (r.URL.Path == "/" || r.Header.Get("Sec-Fetch-Mode") == "navigate") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write(loginPage)
			return
		}
		http.Error(w, "login needed", http.StatusUnauthorized)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		if strings.HasPrefix(r.URL.Path, "/hub/") {
			h.Set(hubHeader, hubValue)
		}
		// A page on another site must not be able to drive the kernel.
		if !sameOrigin(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" && r.Header.Get("Sec-Fetch-Mode") != "navigate" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

func (a *Access) set(w http.ResponseWriter, r *http.Request, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: a.cookie, Value: value, Path: "/", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	})
}

// enter is the first page of the app's own window.
func (a *Access) enter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if same(r.URL.Query().Get("key"), a.key) {
		a.set(w, r, a.key, 0)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// check reads a user name and password from the request, and answers when they
// are not right. It returns the saved password that matched.
func (a *Access) check(w http.ResponseWriter, r *http.Request) (want string, ok bool) {
	var q struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q); err != nil {
		http.Error(w, "请求不正确", http.StatusBadRequest)
		return "", false
	}
	from := visitor(r)
	a.mu.Lock()
	err := a.load()
	want, user, free := a.saved.Password, a.saved.User, a.try(from)
	a.mu.Unlock()
	switch {
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return "", false
	case want == "":
		http.Error(w, "还没有设置账号。请在运行笔记的电脑上用 -set-password 设置", http.StatusForbidden)
		return "", false
	case !free:
		http.Error(w, "尝试次数太多，请一分钟后再试", http.StatusTooManyRequests)
		return "", false
	}
	a.hashing.Lock()
	ok = matches(q.Password, want)
	a.hashing.Unlock()
	// The name is compared after the password, so a wrong name takes as long.
	if !ok || user != "" && !same(strings.TrimSpace(q.User), user) {
		http.Error(w, "用户名或密码不对", http.StatusUnauthorized)
		return "", false
	}
	a.mu.Lock()
	delete(a.tries, from)
	a.mu.Unlock()
	return want, true
}

// begin starts a login, unless the account changed while it was checked.
func (a *Access) begin(want string) (string, error) {
	value := token()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.saved.Password != want {
		return "", errChanged
	}
	a.saved.Logins[loginID(value)] = time.Now().Add(lifetime)
	return value, a.save()
}

func (a *Access) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	want, ok := a.check(w, r)
	if !ok {
		return
	}
	value, err := a.begin(want)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.set(w, r, value, int(lifetime/time.Second))
	w.WriteHeader(http.StatusNoContent)
}

// hubLogin lets a device in to sync. It gets a login of its own, which lasts as
// long as a browser's, and the key of the sync data.
func (a *Access) hubLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	want, ok := a.check(w, r)
	if !ok {
		return
	}
	if a.Hub == nil {
		http.Error(w, noHub, http.StatusConflict)
		return
	}
	key, err := a.Hub.Key()
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	value, err := a.begin(want)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Token string `json:"token"`
		Key   []byte `json:"key"`
	}{value, key})
}

// hub passes on what devices that logged in ask of the sync data.
func (a *Access) hub(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.Hub == nil {
		http.Error(w, noHub, http.StatusConflict)
		return
	}
	value, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	a.mu.Lock()
	ok, err := a.signedIn(value)
	a.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found || !ok {
		http.Error(w, "登录已失效，请重新登录", http.StatusUnauthorized)
		return
	}
	if _, err := a.Hub.Key(); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	a.Hub.ServeHTTP(w, r)
}

func (a *Access) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(a.cookie); err == nil {
		a.mu.Lock()
		if id := loginID(c.Value); !a.saved.Logins[id].IsZero() {
			delete(a.saved.Logins, id)
			a.save()
			go a.Changed()
		}
		a.mu.Unlock()
	}
	a.set(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// visitor names who tries to log in. Behind a proxy on this computer, that is
// the last address in its list: the one the proxy saw itself. Anything before it
// was sent by the visitor. IPv6 visitors have a whole /64 to pick addresses from.
func visitor(r *http.Request) string {
	from, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		from = r.RemoteAddr
	}
	ip := net.ParseIP(from)
	if ip != nil && ip.IsLoopback() {
		list := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if seen := net.ParseIP(strings.TrimSpace(list[len(list)-1])); seen != nil {
			ip = seen
		}
	}
	if ip == nil {
		return from
	}
	if ip.To4() == nil {
		ip = ip.Mask(net.CIDRMask(64, 128))
	}
	return ip.String()
}

// tries limits guessing: ten attempts at once, then one every ten seconds.
type tries struct {
	left float64
	at   time.Time
}

func (a *Access) try(from string) bool {
	const most, every = 10, 10 * time.Second
	now := time.Now()
	for who, t := range a.tries {
		if now.Sub(t.at) > most*every {
			delete(a.tries, who)
		}
	}
	t := a.tries[from]
	if t == nil {
		t = &tries{left: most, at: now}
		a.tries[from] = t
	}
	t.left = min(most, t.left+float64(now.Sub(t.at))/float64(every))
	t.at = now
	if t.left < 1 {
		return false
	}
	t.left--
	return true
}
