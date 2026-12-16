package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockFile(f *os.File) error {
	const exclusive, now = 2, 1
	return windows.LockFileEx(windows.Handle(f.Fd()), exclusive|now, 0, 1, 0, new(windows.Overlapped))
}
