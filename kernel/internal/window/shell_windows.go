package window

import (
	"log"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// Start opens a web address in the user's browser.
func Start(url string) { start(url) }

func start(what string) {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(what)
	if err == nil {
		err = windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
	}
	if err != nil {
		log.Printf("window: cannot open %s: %v", what, err)
	}
}

// Attachments of these kinds only show content. Anything else, such as a program
// that came with someone's notes, is shown in its folder instead of being run.
var harmless = map[string]bool{}

func init() {
	for _, ext := range strings.Fields(`pdf png jpg jpeg gif webp bmp svg ico avif tif tiff mp3 m4a wav ogg flac aac mp4 mkv webm mov avi
txt md csv log json epub docx xlsx pptx odt ods odp zip 7z rar`) {
		harmless["."+ext] = true
	}
}

// File opens an attachment with the program the user chose for it.
func File(file string) {
	if harmless[strings.ToLower(filepath.Ext(file))] {
		start(file)
		return
	}
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + file + `"`}
	c.Run() // it reports failure even when it worked
}
