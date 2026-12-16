package syncer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"github.com/siyuan-note/dejavu/cloud"
	"github.com/siyuan-note/dejavu/entity"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sync/errgroup"
)

// unknownHost asks the user to confirm a server seen for the first time.
type unknownHost struct{ key string }

func (e unknownHost) Error() string { return "还没有确认过这台服务器：" + e.key }

type changedHost struct{ key string }

func (e changedHost) Error() string {
	return "服务器的指纹和上次不同（现在是 " + e.key + "）。如果不是你重装过服务器，连接可能被人冒充，已停止同步"
}

// sftpCloud stores the sync data in a folder on a server reached over SSH.
type sftpCloud struct {
	*cloud.BaseCloud
	conn   *ssh.Client
	client *sftp.Client
	root   string
	done   chan struct{}

	mu   sync.Mutex
	dirs map[string]*folder
}

// folder is one on the server. Its lock is held while it is being created, so
// that uploads into other folders need not wait.
type folder struct {
	mu     sync.Mutex
	exists bool
}

func dialSFTP(ctx context.Context, c SFTP) (*sftpCloud, error) {
	auth, err := sshAuth(c)
	if err != nil {
		return nil, err
	}
	var hostErr error
	conf := &ssh.ClientConfig{User: c.User, Auth: auth, Timeout: 20 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen := key.Type() + " " + ssh.FingerprintSHA256(key)
			if c.HostKey == "" {
				hostErr = unknownHost{seen}
			} else if c.HostKey != seen {
				hostErr = changedHost{seen}
			}
			return hostErr
		}}
	if kind, _, _ := strings.Cut(c.HostKey, " "); kind == ssh.KeyAlgoRSA {
		conf.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	} else if kind != "" { // ask for the kind of key that was confirmed
		conf.HostKeyAlgorithms = []string{kind}
	} else { // the order of the ssh command, so that it shows the same fingerprint
		conf.HostKeyAlgorithms = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
			ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	d := net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
	tcp, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("连不上服务器 %s：%w", addr, err)
	}
	tcp.SetDeadline(time.Now().Add(30 * time.Second))
	sc, chans, reqs, err := ssh.NewClientConn(tcp, addr, conf)
	if err != nil {
		tcp.Close()
		if hostErr != nil {
			return nil, hostErr
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, errors.New("服务器拒绝了登录，请检查用户名、密码或密钥")
		}
		return nil, fmt.Errorf("SSH 连接失败：%w", err)
	}
	tcp.SetDeadline(time.Time{})
	conn := ssh.NewClient(sc, chans, reqs)
	client, err := sftp.NewClient(conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("服务器没有开启 SFTP：%w", err)
	}
	s := &sftpCloud{conn: conn, client: client, root: path.Join(c.Dir, "repo"), done: make(chan struct{}), dirs: map[string]*folder{}}
	go s.keepAlive()
	return s, nil
}

func sshAuth(c SFTP) (auth []ssh.AuthMethod, err error) {
	files := []string{c.KeyFile}
	if c.KeyFile == "" {
		files = nil
		if home, err := os.UserHomeDir(); err == nil && c.Password == "" {
			for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
				files = append(files, filepath.Join(home, ".ssh", name))
			}
		}
	}
	var signers []ssh.Signer
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			if c.KeyFile == "" {
				continue
			}
			return nil, fmt.Errorf("读不到密钥文件：%w", err)
		}
		var signer ssh.Signer
		if c.KeyPassword != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(raw, []byte(c.KeyPassword))
		} else {
			signer, err = ssh.ParsePrivateKey(raw)
		}
		if err != nil {
			if c.KeyFile == "" {
				continue
			}
			if missing := (*ssh.PassphraseMissingError)(nil); errors.As(err, &missing) {
				return nil, errors.New("这个密钥文件有密码，请填写密钥密码")
			}
			return nil, fmt.Errorf("密钥文件无法使用：%w", err)
		}
		signers = append(signers, signer)
	}
	if len(signers) > 0 {
		auth = append(auth, ssh.PublicKeys(signers...))
	}
	if c.Password != "" {
		auth = append(auth, ssh.Password(c.Password), ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = c.Password
			}
			return answers, nil
		}))
	}
	if len(auth) == 0 {
		return nil, errors.New("请填写密码或密钥文件")
	}
	return auth, nil
}

// keepAlive closes a connection that stopped answering, so no call waits forever.
func (s *sftpCloud) keepAlive() {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-tick.C:
		}
		answer := make(chan error, 1)
		go func() {
			_, _, err := s.conn.SendRequest("keepalive@openssh.com", true, nil)
			answer <- err
		}()
		select {
		case err := <-answer:
			if err == nil {
				continue
			}
		case <-time.After(30 * time.Second):
		case <-s.done:
			return
		}
		s.conn.Close()
		return
	}
}

func (s *sftpCloud) Close() {
	close(s.done)
	s.client.Close()
	s.conn.Close()
}

// One connection carries all requests, so many at once only fill the time that
// each spends travelling.
func (s *sftpCloud) GetConcurrentReqs() int { return 64 }

// GetAvailableSize cannot tell how much of the disk is already taken by these
// notes, so it sets no limit; a full disk shows up as a failed upload.
func (s *sftpCloud) GetAvailableSize() int64 { return 1 << 50 }

func (s *sftpCloud) UploadObject(key string, overwrite bool) (int64, error) {
	f, err := os.Open(filepath.Join(s.Conf.RepoPath, filepath.FromSlash(key)))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return s.put(key, f, overwrite)
}

