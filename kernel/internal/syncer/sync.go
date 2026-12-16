package syncer

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/siyuan-note/dejavu"
	"github.com/siyuan-note/dejavu/cloud"
	"github.com/siyuan-note/dejavu/entity"
	"github.com/siyuan-note/eventbus"
	"github.com/siyuan-note/logging"
	"github.com/studio-b12/gowebdav"

	"happynote/kernel/internal/store"
	"happynote/kernel/internal/tx"
)

// Status is what the sync button shows.
type Status struct {
	State   string   `json:"state"` // off, idle, running, ok, error, or a question: confirm, host
	Msg     string   `json:"msg"`
	Time    int64    `json:"time"` // of the last successful sync
	HostKey string   `json:"hostKey,omitempty"`
	Remote  *Remote  `json:"remote,omitempty"`
	Copies  []string `json:"copies,omitempty"` // titles of conflict copies made
}

// Remote describes data found at a place not synced with before.
type Remote struct {
	Device string `json:"device"`
	Time   int64  `json:"time"`
	Files  int    `json:"files"`
	Size   int64  `json:"size"`
}

// Events reports to open windows. Both functions may be called from any goroutine.
type Events struct {
	Status  func(Status)
	Changed func(changed, gone []string)
}

type Syncer struct {
	engine *tx.Engine
	events Events

	run sync.Mutex // one sync at a time

	mu     sync.Mutex
	conf   Config
	status Status
	synced int64  // engine.Edits() covered by the last sync
	here   string // fingerprint of the notes folder after the last sync; "" when unsure
	there  string // newest snapshot of the remote side known to be in step with here
	wake   chan struct{}
	hub    *Hub // set when this computer keeps sync data for other devices
}

var once sync.Once

func New(e *tx.Engine, events Events) (*Syncer, error) {
	root := e.Store.Root
	conf, err := loadConfig(confFile(root))
	if err != nil {
		return nil, fmt.Errorf("sync settings: %w", err)
	}
	once.Do(func() {
		logging.SetLogPath(filepath.Join(root, "temp", "sync.log"))
		logging.SetLogToStdout(false)
		watchProgress()
	})
	s := &Syncer{engine: e, events: events, conf: conf, wake: make(chan struct{}, 1), synced: -1}
	s.status = s.resting()
	return s, nil
}

func (s *Syncer) resting() Status {
	if s.conf.Kind == "" {
		return Status{State: "off"}
	}
	return Status{State: "idle"}
}

func (s *Syncer) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conf.view()
}

func (s *Syncer) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Syncer) set(st Status) {
	s.mu.Lock()
	if st.Time == 0 {
		st.Time = s.status.Time
	}
	s.status = st
	s.mu.Unlock()
	s.events.Status(st)
}

// Configure saves new settings. password is the sync password, or "" to keep it.
func (s *Syncer) Configure(n Config, password string) error {
	s.run.Lock() // never under a running sync
	defer s.run.Unlock()
	s.mu.Lock()
	old, hosting := s.conf, s.hub != nil
	s.mu.Unlock()
	if n.Kind == "host" && !hosting {
		return errors.New("只有以服务器方式运行（-serve）时，才能作为同步服务器")
	}
	next, err := old.update(n, password, func(at Server, password string) (string, []byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return logIn(ctx, at, password)
	})
	if err != nil {
		return err
	}
	if err = next.save(confFile(s.engine.Store.Root)); err != nil {
		return err
	}
	if key := old.key(); len(key) > 0 && string(key) != string(next.key()) {
		// The local snapshots can only be read with the old key.
		if err = os.RemoveAll(s.repoDir()); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.conf, s.here, s.there = next, "", ""
	st := s.resting()
	s.mu.Unlock()
	s.set(st)
	s.poke()
	return nil
}

func (s *Syncer) repoDir() string { return filepath.Join(s.engine.Store.Root, "repo") }

// Host keeps sync data on this computer for the devices that log in with the
// account, and returns what serves them. A server that was never told how to
// sync takes part with its own notes.
func (s *Syncer) Host() (*Hub, error) {
	root := s.engine.Store.Root
	hub, err := newHub(filepath.Join(root, "hub"), s.hostKey)
	if err != nil {
		return nil, err
	}
	s.run.Lock()
	defer s.run.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hub = hub
	if _, err := os.Stat(confFile(root)); errors.Is(err, os.ErrNotExist) {
		next, err := s.conf.update(Config{Kind: "host"}, "", nil)
		if err == nil {
			err = next.save(confFile(root))
		}
		if err != nil {
			return nil, err
		}
		s.conf = next
		s.status = s.resting()
	}
	return hub, nil
}

// Hosting tells whether this computer can keep sync data for other devices.
func (s *Syncer) Hosting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hub != nil
}

