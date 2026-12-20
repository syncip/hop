//go:build windows

// Package flyout shows hop's clipboard list as a small, frameless panel above the
// taskbar – like the Windows clipboard history (Win+V). It hosts the hop web UI in
// WebView2, has rounded corners and a shadow, and hides as soon
// as another window gets the focus.
package flyout

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Msg is a message from the page (window.chrome.webview.postMessage(JSON)).
type Msg struct {
	Cmd string `json:"cmd"`           // pick, pasted, copy, download, open, menu, close
	ID  string `json:"id,omitempty"`  // item id
	URL string `json:"url,omitempty"` // for open
	Tab string `json:"tab,omitempty"` // for menu
}

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	pRegisterClassExW         = user32.NewProc("RegisterClassExW")
	pCreateWindowExW          = user32.NewProc("CreateWindowExW")
	pDefWindowProcW           = user32.NewProc("DefWindowProcW")
	pGetMessageW              = user32.NewProc("GetMessageW")
	pTranslateMessage         = user32.NewProc("TranslateMessage")
	pDispatchMessageW         = user32.NewProc("DispatchMessageW")
	pPostMessageW             = user32.NewProc("PostMessageW")
	pShowWindow               = user32.NewProc("ShowWindow")
	pSetWindowPos             = user32.NewProc("SetWindowPos")
	pSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	pGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pGetClassNameW            = user32.NewProc("GetClassNameW")
	pIsWindow                 = user32.NewProc("IsWindow")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pSystemParametersInfoW    = user32.NewProc("SystemParametersInfoW")
	pGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	pLoadCursorW              = user32.NewProc("LoadCursorW")
	pAttachThreadInput        = user32.NewProc("AttachThreadInput")
	pGetCurrentThreadId       = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentThreadId")
	pDwmSetWindowAttribute    = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	wmSize       = 0x0005
	wmActivate   = 0x0006
	wmClose      = 0x0010
	wmApp        = 0x8000
	wmRun        = wmApp + 7
	wsPopup      = 0x80000000
	wsClipChild  = 0x02000000
	wsExToolWin  = 0x00000080
	wsExTopmost  = 0x00000008
	swHide       = 0
	swShow       = 5
	hwndTopmost  = ^uintptr(0)
	swpShowWin   = 0x0040
	baseW, baseH = 380, 580
	margin       = 12
)

var debug = os.Getenv("HOP_FLYOUT_DEBUG") != ""

type rect struct{ Left, Top, Right, Bottom int32 }

type msgT struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

type wndClassEx struct {
	size                uint32
	style               uint32
	wndProc             uintptr
	clsExtra, wndExtra  int32
	instance            windows.Handle
	icon, cursor, bg    uintptr
	menuName, className *uint16
	iconSm              uintptr
}

var (
	mu       sync.Mutex
	started  bool
	failed   error
	hwnd     uintptr
	web      *edge.Chromium
	queue    []func()
	handler  func(Msg)
	url      string
	prev     uintptr   // window that was active before the flyout opened
	hiddenAt time.Time // last automatic hide (focus lost)
	shownAt  time.Time
	ready    = make(chan error, 1)
)

// Available reports whether the WebView2 runtime can be used (it ships with Windows 11
// and current Windows 10).
func Available() bool {
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, p := range []string{
			`SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`,
			`SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`,
		} {
			if k, err := registry.OpenKey(root, p, registry.QUERY_VALUE); err == nil {
				v, _, err := k.GetStringValue("pv")
				k.Close()
				if err == nil && v != "" && v != "0.0.0.0" {
					return true
				}
			}
		}
	}
	return false
}

// OnMessage sets the function that handles messages from the page.
func OnMessage(f func(Msg)) {
	mu.Lock()
	handler = f
	mu.Unlock()
}

// Toggle shows the flyout with the given page (loaded once, kept alive between
// openings so the list stays live) or hides it when it is open.
func Toggle(pageURL string) error {
	if err := start(); err != nil {
		return err
	}
	run(func() {
		if visible() {
			hide()
			return
		}
		// the click on the tray icon took the focus away from the flyout a moment ago
		if time.Since(hiddenAt) < 400*time.Millisecond {
			return
		}
		if pageURL != url {
			url = pageURL
			web.Navigate(pageURL)
		}
		show()
	})
	return nil
}

