// Package window shows the app in a window of its own, with the WebView2 that
// comes with Windows.
package window

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const Supported = true

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi  = windows.NewLazySystemDLL("dwmapi.dll")
	kernel  = windows.NewLazySystemDLL("kernel32.dll")
	current *Window // there is only one
)

func call(dll *windows.LazyDLL, name string, args ...uintptr) uintptr {
	p := dll.NewProc(name)
	if p.Find() != nil {
		return 0 // older Windows
	}
	r, _, _ := p.Call(args...)
	return r
}

const (
	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmSize       = 0x0005
	wmSetFocus   = 0x0007
	wmClose      = 0x0010
	wmMinMax     = 0x0024
	wmTimer      = 0x0113
	wmMoving     = 0x0216
	wmDPIChanged = 0x02E0
	wmShow       = 0x8001 // ours: another start of the app asks for this window
	wmEnd        = 0x8002 // ours: the page has saved everything

	closeTimer = 1
)

type rect struct{ Left, Top, Right, Bottom int32 }

type point struct{ X, Y int32 }

type placement struct {
	Length, Flags, Show uint32
	Min, Max            point
	Normal              rect
}

// look is what the window keeps between runs.
type look struct {
	Place *placement `json:"place,omitempty"`
	Dark  bool       `json:"dark"`
}

type Window struct {
	options Options
	hwnd    uintptr
	view    *edge.Chromium
	page    *edge.ICoreWebView2 // known from its first message
	look    look
	brush   uintptr
	ready   bool
	closing bool
	crashes int
}

// Tell shows a message and waits until it is closed.
func Tell(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("Happy Note")
	call(user32, "MessageBoxW", 0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x30|0x10000)
}

// AllowOthers lets the running app come to the front when this one asks it to.
func AllowOthers() { call(user32, "AllowSetForegroundWindow", ^uintptr(0)) }

// Open shows the window. It must run on the main thread, as must Run.
func Open(o Options) (*Window, error) {
	if version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || version == "" {
		return nil, errors.New("这台电脑上没有 WebView2。请从 https://developer.microsoft.com/microsoft-edge/webview2 安装后再试")
	}
	if err := os.MkdirAll(o.Data, 0o755); err != nil {
		return nil, err
	}
	w := &Window{options: o}
	if raw, err := os.ReadFile(w.lookFile()); err == nil {
		json.Unmarshal(raw, &w.look)
	}
	if err := w.create(); err != nil {
		return nil, err
	}
	w.view = edge.NewChromium()
	w.view.DataPath = filepath.Join(o.Data, "browser")
	w.view.SetErrorCallback(func(err error) {
		log.Print("window: ", err)
		Tell("窗口出错，需要关闭：" + err.Error())
	})
	w.view.MessageCallback = func(m string, page *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		w.page = page
		w.message(m)
	}
	w.view.ProcessFailedCallback = w.failed
	if !w.view.Embed(w.hwnd) {
		return nil, errors.New("WebView2 没能启动")
	}
	settings, err := w.view.GetSettings()
	if err != nil {
		return nil, err
	}
	for _, err := range []error{
		settings.PutAreBrowserAcceleratorKeysEnabled(false), // F5, Ctrl+F and so on belong to the editor
		settings.PutIsZoomControlEnabled(false),
		settings.PutIsStatusBarEnabled(false),
		settings.PutAreDevToolsEnabled(os.Getenv("HAPPYNOTE_DEBUG") != ""),
		w.view.PutIsGeneralAutofillEnabled(false),
		w.view.PutIsPasswordAutosaveEnabled(false),
	} {
		if err != nil {
			log.Print("window: ", err)
		}
	}
	w.ready = true
	// The library turns this off and offers PutRasterizationScale instead, which
	// passes the address of the number in place of the number.
	if c := w.view.GetController().GetICoreWebView2Controller3(); c != nil {
		if err := c.PutShouldDetectMonitorScaleChanges(true); err != nil {
			log.Print("window: ", err)
		}
	}
	w.paint()
	w.resize()
	w.view.Navigate(o.URL)
	w.focus()
	return w, nil
}

func (w *Window) lookFile() string { return filepath.Join(w.options.Data, "window.json") }

