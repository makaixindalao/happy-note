package access

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAccount(t *testing.T) {
	root := t.TempDir()
	a := open(t, root)
	for _, user := range []string{"", "  ", "a\nb", strings.Repeat("x", 65)} {
		if a.SetAccount(user, "correct horse") == nil {
			t.Errorf("user name %q accepted", user)
		}
	}
	if err := a.SetAccount(" 小明 ", "correct horse"); err != nil {
		t.Fatal(err)
	}
	if a.User() != "小明" {
		t.Errorf("user name saved as %q", a.User())
	}
	a.expect(t, "wrong user", 401, try{path: "/login", body: `{"user":"小红","password":"correct horse"}`})
	a.expect(t, "no user", 401, try{path: "/login", body: `{"password":"correct horse"}`})
	a.expect(t, "right user", 204, try{path: "/login", body: `{"user":"小明 ","password":"correct horse"}`})

	// An older version saved a password only. It keeps working until the
	// account is set again.
	raw, err := json.Marshal(saved{Password: hash("correct horse"), Logins: map[string]time.Time{}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(File(root), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	b := open(t, root)
	b.expect(t, "password only", 204, try{path: "/login", body: `{"user":"","password":"correct horse"}`})
	b.expect(t, "wrong password only", 401, try{path: "/login", body: `{"user":"","password":"correct horsf"}`})
}

// hub stands in for the sync data.
type hub struct{ err error }

func (h *hub) Key() ([]byte, error) { return []byte("0123456789abcdef0123456789abcdef"), h.err }
func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("sync data at " + r.URL.Path))
}

func TestHub(t *testing.T) {
	root := t.TempDir()
	a := open(t, root)
	if err := a.SetAccount("me", "correct horse"); err != nil {
		t.Fatal(err)
	}
	login := `{"user":"me","password":"correct horse"}`
	got := a.expect(t, "a computer that keeps no sync data", 409, try{path: "/hub/login", body: login})
	if got.Header.Get(hubHeader) != hubValue {
		t.Error("answers about sync data must say where they come from")
	}
	h := &hub{}
	a.Hub = h
	a.expect(t, "wrong password", 401, try{path: "/hub/login", body: `{"user":"me","password":"guess"}`})
	a.expect(t, "wrong user", 401, try{path: "/hub/login", body: `{"user":"you","password":"correct horse"}`})
	got = a.expect(t, "device login", 200, try{path: "/hub/login", body: login})
	var device struct {
		Token string `json:"token"`
		Key   []byte `json:"key"`
	}
	if err := json.NewDecoder(got.Body).Decode(&device); err != nil || device.Token == "" || string(device.Key) != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("device login gave %+v, %v", device, err)
	}
	if len(got.Cookies()) != 0 {
		t.Error("a device got a cookie")
	}
	bearer := map[string]string{"Authorization": "Bearer " + device.Token}
	got = a.expect(t, "sync data", 200, try{method: "GET", path: "/hub/o/refs/latest", host: "notes.example", header: bearer})
	if body, _ := io.ReadAll(got.Body); string(body) != "sync data at /hub/o/refs/latest" {
		t.Errorf("sync data: %q", body)
	}
	a.expect(t, "no token", 401, try{method: "GET", path: "/hub/o/refs/latest"})
	a.expect(t, "wrong token", 401, try{method: "GET", path: "/hub/o/refs/latest", header: map[string]string{"Authorization": "Bearer " + device.Token[1:]}})
	a.expect(t, "token as a cookie of the notes", 200, try{path: "/api/x", host: "notes.example", cookie: device.Token})
	a.expect(t, "window key as a token", 401, try{method: "GET", path: "/hub/o/refs/latest", header: map[string]string{"Authorization": "Bearer " + a.Key()}})

	// A browser that logged in gets no sync data with its cookie alone.
	browser := a.enterWith(t, "correct horse")
	a.expect(t, "browser cookie", 401, try{method: "GET", path: "/hub/o/refs/latest", cookie: browser})

	h.err = errors.New("syncs elsewhere now")
	got = a.expect(t, "a server that stopped keeping sync data", 409, try{method: "GET", path: "/hub/o/refs/latest", header: bearer})
	if body, _ := io.ReadAll(got.Body); !strings.Contains(string(body), "syncs elsewhere now") {
		t.Errorf("the device is not told why: %q", body)
	}
	a.expect(t, "login while it keeps none", 409, try{path: "/hub/login", body: login})
	h.err = nil

	// A new account ends the logins of devices too.
	time.Sleep(20 * time.Millisecond)
	if err := open(t, root).SetAccount("me", "battery staple"); err != nil {
		t.Fatal(err)
	}
	a.expect(t, "token from before", 401, try{method: "GET", path: "/hub/o/refs/latest", header: bearer})
}