// hostKey is what devices get when they log in.
func (s *Syncer) hostKey() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conf.Kind != "host" || len(s.conf.Host.Key) == 0 {
		return nil, errors.New("这台服务器现在没有作为同步服务器。请在它的设置 → 同步里选择“本机作为同步服务器”")
	}
	return s.conf.Host.Key, nil
}

func (s *Syncer) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Answer is the user's reply to a question from an earlier run.
type Answer struct {
	Merge   bool   `json:"merge"`   // yes, join with the notes already there
	HostKey string `json:"hostKey"` // yes, this is my server
}

// Sync runs once and returns how it ended.
func (s *Syncer) Sync(ctx context.Context, a Answer) Status {
	s.run.Lock()
	defer s.run.Unlock()
	s.mu.Lock()
	if a.HostKey != "" {
		s.conf.SFTP.HostKey = a.HostKey
	}
	conf, hub := s.conf, s.hub
	s.mu.Unlock()
	if conf.Kind == "" {
		return Status{State: "off", Msg: "还没有设置同步"}
	}
	if a.HostKey != "" {
		if err := conf.save(confFile(s.engine.Store.Root)); err != nil {
			return s.failed(err)
		}
	}
	s.set(Status{State: "running", Msg: "正在同步"})
	if err := s.ignoreFile(); err != nil { // before began: it is no change made meanwhile
		return s.failed(err)
	}
	edits, began := s.engine.Edits(), time.Now()
	st, seen, err := s.sync(ctx, conf, hub, a.Merge)
	// A sync can take the whole notes folder through memory several times
	// (fetch, decrypt, unpack; then pack and encrypt into repo). Give that
	// memory back to the system now, not over the next minutes.
	debug.FreeOSMemory()
	// Later looks compare with how this sync left things. A file changed while
	// it ran may have been missed: then there is no fingerprint, and the next
	// look syncs.
	ok, here := err == nil && st.State == "ok", ""
	if ok {
		if sum, fresh, ferr := fingerprint(s.engine.Store.Data, began); ferr == nil && !fresh {
			here = sum
		}
	}
	s.mu.Lock()
	s.here = here
	if ok {
		s.there = seen
	}
	s.mu.Unlock()
	if err != nil {
		return s.failed(err)
	}
	if st.State == "ok" {
		st.Time = time.Now().UnixMilli()
		s.mu.Lock()
		s.synced = edits
		s.mu.Unlock()
	}
	s.set(st)
	return st
}

func (s *Syncer) failed(err error) Status {
	st := Status{State: "error", Msg: explain(err)}
	if host := (unknownHost{}); errors.As(err, &host) {
		st.State, st.HostKey = "host", host.key
	}
	if errors.Is(err, dejavu.ErrRepoFatal) {
		// Only a cache of the notes. Without it the next sync asks before merging.
		if rerr := os.RemoveAll(s.repoDir()); rerr == nil {
			st.Msg = "本地的同步缓存损坏，已经清除。请再同步一次"
		}
	}
	s.set(st)
	return st
}