// Preload creates the (hidden) flyout and loads the page, so the first opening is instant.
func Preload(pageURL string) error {
	if err := start(); err != nil {
		return err
	}
	run(func() {
		if pageURL != url {
			url = pageURL
			web.Navigate(pageURL)
		}
	})
	return nil
}

// Hide closes the flyout.
func Hide() { run(hide) }

// Eval runs JavaScript in the page.
func Eval(js string) { run(func() { web.Eval(js) }) }

// PasteTarget returns the window that was active before the flyout opened, if it
// is a normal application window (not the taskbar or hop itself).
func PasteTarget() uintptr {
	mu.Lock()
	defer mu.Unlock()
	return prev
}

// Activate brings a window to the front (used to paste into it).
func Activate(w uintptr) bool {
	if r, _, _ := pIsWindow.Call(w); r == 0 {
		return false
	}
	fg, _, _ := pGetForegroundWindow.Call()
	cur, _, _ := pGetCurrentThreadId.Call()
	other, _, _ := pGetWindowThreadProcessId.Call(fg, 0)
	if other != 0 && other != cur {
		pAttachThreadInput.Call(cur, other, 1)
		defer pAttachThreadInput.Call(cur, other, 0)
	}
	r, _, _ := pSetForegroundWindow.Call(w)
	return r != 0
}

func run(f func()) {
	mu.Lock()
	queue = append(queue, f)
	h := hwnd
	mu.Unlock()
	if h != 0 {
		pPostMessageW.Call(h, wmRun, 0, 0)
	}
}

func start() error {
	mu.Lock()
	if started {
		mu.Unlock()
		return failed
	}
	started = true
	mu.Unlock()
	go loop()
	err := <-ready
	mu.Lock()
	failed = err
	mu.Unlock()
	return err
}

func loop() {
	runtime.LockOSThread()
	// WebView2 needs a single-threaded COM apartment on its thread
	windows.NewLazySystemDLL("ole32.dll").NewProc("CoInitializeEx").Call(0, 2)
	inst, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	cls, _ := windows.UTF16PtrFromString("hopFlyout")
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	bgColor := uintptr(0xf3f3f3)
	if dark() {
		bgColor = 0x202020
	}
	brush, _, _ := windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(bgColor)
	wc := wndClassEx{wndProc: windows.NewCallback(wndProc), instance: windows.Handle(inst), cursor: cursor, className: cls, bg: brush}
	wc.size = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	title, _ := windows.UTF16PtrFromString("hop")
	h, _, _ := pCreateWindowExW.Call(wsExToolWin|wsExTopmost, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		wsPopup|wsClipChild, 0, 0, baseW, baseH, 0, 0, inst, 0)
	if h == 0 {
		ready <- errors.New("Fenster konnte nicht erstellt werden")
		return
	}
	style(h)
	place(h)

	w := edge.NewChromium()
	if dir, err := os.UserCacheDir(); err == nil {
		w.DataPath = filepath.Join(dir, "hop", "flyout")
	}
	w.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)
	w.MessageCallback = func(s string) {
		var m Msg
		if json.Unmarshal([]byte(s), &m) != nil || m.Cmd == "" {
			return
		}
		mu.Lock()
		f := handler
		mu.Unlock()
		if f != nil {
			go f(m)
		}
	}
	if !w.Embed(h) {
		ready <- errors.New("WebView2 nicht verfügbar")
		return
	}
	if c := w.GetController(); c != nil {
		if c2 := c.GetICoreWebView2Controller2(); c2 != nil {
			// same color as the page, so there is no white flash while it loads
			bg := edge.COREWEBVIEW2_COLOR{A: 255, R: 0xf3, G: 0xf3, B: 0xf3}
			if dark() {
				bg = edge.COREWEBVIEW2_COLOR{A: 255, R: 0x20, G: 0x20, B: 0x20}
			}
			_ = c2.PutDefaultBackgroundColor(bg)
		}
	}
	if s, err := w.GetSettings(); err == nil {
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutAreDevToolsEnabled(os.Getenv("HOP_DEVTOOLS") != "")
		_ = s.PutIsStatusBarEnabled(false)
	}
	w.Resize()
	_ = w.Show()
	mu.Lock()
	hwnd, web = h, w
	mu.Unlock()
	ready <- nil

	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func wndProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case wmRun:
		mu.Lock()
		q := queue
		queue = nil
		mu.Unlock()
		for _, f := range q {
			f()
		}
		return 0
	case wmSize:
		if web != nil {
			web.Resize()
		}
	case wmActivate:
		if debug {
			println("WM_ACTIVATE", wp&0xFFFF, lp, ownWindow(lp))
		}
		if wp&0xFFFF == 0 && !ownWindow(lp) && os.Getenv("HOP_FLYOUT_PIN") == "" { // lost the focus to another program
			if time.Since(shownAt) < 600*time.Millisecond {
				// right after opening, the taskbar (tray click) may still grab the focus
				go func() {
					time.Sleep(50 * time.Millisecond)
					run(func() { Activate(hwnd); web.Focus() })
				}()
				break
			}
			hiddenAt = time.Now()
			hide()
		}
	case wmClose:
		hide()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(h, uintptr(msg), wp, lp)
	return r
}

