package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"happynote/kernel/internal/access"
	"happynote/kernel/internal/store"
)

// errBusy means another process holds the notes folder.
var errBusy = errors.New("这个笔记文件夹正在被另一个 Happy Note 使用")

// instance tells a second start where the first one can be reached.
type instance struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

func instanceFile(dir string) string { return filepath.Join(dir, "temp", "running.json") }

func (i instance) save(dir string) error {
	raw, err := json.Marshal(i)
	if err != nil {
		return err
	}
	return store.WriteFile(instanceFile(dir), raw) // readable by this user only
}

// hold makes sure only one process changes the notes. The system frees the lock
// when the process ends, however it ends.
func hold(dir string) (release func(), err error) {
	if err = os.MkdirAll(filepath.Join(dir, "temp"), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "temp", "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = lockFile(f); err != nil {
		f.Close()
		return nil, errBusy
	}
	return func() { f.Close() }, nil
}

// running asks the process that holds the notes to show its window. shown is
// false when it runs without one.
func running(dir string) (i instance, shown bool, err error) {
	raw, err := os.ReadFile(instanceFile(dir))
	if err != nil {
		return i, false, err
	}
	if err = json.Unmarshal(raw, &i); err != nil {
		return i, false, err
	}
	r, err := http.NewRequest("POST", i.URL+"/show", nil)
	if err != nil {
		return i, false, err
	}
	r.AddCookie(&http.Cookie{Name: access.Cookie(dir), Value: i.Key})
	reply, err := (&http.Client{Timeout: 3 * time.Second}).Do(r)
	if err != nil {
		return i, false, err
	}
	defer reply.Body.Close()
	switch reply.StatusCode {
	case http.StatusOK:
		return i, true, nil
	case http.StatusGone:
		return i, false, nil
	}
	return i, false, fmt.Errorf("HTTP %d", reply.StatusCode)
}