// merge collects what one sync did to the notes folder.
type merge struct {
	result  *dejavu.MergeResult
	base    *entity.Index
	baseBy  map[string]*entity.File
	baseErr error
}

func (s *Syncer) sync(ctx context.Context, conf Config, hub *Hub, join bool) (st Status, seen string, err error) {
	remote, closeRemote, err := connect(ctx, conf, hub)
	if err != nil {
		return st, seen, err
	}
	defer closeRemote()
	// The newest snapshot there as this sync begins. Once it ends well, that
	// one is known here, even when this device keeps a snapshot of its own of
	// the same notes and so sends nothing.
	if data, rerr := remote.DownloadObject("refs/latest"); rerr == nil {
		seen = strings.TrimSpace(string(data))
	}
	root := s.engine.Store.Root
	rules, err := os.ReadFile(filepath.Join(s.engine.Store.Data, ".siyuan", "syncignore"))
	if err != nil {
		return st, seen, err
	}
	name, _ := os.Hostname()
	repo, err := dejavu.NewRepoWithOptions(dejavu.Options{
		DataPath: s.engine.Store.Data, RepoPath: s.repoDir(), HistoryPath: filepath.Join(root, "history"), TempPath: filepath.Join(root, "temp"),
		DeviceID: conf.Device, DeviceName: name, DeviceOS: runtime.GOOS, AESKey: conf.key(), Cloud: remote,
		IgnoreLines:          append(strings.Split(strings.ReplaceAll(string(rules), "\r\n", "\n"), "\n"), "**/.DS_Store", "**/Thumbs.db", "**/desktop.ini"),
		IgnoreRulePath:       ".siyuan/syncignore",
		HiddenDirectoryNames: []string{".siyuan"},
	})
	if err != nil {
		return st, seen, err
	}
	defer os.RemoveAll(filepath.Join(root, "temp", "repo"))
	if err = repo.ConfigureSyncSource(conf.source()); err != nil {
		return st, seen, err
	}
	events := map[string]any{eventbus.CtxPushMsg: eventbus.CtxPushMsgToNone, progressKey: func(msg string) { s.set(Status{State: "running", Msg: msg}) }}

	other, err := s.newPlace(repo)
	if err != nil {
		return st, seen, err
	}
	if other {
		there, err := repo.GetCloudLatest(events)
		if err != nil && !errors.Is(err, cloud.ErrCloudObjectNotFound) {
			return st, seen, err
		}
		// Logging in to a Happy Note server says to sync with the notes there.
		own := conf.Kind == "server" || conf.Kind == "host"
		if err == nil && there.ID != "" && !join && !own {
			return Status{State: "confirm", Msg: "这个位置已经有同步数据", Remote: &Remote{Device: there.SystemName, Time: there.Created, Files: there.Count, Size: there.Size}}, seen, nil
		}
		// What was last agreed with another place says nothing about this one:
		// files missing here would count as deleted.
		for _, f := range []string{"refs/latest-sync", "sync-source.json"} {
			if err := os.Remove(filepath.Join(s.repoDir(), filepath.FromSlash(f))); err != nil && !errors.Is(err, os.ErrNotExist) {
				return st, seen, err
			}
		}
	}

	st = Status{State: "ok"}
	for round := 1; ; round++ {
		again, copies, err := s.round(ctx, repo, events)
		st.Copies = append(st.Copies, copies...)
		if errors.Is(err, dejavu.ErrCloudSyncChanged) && round < 4 {
			continue // another device was faster
		}
		if errors.Is(err, dejavu.ErrCloudLocked) && round < 4 {
			// Another device is finishing its sync, which is often what
			// brought this one about.
			select {
			case <-time.After(2 * time.Second):
				continue
			case <-ctx.Done():
				return st, seen, ctx.Err()
			}
		}
		if err != nil {
			return st, seen, err
		}
		if !again || round >= 4 {
			break // further changes go with the next sync
		}
	}
	if n, err := repo.CountIndexes(); err == nil && n > 64 {
		if _, err := repo.Purge(ctx); err != nil {
			logging.LogWarnf("purge local snapshots: %s", err)
		}
	}
	st.Msg = "已同步"
	if n := len(st.Copies); n > 0 {
		st.Msg = fmt.Sprintf("已同步。有 %d 篇文档在两边都改过，另一份保存成了单独的文档", n)
	}
	return st, seen, nil
}