type try struct {
	method, path, host, body, cookie string
	header                           map[string]string
}

func (a *Access) ask(t *testing.T, q try) *http.Response {
	t.Helper()
	if q.method == "" {
		q.method = "POST"
	}
	if q.host == "" {
		q.host = "127.0.0.1:6810"
	}
	r := httptest.NewRequest(q.method, q.path, strings.NewReader(q.body))
	r.Host = q.host
	for k, v := range q.header {
		r.Header.Set(k, v)
	}
	if q.cookie != "" {
		r.AddCookie(&http.Cookie{Name: a.cookie, Value: q.cookie})
	}
	w := httptest.NewRecorder()
	a.Guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("notes")) })).ServeHTTP(w, r)
	return w.Result()
}

func (a *Access) expect(t *testing.T, what string, want int, q try) *http.Response {
	t.Helper()
	got := a.ask(t, q)
	if got.StatusCode != want {
		t.Errorf("%s: HTTP %d, want %d", what, got.StatusCode, want)
	}
	return got
}

func open(t *testing.T, root string) *Access {
	t.Helper()
	a, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *Access) enterWith(t *testing.T, password string) string {
	t.Helper()
	got := a.expect(t, "login", http.StatusNoContent, try{path: "/login", body: `{"user":"me","password":"` + password + `"}`})
	for _, c := range got.Cookies() {
		if c.Name == a.cookie && c.HttpOnly && c.SameSite == http.SameSiteLaxMode {
			return c.Value
		}
	}
	t.Fatal("login gave no safe cookie")
	return ""
}

