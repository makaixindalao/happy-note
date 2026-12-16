package store

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/88250/lute/ast"
)

// ImportReport says what happened to every file, so nothing is skipped silently.
type ImportReport struct {
	Notebooks int      `json:"notebooks"`
	Docs      int      `json:"docs"`
	Assets    int      `json:"assets"`
	Unchanged int      `json:"unchanged"`
	Conflicts []string `json:"conflicts"` // already here with other content; kept ours
	Encrypted []string `json:"encrypted"` // notebooks SiYuan encrypted; cannot be read
	Failed    []string `json:"failed"`
	Shortcuts int      `json:"shortcuts"` // taken over from SiYuan's settings
}

// Import copies notebooks and assets from a SiYuan workspace folder, its data
// folder, or a data export (.zip). The source is only ever read.
func (s *Store) Import(source string) (*ImportReport, error) {
	info, err := os.Stat(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("找不到 %s", source)
	} else if err != nil {
		return nil, err
	}
	var src fs.FS
	if info.IsDir() {
		abs, err := filepath.Abs(source)
		if err != nil {
			return nil, err
		}
		if within(s.Root, abs) || within(abs, s.Root) {
			return nil, errors.New("这个位置和本程序的笔记目录重叠，不能导入")
		}
		src = os.DirFS(abs)
	} else {
		z, err := zip.OpenReader(source)
		if err != nil {
			return nil, fmt.Errorf("不是文件夹，也不是有效的压缩包：%w", err)
		}
		defer z.Close()
		src = z
	}
	data, err := findData(src)
	if err != nil {
		return nil, err
	}
	rep := &ImportReport{Conflicts: []string{}, Encrypted: []string{}, Failed: []string{}}
	entries, err := fs.ReadDir(data, ".")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case !e.IsDir():
		case ast.IsNodeIDPattern(name):
			conf, err := fs.ReadFile(data, path.Join(name, ".siyuan", "conf.json"))
			if err != nil {
				rep.Failed = append(rep.Failed, name+"：缺少笔记本配置")
				continue
			}
			if isEncrypted(conf) {
				rep.Encrypted = append(rep.Encrypted, name)
				continue
			}
			rep.Notebooks++
			s.copyTree(data, name, rep)
		case name == "assets" || name == "emojis":
			s.copyTree(data, name, rep)
		case name == "storage":
			// Database blocks stay in documents as they are; keep their data too.
			if _, err := fs.Stat(data, "storage/av"); err == nil {
				s.copyTree(data, "storage/av", rep)
			}
		}
	}
	if err := s.Rescan(nil); err != nil {
		return rep, err
	}
	_, err = s.rehome() // a document whose parent is missing would not be listed
	return rep, err
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

func isEncrypted(conf []byte) bool {
	c := bytes.ReplaceAll(conf, []byte(" "), nil)
	return bytes.Contains(c, []byte(`"encrypted":true`))
}

// findData locates the folder that directly holds notebooks: the source itself,
// its data folder, or (in exports) one level further down.
func findData(src fs.FS) (fs.FS, error) {
	try := []string{".", "data"}
	if entries, err := fs.ReadDir(src, "."); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				try = append(try, e.Name(), path.Join(e.Name(), "data"))
			}
		}
	}
	for _, dir := range try {
		entries, err := fs.ReadDir(src, dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && ast.IsNodeIDPattern(e.Name()) {
				if _, err := fs.Stat(src, path.Join(dir, e.Name(), ".siyuan", "conf.json")); err == nil {
					return fs.Sub(src, dir)
				}
			}
		}
	}
	return nil, errors.New("这个位置没有思源的笔记本")
}

func (s *Store) copyTree(src fs.FS, root string, rep *ImportReport) {
	fs.WalkDir(src, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			rep.Failed = append(rep.Failed, p+": "+err.Error())
			return nil
		}
		if d.IsDir() {
			return nil
		}
		// Links could point outside the source, so they are reported, not followed.
		if !d.Type().IsRegular() || !filepath.IsLocal(filepath.FromSlash(p)) {
			rep.Failed = append(rep.Failed, p+"：不是普通文件")
			return nil
		}
		if err := s.copyFile(src, p, rep); err != nil {
			rep.Failed = append(rep.Failed, p+": "+err.Error())
		}
		return nil
	})
}

func (s *Store) copyFile(src fs.FS, p string, rep *ImportReport) error {
	dst := filepath.Join(s.Data, filepath.FromSlash(p))
	in, err := src.Open(p)
	if err != nil {
		return err
	}
	defer in.Close()
	if have, err := os.Open(dst); err == nil {
		same, err := sameContent(have, in)
		have.Close()
		if err != nil {
			return err
		}
		if same {
			rep.Unchanged++
		} else {
			rep.Conflicts = append(rep.Conflicts, p)
		}
		return nil
	}
	if err := WriteFrom(dst, in); err != nil {
		return err
	}
	if info, err := in.Stat(); err == nil {
		os.Chtimes(dst, info.ModTime(), info.ModTime())
	}
	if strings.HasSuffix(p, ".sy") {
		rep.Docs++
	} else if strings.HasPrefix(p, "assets/") || strings.Contains(p, "/assets/") {
		rep.Assets++
	}
	return nil
}

func sameContent(a, b io.Reader) (bool, error) {
	x, y := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, errA := io.ReadFull(a, x)
		m, errB := io.ReadFull(b, y)
		if !bytes.Equal(x[:n], y[:m]) {
			return false, nil
		}
		endA := errA == io.EOF || errA == io.ErrUnexpectedEOF
		endB := errB == io.EOF || errB == io.ErrUnexpectedEOF
		if errA != nil && !endA {
			return false, errA
		}
		if errB != nil && !endB {
			return false, errB
		}
		if endA || endB {
			return endA == endB, nil
		}
	}
}