// newPlace tells whether this remote folder was never synced with.
func (s *Syncer) newPlace(repo *dejavu.Repo) (bool, error) {
	_, err := os.Stat(filepath.Join(s.repoDir(), "sync-source.json"))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return repo.SyncSourceChanged()
}

// ignoreFile makes sure there is one. An empty notes folder could not sync
// otherwise, and a new device starts with one.
func (s *Syncer) ignoreFile() error {
	file := filepath.Join(s.engine.Store.Data, ".siyuan", "syncignore")
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return store.WriteFile(file, []byte("# 不需要同步的文件，每行一条规则，写法和 .gitignore 相同\n"))
}

// round takes a snapshot of the notes, syncs it, and repairs what merging file
// by file could not get right. again asks for another round to send the repairs.
func (s *Syncer) round(ctx context.Context, repo *dejavu.Repo, events map[string]any) (again bool, copies []string, err error) {
	if err = s.snapshot(ctx, repo, events); err != nil {
		return
	}
	m := merge{}
	if id, rerr := os.ReadFile(filepath.Join(s.repoDir(), "refs", "latest-sync")); rerr == nil {
		if m.base, err = repo.GetIndex(strings.TrimSpace(string(id))); err != nil {
			return
		}
	}
	var resume func() error
	repo.SetCheckoutHooks(dejavu.CheckoutHooks{
		Context: ctx,
		Apply: func() error { // called more than once
			if resume == nil {
				resume = s.pause()
			}
			return nil
		},
		Applied: func() {
			if resume != nil {
				err := resume()
				resume = nil
				if err != nil {
					logging.LogErrorf("read notes after sync: %s", err)
				}
			}
		},
	})
	m.result, _, err = repo.Sync(events)
	if resume != nil { // it stopped halfway through writing files
		err = errors.Join(err, resume())
	}
	if err != nil || m.result == nil || !m.result.DataChanged() {
		return
	}
	return s.settle(repo, &m)
}

