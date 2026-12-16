// Package syncer keeps the notes folder in step with a remote store, through
// SiYuan's sync library. Everything sent is encrypted with the sync password.
package syncer

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/siyuan-note/encryption"

	"happynote/kernel/internal/store"
)

type S3 struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey,omitempty"`
	PathStyle bool   `json:"pathStyle"`
}

type WebDAV struct {
	URL      string `json:"url"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	Dir      string `json:"dir"`
}

type SFTP struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Password    string `json:"password,omitempty"`
	KeyFile     string `json:"keyFile"`
	KeyPassword string `json:"keyPassword,omitempty"`
	Dir         string `json:"dir"`
	HostKey     string `json:"hostKey"` // "<type> <fingerprint>" the user agreed to
}

// Server is a Happy Note server that this device logged in to.
type Server struct {
	URL   string `json:"url"`
	User  string `json:"user"`
	Token string `json:"token,omitempty"` // the login of this device
	Key   []byte `json:"key,omitempty"`   // of the sync data, from the server
}

// Host is this computer keeping the sync data of the devices that log in.
type Host struct {
	Key []byte `json:"key,omitempty"` // devices get it when they log in
}

// Config lives in <notes>/conf, which is never synced.
type Config struct {
	Kind   string `json:"kind"` // "", "s3", "webdav", "sftp", "server" or "host"
	Auto   bool   `json:"auto"`
	Key    []byte `json:"key,omitempty"` // derived from the sync password
	Device string `json:"device"`
	S3     S3     `json:"s3"`
	WebDAV WebDAV `json:"webdav"`
	SFTP   SFTP   `json:"sftp"`
	Server Server `json:"server"`
	Host   Host   `json:"host"`
}

// key encrypts what is synced. Each kind keeps its own, so that switching
// never takes one to a place where the other devices use another.
func (c Config) key() []byte {
	switch c.Kind {
	case "server":
		return c.Server.Key
	case "host":
		return c.Host.Key
	}
	return c.Key
}

func loadConfig(file string) (c Config, err error) {
	c.Auto = true
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &c)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if c.Device == "" {
		id := make([]byte, 16)
		rand.Read(id)
		c.Device = hex.EncodeToString(id)
	}
	return
}

func (c Config) save(file string) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = store.WriteFile(file, raw); err != nil {
		return err
	}
	return os.Chmod(file, 0o600)
}

// secrets returns every field that is never sent back to the page.
func (c *Config) secrets() map[string]*string {
	return map[string]*string{"s3": &c.S3.SecretKey, "webdav": &c.WebDAV.Password, "sftp": &c.SFTP.Password, "sftpKey": &c.SFTP.KeyPassword,
		"server": &c.Server.Token}
}

// View is the configuration as the page may see it.
type View struct {
	Config
	Has map[string]bool `json:"has"` // secrets that are set
}

func (c Config) view() View {
	v := View{Config: c, Has: map[string]bool{"key": len(c.Key) > 0}}
	for name, p := range v.Config.secrets() {
		v.Has[name] = *p != ""
		*p = ""
	}
	v.Key, v.Server.Key, v.Host.Key = nil, nil, nil
	return v
}

// account names where a secret is used. A saved secret only goes back there.
func (c Config) account(name string) string {
	switch name {
	case "s3":
		return c.S3.Endpoint + "\n" + c.S3.AccessKey
	case "webdav":
		return c.WebDAV.URL + "\n" + c.WebDAV.User
	case "sftpKey":
		return c.SFTP.KeyFile
	case "server":
		return c.Server.URL + "\n" + c.Server.User
	}
	return fmt.Sprintf("%s\n%d\n%s", c.SFTP.Host, c.SFTP.Port, c.SFTP.User)
}

// logInFunc asks a Happy Note server for a login and the key of its sync data.
type logInFunc func(s Server, password string) (token string, key []byte, err error)

// update takes new settings from the page. Empty secrets keep the saved ones.
// password is the sync password, or for a Happy Note server the password of
// the account; "" keeps what was saved.
func (c Config) update(n Config, password string, logIn logInFunc) (Config, error) {
	n.Key, n.Device, n.SFTP.HostKey, n.Server.Key, n.Host = c.Key, c.Device, c.SFTP.HostKey, nil, c.Host
	if err := n.normalize(); err != nil {
		return c, err
	}
	old := c.secrets()
	for name, p := range n.secrets() {
		if *p != "" || *old[name] == "" {
			continue
		}
		if c.account(name) == n.account(name) {
			*p = *old[name]
		} else if strings.HasPrefix(name, n.Kind) && name != "sftpKey" && (name != "sftp" || n.SFTP.KeyFile == "") && (name != "server" || password == "") {
			return c, errors.New("地址或账号变了，请重新填写密码")
		}
	}
	if c.SFTP.Host != n.SFTP.Host || c.SFTP.Port != n.SFTP.Port {
		n.SFTP.HostKey = ""
	}
	if n.Server.Token != "" && n.Server.Token == c.Server.Token {
		n.Server.Key = c.Server.Key
	}
	switch {
	case n.Kind == "server" && password != "":
		token, key, err := logIn(n.Server, password)
		if err != nil {
			return c, err
		}
		n.Server.Token, n.Server.Key = token, key
	case n.Kind == "server":
		if n.Server.Token == "" {
			return c, errors.New("请输入密码登录")
		}
	case n.Kind == "host":
		n.Auto = true // the notes here reach the devices only by syncing
		if len(n.Host.Key) == 0 {
			n.Host.Key = make([]byte, 32)
			rand.Read(n.Host.Key)
		}
	case password != "":
		key, err := deriveKey(password)
		if err != nil {
			return c, err
		}
		n.Key = key
	}
	if n.Kind != "" && len(n.key()) == 0 {
		return c, errors.New("请设置同步密码，笔记会用它加密后再上传")
	}
	return n, nil
}

// deriveKey matches SiYuan, which also accepts the key itself in base64.
func deriveKey(password string) ([]byte, error) {
	password = strings.TrimSpace(password)
	if raw, err := base64.StdEncoding.DecodeString(password); err == nil && len(raw) == 32 {
		return raw, nil
	}
	if len([]rune(password)) < 6 {
		return nil, errors.New("同步密码至少 6 个字符")
	}
	return encryption.KDF(password, fmt.Sprintf("%x", sha256.Sum256([]byte(password)))[:16])
}

func (c *Config) normalize() error {
	for _, p := range []*string{&c.S3.Endpoint, &c.S3.Region, &c.S3.Bucket, &c.S3.AccessKey, &c.S3.SecretKey,
		&c.WebDAV.URL, &c.WebDAV.User, &c.WebDAV.Dir, &c.SFTP.Host, &c.SFTP.User, &c.SFTP.KeyFile, &c.SFTP.Dir} {
		*p = strings.TrimSpace(*p)
	}
	c.Server.URL, c.Server.User = strings.TrimSpace(c.Server.URL), strings.TrimSpace(c.Server.User)
	switch c.Kind {
	case "", "host":
		return nil
	case "server":
		if c.Server.User == "" {
			return errors.New("请填写用户名")
		}
		c.Server.URL = strings.TrimRight(c.Server.URL, "/")
		return webAddress(&c.Server.URL)
	case "s3":
		if c.S3.Bucket == "" || c.S3.AccessKey == "" {
			return errors.New("请填写存储桶和 Access Key")
		}
		if c.S3.Region == "" {
			c.S3.Region = "us-east-1"
		}
		return webAddress(&c.S3.Endpoint)
	case "webdav":
		c.WebDAV.Dir = cleanDir(c.WebDAV.Dir)
		return webAddress(&c.WebDAV.URL)
	case "sftp":
		if c.SFTP.Host == "" || c.SFTP.User == "" {
			return errors.New("请填写服务器地址和用户名")
		}
		if c.SFTP.Port == 0 {
			c.SFTP.Port = 22
		}
		if c.SFTP.Port < 1 || c.SFTP.Port > 65535 {
			return errors.New("端口不正确")
		}
		c.SFTP.Dir = strings.TrimPrefix(c.SFTP.Dir, "~/") // paths start in the home folder anyway
		abs := strings.HasPrefix(c.SFTP.Dir, "/")
		if c.SFTP.Dir = cleanDir(c.SFTP.Dir); abs {
			c.SFTP.Dir = "/" + c.SFTP.Dir
		}
		return nil
	}
	return errors.New("不支持的同步方式")
}

// cleanDir never returns an empty path: the remote folder belongs to this app.
func cleanDir(dir string) string {
	if dir = strings.TrimPrefix(path.Clean("/"+dir), "/"); dir == "" {
		return "happy-note"
	}
	return dir
}

func webAddress(s *string) error {
	if *s == "" {
		return errors.New("请填写服务器地址")
	}
	if !strings.Contains(*s, "://") {
		scheme := "https://"
		if u, err := url.Parse("//" + *s); err == nil {
			if _, err := netip.ParseAddr(u.Hostname()); err == nil || !strings.Contains(u.Hostname(), ".") {
				scheme = "http://" // a server at home
			}
		}
		*s = scheme + *s
	}
	u, err := url.Parse(*s)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("服务器地址不正确，应该像 https://example.com")
	}
	if u.User != nil {
		return errors.New("请把账号和密码填在单独的输入框里，不要写进地址")
	}
	return nil
}

// source identifies the remote folder, so switching to another one is noticed.
func (c Config) source() string {
	var s string
	switch c.Kind {
	case "s3":
		s = c.S3.Endpoint + "\n" + c.S3.Bucket
	case "webdav":
		s = c.WebDAV.URL + "\n" + c.WebDAV.Dir
	case "sftp":
		s = fmt.Sprintf("%s\n%d\n%s\n%s", c.SFTP.Host, c.SFTP.Port, c.SFTP.User, c.SFTP.Dir)
	case "server":
		s = c.Server.URL
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(c.Kind+"\n"+s)))
}

func confFile(root string) string { return filepath.Join(root, "conf", "sync.json") }
