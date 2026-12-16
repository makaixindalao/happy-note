package syncer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/net/webdav"
)

// sshServer is a real SSH server with SFTP on a local folder.
type sshServer struct {
	conf   Config
	signer ssh.Signer
	allow  ssh.PublicKey
	cut    atomic.Int64 // bytes after which connections break; 0 means never
}

type cutConn struct {
	net.Conn
	left *atomic.Int64
}

func (c cutConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.left.Load() > 0 && c.left.Add(-int64(n)) <= 0 {
		c.left.Store(-1)
	}
	if c.left.Load() < 0 {
		c.Conn.Close()
		return 0, errors.New("cut")
	}
	return n, err
}

func newSSH(t *testing.T) *sshServer {
	t.Helper()
	dir := t.TempDir()
	s := &sshServer{}
	s.newKey(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(cutConn{c, &s.cut}, dir)
		}
	}()
	s.conf = Config{Kind: "sftp", SFTP: SFTP{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "me", Password: "secret", Dir: "notes"}}
	s.conf.SFTP.HostKey = s.fingerprint()
	return s
}

func (s *sshServer) newKey(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if s.signer, err = ssh.NewSignerFromKey(key); err != nil {
		t.Fatal(err)
	}
}

func (s *sshServer) fingerprint() string {
	return s.signer.PublicKey().Type() + " " + ssh.FingerprintSHA256(s.signer.PublicKey())
}

func (s *sshServer) serve(c net.Conn, dir string) {
	conf := &ssh.ServerConfig{PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if m.User() == "me" && string(p) == "secret" {
			return nil, nil
		}
		return nil, errors.New("no")
	}, PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if s.allow != nil && bytes.Equal(key.Marshal(), s.allow.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("no")
	}}
	conf.AddHostKey(s.signer)
	conn, chans, reqs, err := ssh.NewServerConn(c, conf)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range reqs {
				r.Reply(r.Type == "subsystem" && bytes.HasSuffix(r.Payload, []byte("sftp")), nil)
			}
		}()
		srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(filepath.ToSlash(dir)))
		if err != nil {
			return
		}
		go func() { srv.Serve(); ch.Close() }()
	}
}

func newWebDAV(t *testing.T) Config {
	h := &webdav.Handler{FileSystem: webdav.Dir(t.TempDir()), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "me" || p != "secret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return Config{Kind: "webdav", WebDAV: WebDAV{URL: srv.URL, User: "me", Password: "secret", Dir: "notes"}}
}

func newS3(t *testing.T) Config {
	backend := s3mem.New()
	if err := backend.CreateBucket("notes"); err != nil {
		t.Fatal(err)
	}
	fake := gofakes3.New(backend, gofakes3.WithLogger(gofakes3.DiscardLog())).Server()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=me/") {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `<?xml version="1.0"?><Error><Code>InvalidAccessKeyId</Code><Message>no</Message></Error>`)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return Config{Kind: "s3", S3: S3{Endpoint: srv.URL, Region: "us-east-1", Bucket: "notes", AccessKey: "me", SecretKey: "secret", PathStyle: true}}
}