// snapshot records the notes as they are. Editing goes on meanwhile, so a file
// may change under the reader; the last try holds the editor back.
func (s *Syncer) snapshot(ctx context.Context, repo *dejavu.Repo, events map[string]any) error {
	repo.SetCheckoutHooks(dejavu.CheckoutHooks{Context: ctx})
	for try := 0; ; try++ {
		var err error
		index := func() error { _, err = repo.Index("[Sync]", false, events); return err }
		if try < 3 {
			index()
		} else {
			s.engine.Lock(index)
		}
		if !errors.Is(err, dejavu.ErrIndexFileChanged) || try == 3 {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// pause stops editing while files are replaced. The returned function reads the
// notes again, lets editing go on, and tells open windows.
func (s *Syncer) pause() func() error {
	resume := s.engine.Hold()
	unlock := store.LockFiles()
	return func() error {
		unlock()
		changed, gone, err := resume()
		if len(changed)+len(gone) > 0 {
			s.events.Changed(changed, gone)
		}
		return err
	}
}

func (s *Syncer) settle(repo *dejavu.Repo, m *merge) (changed bool, titles []string, err error) {
	in := store.Merge{Arrived: map[string]bool{}}
	for _, f := range m.result.Upserts {
		in.Arrived[f.Path] = true
	}
	for _, f := range m.result.ConflictCopyFiles() {
		data, err := repo.OpenFile(f)
		if err != nil {
			return false, nil, err
		}
		in.Lost = append(in.Lost, store.Lost{Path: f.Path, Data: data})
	}
	in.Base = func(p string) []byte {
		if f := m.files(repo)[p]; f != nil {
			data, _ := repo.OpenFile(f)
			return data
		}
		return nil
	}
	in.BaseDoc = func(id string) (out [][]byte) {
		for p, f := range m.files(repo) {
			if path.Base(p) == id+".sy" {
				if data, err := repo.OpenFile(f); err == nil {
					out = append(out, data)
				}
			}
		}
		return
	}
	resume := s.engine.Hold()
	docs, changed, err := s.engine.Store.Settle(in)
	now, gone, rerr := resume()
	if len(now)+len(gone) > 0 {
		s.events.Changed(now, gone)
	}
	for _, d := range docs {
		titles = append(titles, d.Title)
	}
	return changed, titles, errors.Join(err, rerr)
}

// files lists the state both sides last agreed on.
func (m *merge) files(repo *dejavu.Repo) map[string]*entity.File {
	if m.baseBy == nil {
		m.baseBy = map[string]*entity.File{}
		if m.base != nil {
			list, err := repo.GetFiles(m.base)
			if err != nil {
				logging.LogWarnf("read last sync: %s", err)
			}
			for _, f := range list {
				m.baseBy[f.Path] = f
			}
		}
	}
	return m.baseBy
}

// Clean removes data on the remote side that no device needs any more.
func (s *Syncer) Clean(ctx context.Context) (objects int, size int64, err error) {
	s.run.Lock()
	defer s.run.Unlock()
	s.mu.Lock()
	conf, hub := s.conf, s.hub
	s.mu.Unlock()
	remote, closeRemote, err := connect(ctx, conf, hub)
	if err != nil {
		return 0, 0, errors.New(explain(err))
	}
	defer closeRemote()
	repo, err := dejavu.NewRepo(s.engine.Store.Data, s.repoDir(), filepath.Join(s.engine.Store.Root, "history"), filepath.Join(s.engine.Store.Root, "temp"),
		conf.Device, "", runtime.GOOS, conf.key(), nil, remote)
	if err != nil {
		return 0, 0, err
	}
	repo.SetCheckoutHooks(dejavu.CheckoutHooks{Context: ctx})
	stat, err := repo.PurgeCloud()
	if err != nil {
		return 0, 0, errors.New(explain(err))
	}
	if r, ok := remote.(*sftpCloud); ok {
		r.removeLeftovers()
	}
	if conf.Kind == "host" {
		hub.removeLeftovers()
	}
	return stat.Objects + stat.Indexes, stat.Size, nil
}

func connect(ctx context.Context, conf Config, hub *Hub) (cloud.Cloud, func(), error) {
	base := &cloud.BaseCloud{Conf: &cloud.Conf{Dir: "main", UserID: "0", AvailableSize: 1 << 50}}
	base.SetContext(ctx)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.MaxIdleConnsPerHost = 16
	transport.ResponseHeaderTimeout = 2 * time.Minute
	const timeout = 10 * time.Minute // for one object of at most 8 MB on a slow line
	switch conf.Kind {
	case "s3":
		base.S3 = &cloud.ConfS3{Endpoint: conf.S3.Endpoint, Region: conf.S3.Region, Bucket: conf.S3.Bucket, AccessKey: conf.S3.AccessKey,
			SecretKey: conf.S3.SecretKey, PathStyle: conf.S3.PathStyle, Timeout: int(timeout.Seconds()), ConcurrentReqs: 8}
		return cloud.NewS3(base, &http.Client{Transport: transport, Timeout: timeout}), transport.CloseIdleConnections, nil
	case "webdav":
		base.Dir = conf.WebDAV.Dir
		base.WebDAV = &cloud.ConfWebDAV{Endpoint: conf.WebDAV.URL, Username: conf.WebDAV.User, Password: conf.WebDAV.Password,
			Timeout: int(timeout.Seconds()), ConcurrentReqs: 4}
		client := gowebdav.NewClient(conf.WebDAV.URL, conf.WebDAV.User, conf.WebDAV.Password)
		if conf.WebDAV.User != "" {
			client.SetHeader("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(conf.WebDAV.User+":"+conf.WebDAV.Password)))
		}
		client.SetTimeout(timeout)
		client.SetTransport(transport)
		return cloud.NewWebDAV(base, client), transport.CloseIdleConnections, nil
	case "sftp":
		c, err := dialSFTP(ctx, conf.SFTP)
		if err != nil {
			return nil, nil, err
		}
		c.BaseCloud = base
		return c, c.Close, nil
	case "server":
		return &hubCloud{BaseCloud: base, space: newRemote(conf.Server, transport)}, transport.CloseIdleConnections, nil
	case "host":
		if hub == nil {
			return nil, nil, errors.New("这个笔记文件夹是同步服务器，只有用 -serve 运行时才能同步")
		}
		return &hubCloud{BaseCloud: base, space: hub}, func() {}, nil
	}
	return nil, nil, errors.New("还没有设置同步")
}

const progressKey = "happynote"

// watchProgress turns the library's events into messages for the sync that
// caused them.
func watchProgress() {
	for topic, verb := range map[string]string{
		eventbus.EvtCloudBeforeUploadChunk: "正在上传内容", eventbus.EvtCloudBeforeUploadFile: "正在上传文件信息",
		eventbus.EvtCloudBeforeDownloadChunk: "正在下载内容", eventbus.EvtCloudBeforeDownloadFile: "正在下载文件信息",
	} {
		var mu sync.Mutex
		var last time.Time
		eventbus.Subscribe(topic, func(ctx map[string]any, count, total int) {
			report, ok := ctx[progressKey].(func(string))
			mu.Lock()
			due := time.Since(last) > 200*time.Millisecond
			if due {
				last = time.Now()
			}
			mu.Unlock()
			if ok && due {
				report(fmt.Sprintf("%s %d/%d", verb, count, total))
			}
		})
	}
}

func explain(err error) string {
	for known, msg := range map[error]string{
		cloud.ErrDecryptFailed:           "同步密码和远端已有数据的不一致。每台设备要填写同一个同步密码",
		cloud.ErrCloudAuthFailed:         "登录失败，请检查账号和密钥",
		cloud.ErrCloudForbidden:          "服务器拒绝访问，请检查账号权限",
		cloud.ErrCloudServiceUnavailable: "服务器暂时不可用",
		cloud.ErrCloudTooManyRequests:    "请求太频繁，服务器限流了，稍后再试",
		cloud.ErrSystemTimeIncorrect:     "这台电脑的时间不准，请先校准",
		dejavu.ErrCloudLocked:            "另一台设备正在同步，稍后再试",
		dejavu.ErrCloudSyncChanged:       "另一台设备刚刚也在同步，稍后再试",
		context.Canceled:                 "已取消",
	} {
		if errors.Is(err, known) {
			return msg
		}
	}
	if netErr := net.Error(nil); errors.As(err, &netErr) && netErr.Timeout() {
		return "连接超时，请检查网络和服务器地址"
	}
	msg := err.Error()
	for _, c := range [][2]string{
		{"InvalidAccessKeyId", "登录失败，请检查 Access Key"}, {"SignatureDoesNotMatch", "登录失败，请检查 Secret Key"},
		{"NoSuchBucket", "找不到这个存储桶，请检查名字和地域"}, {": 401", "登录失败，请检查账号和密码"}, {": 403", "服务器拒绝访问，请检查账号权限"},
	} {
		if strings.Contains(msg, c[0]) {
			msg = c[1] + "（" + msg + "）"
			break
		}
	}
	if len(msg) > 400 {
		msg = strings.ToValidUTF8(msg[:400], "") + "…"
	}
	return msg
}