func (w *Window) create() error {
	call(user32, "SetProcessDpiAwarenessContext", ^uintptr(3)) // per monitor, version 2
	var module windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &module); err != nil {
		return err
	}
	class, _ := windows.UTF16PtrFromString("HappyNote")
	title, _ := windows.UTF16PtrFromString(w.options.Title)
	icon := call(user32, "LoadIconW", uintptr(module), 1) // from the program file
	cursor := call(user32, "LoadCursorW", 0, 32512)
	wc := struct {
		Size, Style                        uint32
		Proc                               uintptr
		ClassExtra, WindowExtra            int32
		Instance, Icon, Cursor, Background uintptr
		Menu, Class                        *uint16
		SmallIcon                          uintptr
	}{Proc: windows.NewCallback(proc), Instance: uintptr(module), Icon: icon, Cursor: cursor, Class: class}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if call(user32, "RegisterClassExW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("cannot register the window class")
	}
	current = w
	const usual = uintptr(0x80000000)
	dpi := max(96, call(user32, "GetDpiForSystem"))
	w.hwnd = call(user32, "CreateWindowExW", 0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		0xCF0000, usual, usual, 1200*dpi/96, 800*dpi/96, 0, 0, uintptr(module), 0)
	if w.hwnd == 0 {
		return errors.New("cannot create the window")
	}
	w.paint()
	if p := w.look.Place; p != nil {
		p.Length = uint32(unsafe.Sizeof(*p))
		if p.Show != 3 { // open maximized or normal, never minimized
			p.Show = 1
		}
		// Windows moves the window onto a screen that is still there.
		call(user32, "SetWindowPlacement", w.hwnd, uintptr(unsafe.Pointer(p)))
	}
	show := uintptr(5)
	if w.look.Place != nil && w.look.Place.Show == 3 {
		show = 3
	}
	call(user32, "ShowWindow", w.hwnd, show)
	call(user32, "UpdateWindow", w.hwnd)
	return nil
}

// paint gives the frame, and the page before it has loaded, the theme's color.
func (w *Window) paint() {
	dark, shade := int32(0), uint8(0xFF)
	if w.look.Dark {
		dark, shade = 1, 0x1E
	}
	call(dwmapi, "DwmSetWindowAttribute", w.hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	old := w.brush
	w.brush = call(gdi32, "CreateSolidBrush", uintptr(shade)<<16|uintptr(shade)<<8|uintptr(shade))
	call(user32, "SetClassLongPtrW", w.hwnd, ^uintptr(9), w.brush) // GCLP_HBRBACKGROUND, -10
	if old != 0 {
		call(gdi32, "DeleteObject", old)
	}
	if w.ready {
		if c := w.view.GetController().GetICoreWebView2Controller2(); c != nil {
			w.note("color", c.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: shade, G: shade, B: shade}))
		}
	}
}

// The library ends the whole program when one of its own methods fails. These
// calls may fail harmlessly, for example while the window is being hidden.

func (w *Window) note(what string, err error) {
	if err != nil {
		log.Printf("window: %s: %v", what, err)
	}
}

func (w *Window) resize() {
	var r edge.Rect
	if call(user32, "GetClientRect", w.hwnd, uintptr(unsafe.Pointer(&r))) != 0 {
		w.note("resize", w.view.GetController().PutBounds(r))
	}
}

func (w *Window) focus() {
	if call(user32, "IsWindowVisible", w.hwnd) != 0 && call(user32, "IsIconic", w.hwnd) == 0 {
		w.note("focus", w.view.GetController().MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC))
	}
}