func TestNoPassword(t *testing.T) {
	a := open(t, t.TempDir())
	a.expect(t, "this computer", 200, try{path: "/api/x"})
	a.expect(t, "localhost", 200, try{path: "/api/x", host: "localhost:6810"})
	a.expect(t, "name pointed at this computer", 401, try{path: "/api/x", host: "evil.example:6810"})
	a.expect(t, "other site", 403, try{path: "/api/x", header: map[string]string{"Origin": "https://evil.example"}})
	a.expect(t, "other site without origin", 403, try{path: "/api/x", header: map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors"}})
	a.expect(t, "login without a password set", 403, try{path: "/login", body: `{"user":"me","password":""}`})

	a.Window = true
	a.expect(t, "other program beside the window", 401, try{path: "/api/x"})
	a.expect(t, "the window", 200, try{path: "/api/x", cookie: a.Key()})
	a.expect(t, "wrong key", 401, try{path: "/api/x", cookie: a.Key()[1:]})
	if got := a.ask(t, try{method: "GET", path: "/enter?key=" + a.Key()}); len(got.Cookies()) != 1 || got.Cookies()[0].Value != a.Key() {
		t.Error("the window cannot enter")
	}
	if got := a.ask(t, try{method: "GET", path: "/enter?key=x"}); len(got.Cookies()) != 0 {
		t.Error("a wrong key got a cookie")
	}
}

func TestPassword(t *testing.T) {
	root := t.TempDir()
	a := open(t, root)
	if a.SetAccount("me", "short") == nil {
		t.Error("short password accepted")
	}
	if err := a.SetAccount("me", "correct horse"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(File(root)); strings.Contains(string(raw), "correct horse") {
		t.Error("password saved as text")
	}
	a.expect(t, "no login", 401, try{path: "/api/x"})
	if got := a.ask(t, try{method: "GET", path: "/"}); got.StatusCode != 401 || !strings.HasPrefix(got.Header.Get("Content-Type"), "text/html") {
		t.Error("no login page")
	}
	a.expect(t, "wrong password", 401, try{path: "/login", body: `{"user":"me","password":"correct horsf"}`})
	first := a.enterWith(t, "correct horse")
	a.expect(t, "after login, from anywhere", 200, try{path: "/api/x", host: "notes.example", cookie: first})

	// A login outlives a restart, and is not kept in a usable form.
	if raw, _ := os.ReadFile(File(root)); strings.Contains(string(raw), first) {
		t.Error("cookie saved as it is")
	}
	b := open(t, root)
	b.expect(t, "after a restart", 200, try{path: "/api/x", cookie: first})
	b.expect(t, "key of an earlier run", 401, try{path: "/api/x", cookie: a.Key()})

	second := b.enterWith(t, "correct horse")
	b.expect(t, "logout", 204, try{path: "/logout", cookie: second})
	b.expect(t, "after logout", 401, try{path: "/api/x", cookie: second})
	b.expect(t, "other login after logout", 200, try{path: "/api/x", cookie: first})

	// The password is changed by another process while this one runs.
	ended := make(chan bool, 1)
	b.Changed = func() { ended <- true }
	time.Sleep(20 * time.Millisecond)
	if err := open(t, root).SetAccount("me", "battery staple"); err != nil {
		t.Fatal(err)
	}
	b.expect(t, "login from before the change", 401, try{path: "/api/x", cookie: first})
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Error("open connections were not ended")
	}
	b.expect(t, "old password", 401, try{path: "/login", body: `{"user":"me","password":"correct horse"}`})
	b.enterWith(t, "battery staple")
}

func TestExpired(t *testing.T) {
	a := open(t, t.TempDir())
	if err := a.SetAccount("me", "correct horse"); err != nil {
		t.Fatal(err)
	}
	c := a.enterWith(t, "correct horse")
	a.saved.Logins[loginID(c)] = time.Now().Add(2 * time.Hour)
	a.expect(t, "near the end", 200, try{path: "/api/x", cookie: c})
	if left := time.Until(a.saved.Logins[loginID(c)]); left < lifetime-time.Minute {
		t.Errorf("use did not extend the login: %v left", left)
	}
	a.saved.Logins[loginID(c)] = time.Now().Add(-time.Second)
	a.expect(t, "past the end", 401, try{path: "/api/x", cookie: c})
}

func TestGuessing(t *testing.T) {
	a := open(t, t.TempDir())
	if err := a.SetAccount("me", "correct horse"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		a.expect(t, "guess", 401, try{path: "/login", body: `{"user":"me","password":"guess"}`})
	}
	a.expect(t, "too many", 429, try{path: "/login", body: `{"user":"me","password":"correct horse"}`})
	for _, t := range a.tries {
		t.at = t.at.Add(-11 * time.Second)
	}
	a.enterWith(t, "correct horse")
}

func TestVisitor(t *testing.T) {
	for _, c := range []struct{ remote, forwarded, want string }{
		{"127.0.0.1:5000", "", "127.0.0.1"},
		{"127.0.0.1:5000", "203.0.113.9", "203.0.113.9"},
		{"[::1]:5000", "198.51.100.7, 203.0.113.9", "203.0.113.9"}, // the first is made up
		{"127.0.0.1:5000", "nonsense", "127.0.0.1"},
		{"203.0.113.9:5000", "198.51.100.7", "203.0.113.9"}, // not our proxy
		{"127.0.0.1:5000", "2001:db8:1:2:aaaa::1", "2001:db8:1:2::"},
		{"127.0.0.1:5000", "2001:db8:1:2:bbbb::9", "2001:db8:1:2::"},
	} {
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := visitor(r); got != c.want {
			t.Errorf("%s for %q: %s, want %s", c.remote, c.forwarded, got, c.want)
		}
	}
}

func TestGuessingThroughProxy(t *testing.T) {
	a := open(t, t.TempDir())
	if err := a.SetAccount("me", "correct horse"); err != nil {
		t.Fatal(err)
	}
	login := func(from, password string) int {
		r := httptest.NewRequest("POST", "/login", strings.NewReader(`{"user":"me","password":"`+password+`"}`))
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("X-Forwarded-For", from)
		w := httptest.NewRecorder()
		a.Guard(http.NotFoundHandler()).ServeHTTP(w, r)
		return w.Code
	}
	for range 10 {
		login("203.0.113.9", "guess")
	}
	if got := login("203.0.113.9", "correct horse"); got != 429 {
		t.Errorf("the guesser got HTTP %d", got)
	}
	if got := login("198.51.100.7", "correct horse"); got != 204 {
		t.Errorf("someone else is locked out: HTTP %d", got)
	}
}