func (s *sftpCloud) UploadBytes(key string, data []byte, overwrite bool) (int64, error) {
	return s.put(key, bytes.NewReader(data), overwrite)
}

// put writes beside the target first: a broken connection must not leave half
// an object under its final name.
func (s *sftpCloud) put(key string, body io.Reader, overwrite bool) (n int64, err error) {
	if err := s.Context().Err(); err != nil {
		return 0, err
	}
	name := path.Join(s.root, key)
	if !overwrite {
		info, err := s.client.Stat(name)
		if err == nil && info.Size() > 0 {
			return 0, nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
	}
	id := make([]byte, 12)
	rand.Read(id)
	tmp := path.Join(s.root, "tmp", hex.EncodeToString(id))
	var f *sftp.File
	err = s.inFolder(path.Dir(tmp), func() (err error) {
		f, err = s.client.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		return
	})
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			s.client.Remove(tmp)
		}
	}()
	n, err = io.Copy(f, body)
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, err
	}
	return n, s.inFolder(path.Dir(name), func() error {
		err := s.client.PosixRename(tmp, name)
		if err != nil {
			// Servers without the extension refuse to rename over a file.
			if _, ok := s.client.HasExtension("posix-rename@openssh.com"); !ok {
				s.client.Remove(name)
				err = s.client.Rename(tmp, name)
			}
		}
		return err
	})
}

// inFolder creates the folder only when the work fails without it. It is there
// nearly always, and asking would cost a trip to the server.
func (s *sftpCloud) inFolder(dir string, work func() error) error {
	err := work()
	if err == nil {
		return nil
	}
	if err := s.mkdir(dir); err != nil {
		return fmt.Errorf("无法在服务器上创建文件夹：%w", err)
	}
	return work() // once more, also when another upload has just created it
}

// mkdir makes sure a folder exists.
func (s *sftpCloud) mkdir(dir string) error {
	s.mu.Lock()
	d := s.dirs[dir]
	if d == nil {
		d = &folder{}
		s.dirs[dir] = d
	}
	s.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.exists {
		if err := s.client.MkdirAll(dir); err != nil {
			return err
		}
		d.exists = true
	}
	return nil
}

func (s *sftpCloud) DownloadObject(key string) ([]byte, error) {
	if err := s.Context().Err(); err != nil {
		return nil, err
	}
	data, err := s.read(path.Join(s.root, key))
	if errors.Is(err, fs.ErrNotExist) {
		err = cloud.ErrCloudObjectNotFound
	}
	return data, err
}

// read takes two trips to the server for most files: opening one and asking for
// its size go together, and so do its content and the size of what was opened,
// which differs if the file was replaced in between.
func (s *sftpCloud) read(name string) ([]byte, error) {
	var size int64
	var known sync.WaitGroup
	known.Go(func() {
		if info, err := s.client.Stat(name); err == nil {
			size = info.Size()
		}
	})
	f, err := s.client.Open(name)
	known.Wait()
	if err != nil {
		return nil, err
	}
	defer func() { go f.Close() }()
	for range 3 {
		var info fs.FileInfo
		var statErr error
		known.Go(func() { info, statErr = f.Stat() })
		data := make([]byte, size)
		n, err := f.ReadAt(data, 0)
		known.Wait()
		if statErr != nil {
			return nil, statErr
		}
		if info.Size() != size {
			size = info.Size()
			continue
		}
		if int64(n) == size {
			return data, nil
		}
		return nil, fmt.Errorf("读取 %s 时出错：%w", path.Base(name), errors.Join(err, io.ErrUnexpectedEOF))
	}
	return nil, fmt.Errorf("读取 %s 时它一直在变", path.Base(name))
}

func (s *sftpCloud) RemoveObject(key string) error {
	err := s.client.Remove(path.Join(s.root, key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// GetChunks returns the objects that are not on the server yet.
func (s *sftpCloud) GetChunks(ids []string) ([]string, error) {
	missing := []string{}
	var mu sync.Mutex
	var g errgroup.Group
	g.SetLimit(s.GetConcurrentReqs())
	for _, id := range ids {
		g.Go(func() error {
			if err := s.Context().Err(); err != nil {
				return err
			}
			info, err := s.client.Stat(path.Join(s.root, "objects", id[:2], id[2:]))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err != nil || info.Size() == 0 {
				mu.Lock()
				missing = append(missing, id)
				mu.Unlock()
			}
			return nil
		})
	}
	return missing, g.Wait()
}

func (s *sftpCloud) ListObjects(prefix string) (map[string]*entity.ObjectInfo, error) {
	out := map[string]*entity.ObjectInfo{}
	root := path.Join(s.root, prefix)
	w := s.client.Walk(root)
	for w.Step() {
		if err := w.Err(); err != nil {
			if errors.Is(err, fs.ErrNotExist) && w.Path() == root {
				return out, nil
			}
			return nil, err
		}
		if info := w.Stat(); info.Mode().IsRegular() {
			key := strings.TrimPrefix(w.Path(), root+"/")
			out[key] = &entity.ObjectInfo{Path: key, Size: info.Size()}
		}
	}
	return out, nil
}

// removeLeftovers deletes uploads that broke off more than a day ago.
func (s *sftpCloud) removeLeftovers() {
	list, _ := s.client.ReadDir(path.Join(s.root, "tmp"))
	for _, f := range list {
		if f.Mode().IsRegular() && time.Since(f.ModTime()) > 24*time.Hour {
			s.client.Remove(path.Join(s.root, "tmp", f.Name()))
		}
	}
}