// Run handles the window until it is closed.
func (w *Window) Run() {
	var m struct {
		Window         uintptr
		Message        uint32
		WParam, LParam uintptr
		Time           uint32
		Point          point
		_              uint32
	}
	for int32(call(user32, "GetMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0)) > 0 {
		call(user32, "TranslateMessage", uintptr(unsafe.Pointer(&m)))
		call(user32, "DispatchMessageW", uintptr(unsafe.Pointer(&m)))
	}
}

// Show brings the window to the front. It may be called from any goroutine.
func (w *Window) Show() { call(user32, "PostMessageW", w.hwnd, wmShow, 0, 0) }

func proc(hwnd, msg, wp, lp uintptr) uintptr {
	if w := current; w != nil && w.hwnd == hwnd && w.handle(uint32(msg), wp, lp) {
		return 0
	}
	return call(user32, "DefWindowProcW", hwnd, msg, wp, lp)
}

func (w *Window) handle(msg uint32, wp, lp uintptr) bool {
	switch msg {
	case wmMinMax:
		info := (*struct{ Reserved, MaxSize, MaxPosition, MinTrack, MaxTrack point })(pointer(lp))
		dpi := int32(max(96, call(user32, "GetDpiForWindow", w.hwnd)))
		info.MinTrack = point{480 * dpi / 96, 360 * dpi / 96}
		return true
	case wmShow:
		if call(user32, "IsIconic", w.hwnd) != 0 {
			call(user32, "ShowWindow", w.hwnd, 9)
		}
		call(user32, "SetForegroundWindow", w.hwnd)
		return true
	case wmEnd:
		w.end()
		return true
	case wmDestroy:
		call(user32, "PostQuitMessage", 0)
		return true
	case wmClose:
		w.close()
		return true
	}
	if !w.ready {
		return false
	}
	switch msg {
	case wmMove, wmMoving:
		w.view.NotifyParentWindowPositionChanged()
	case wmSize:
		if wp == 1 { // minimized: let the page rest
			w.view.Hide()
		} else {
			w.view.Show()
			w.resize()
		}
		return true
	case wmSetFocus:
		if !w.closing {
			w.focus()
		}
		return true
	case wmDPIChanged:
		r := (*rect)(pointer(lp))
		call(user32, "SetWindowPos", w.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x14)
		return true
	case wmTimer:
		if wp == closeTimer {
			w.end()
			return true
		}
	}
	return false
}

// pointer turns a message parameter into the pointer it is.
func pointer(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

// close hides the window at once, then gives the page a moment to save.
func (w *Window) close() {
	if w.closing {
		return
	}
	w.closing = true
	p := placement{}
	p.Length = uint32(unsafe.Sizeof(p))
	if call(user32, "GetWindowPlacement", w.hwnd, uintptr(unsafe.Pointer(&p))) != 0 {
		if p.Show == 2 && p.Flags&2 != 0 { // minimized from maximized
			p.Show = 3
		}
		w.look.Place = &p
	}
	w.keepLook()
	call(user32, "ShowWindow", w.hwnd, 0)
	if !w.ready {
		w.end()
		return
	}
	call(user32, "SetTimer", w.hwnd, closeTimer, 5000, 0)
	if w.page == nil { // it never started
		w.end()
		return
	}
	err := w.page.ExecuteScript("window.happyClose?.()", nil)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		w.note("save before closing", err)
		w.end()
	}
}

func (w *Window) end() {
	call(user32, "KillTimer", w.hwnd, closeTimer)
	w.view.ShuttingDown()
	call(user32, "DestroyWindow", w.hwnd)
}

func (w *Window) keepLook() {
	if raw, err := json.Marshal(w.look); err == nil {
		os.WriteFile(w.lookFile(), raw, 0o600)
	}
}

func (w *Window) message(raw string) {
	var m struct {
		Title *string
		Dark  *bool
		Link  string
		Saved bool
	}
	if json.Unmarshal([]byte(raw), &m) != nil {
		return
	}
	if m.Title != nil {
		t, _ := windows.UTF16PtrFromString(*m.Title)
		call(user32, "SetWindowTextW", w.hwnd, uintptr(unsafe.Pointer(t)))
	}
	if m.Dark != nil && *m.Dark != w.look.Dark {
		w.look.Dark = *m.Dark
		w.paint()
		w.keepLook()
	}
	if m.Link != "" {
		go w.options.Link(m.Link)
	}
	if m.Saved && w.closing { // the library still uses the page after this returns
		call(user32, "PostMessageW", w.hwnd, wmEnd, 0, 0)
	}
}

// failed loads the page again after its process broke down.
func (w *Window) failed(_ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
	kind, err := args.GetProcessFailedKind()
	log.Printf("window: browser process failed: %d %v", kind, err)
	switch kind {
	case edge.COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED:
		if !w.closing {
			Tell("显示界面的进程意外退出。笔记已经保存，请重新打开。")
		}
		w.closing = true
		call(user32, "PostMessageW", w.hwnd, wmEnd, 0, 0)
	case edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED:
		if w.crashes++; w.crashes > 5 {
			Tell(fmt.Sprintf("界面反复出错（%d 次）。笔记已经保存，请重新打开。", w.crashes))
			w.closing = true
			call(user32, "PostMessageW", w.hwnd, wmEnd, 0, 0)
			return
		}
		w.view.Navigate(w.options.URL)
	}
}