// ownWindow: the file dialog of the page and similar windows belong to hop itself.
func ownWindow(w uintptr) bool {
	if w == 0 {
		return false
	}
	var pid uint32
	pGetWindowThreadProcessId.Call(w, uintptr(unsafe.Pointer(&pid)))
	return pid == uint32(os.Getpid())
}

func visible() bool {
	r, _, _ := pIsWindowVisible.Call(hwnd)
	return r != 0
}

func show() {
	fg, _, _ := pGetForegroundWindow.Call()
	mu.Lock()
	prev = 0
	if fg != 0 && fg != hwnd && !ownWindow(fg) && !shellWindow(fg) {
		prev = fg
	}
	mu.Unlock()
	place(hwnd)
	shownAt = time.Now()
	pSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, 0x1|0x2|swpShowWin) // NOSIZE|NOMOVE
	pShowWindow.Call(hwnd, swShow)
	ok := Activate(hwnd)
	if debug {
		var r rect
		user32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r)))
		println("show: activated", ok, "prev", prev, "rect", r.Left, r.Top, r.Right, r.Bottom, "visible", visible())
	}
	web.Resize()
	_ = web.Show()
	web.Focus()
	web.Eval("window.hopShown && window.hopShown()")
}

func hide() {
	if hwnd != 0 && visible() {
		pShowWindow.Call(hwnd, swHide)
		if web != nil {
			web.Eval("window.hopHidden && window.hopHidden()")
		}
	}
}

func shellWindow(w uintptr) bool {
	buf := make([]uint16, 64)
	pGetClassNameW.Call(w, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	switch windows.UTF16ToString(buf) {
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "NotifyIconOverflowWindow", "TopLevelWindowForOverflowXamlIsland",
		"Windows.UI.Core.CoreWindow", "Progman", "WorkerW", "XamlExplorerHostIslandWindow":
		return true
	}
	return false
}

// style: no title bar, rounded corners and a shadow, like the Windows 11 flyouts.
func style(h uintptr) {
	set := func(attr uint32, v uint32) {
		pDwmSetWindowAttribute.Call(h, uintptr(attr), uintptr(unsafe.Pointer(&v)), 4)
	}
	if dark() {
		set(20, 1) // DWMWA_USE_IMMERSIVE_DARK_MODE
	}
	set(33, 2) // DWMWA_WINDOW_CORNER_PREFERENCE = round
	set(2, 2)  // DWMWA_NCRENDERING_POLICY = enabled (shadow for a popup window)
}

// place puts the flyout into the lower right corner of the work area (above the taskbar).
func place(h uintptr) {
	var wa rect
	pSystemParametersInfoW.Call(0x0030, 0, uintptr(unsafe.Pointer(&wa)), 0) // SPI_GETWORKAREA
	dpi, _, _ := pGetDpiForWindow.Call(h)
	if dpi == 0 {
		dpi = 96
	}
	sc := func(v int32) int32 { return v * int32(dpi) / 96 }
	w, hh := sc(baseW), sc(baseH)
	if max := wa.Bottom - wa.Top - 2*sc(margin); hh > max {
		hh = max
	}
	x, y := wa.Right-w-sc(margin), wa.Bottom-hh-sc(margin)
	pSetWindowPos.Call(h, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(hh), 0x4|0x10) // NOZORDER|NOACTIVATE
}

func dark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

// Visible reports whether the flyout is open.
func Visible() bool {
	mu.Lock()
	h := hwnd
	mu.Unlock()
	if h == 0 {
		return false
	}
	r, _, _ := pIsWindowVisible.Call(h)
	return r != 0
}
