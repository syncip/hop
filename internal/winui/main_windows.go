package winui

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var (
	pRegisterClassExW    = user32.NewProc("RegisterClassExW")
	pCreateWindowExW     = user32.NewProc("CreateWindowExW")
	pDefWindowProcW      = user32.NewProc("DefWindowProcW")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pPostMessageW        = user32.NewProc("PostMessageW")
	pSendMessageW        = user32.NewProc("SendMessageW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pSetWindowPos        = user32.NewProc("SetWindowPos")
	pSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	pIsIconic            = user32.NewProc("IsIconic")
	pIsWindowVisible     = user32.NewProc("IsWindowVisible")
	pGetDpiForWindow     = user32.NewProc("GetDpiForWindow")
	pGetClientRect       = user32.NewProc("GetClientRect")
	pFillRect            = user32.NewProc("FillRect")
	pLoadCursorW         = user32.NewProc("LoadCursorW")
	pCreateSolidBrush    = windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush")
	pDeleteObject        = windows.NewLazySystemDLL("gdi32.dll").NewProc("DeleteObject")
	pCoInitializeEx      = windows.NewLazySystemDLL("ole32.dll").NewProc("CoInitializeEx")
	pGetModuleHandleW    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

const (
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmSetFocus      = 0x0007
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmSettingChange = 0x001A
	wmGetMinMaxInfo = 0x0024
	wmSetIcon       = 0x0080
	wmNcActivate    = 0x0086
	wmDpiChanged    = 0x02E0
	wmRun           = 0x8000 + 7
	mainStyle       = 0x00CF0000 | 0x02000000 // WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN
	mainW, mainH    = 1080, 740
	minW, minH      = 480, 420
)

type rect struct{ Left, Top, Right, Bottom int32 }
type point struct{ X, Y int32 }

type msgT struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type wndClassEx struct {
	size                uint32
	style               uint32
	wndProc             uintptr
	clsExtra, wndExtra  int32
	instance            uintptr
	icon, cursor, bg    uintptr
	menuName, className *uint16
	iconSm              uintptr
}

// mainWin is the big hop window. It is created on first use and only hidden when
// closed, so it opens instantly and keeps its size and place.
var mainWin struct {
	mu      sync.Mutex
	started bool
	failed  error
	hwnd    uintptr
	web     *edge.Chromium
	url     string
	queue   []func()
	handler func(Msg)
}

// OnMessage sets the function that handles messages of the main window's page.
func OnMessage(f func(Msg)) {
	mainWin.mu.Lock()
	mainWin.handler = f
	mainWin.mu.Unlock()
}

// OpenMain shows the main window with a page. With reload the page is loaded even
// if the window is open with something else; otherwise an open page is kept.
func OpenMain(url string, reload bool) error {
	m := &mainWin
	m.mu.Lock()
	if !m.started {
		m.started = true
		ready := make(chan error, 1)
		go mainLoop(ready)
		m.mu.Unlock()
		err := <-ready
		m.mu.Lock()
		m.failed = err
	}
	if m.failed != nil {
		m.mu.Unlock()
		return m.failed
	}
	m.queue = append(m.queue, func() {
		if reload || m.url == "" {
			m.url = url
			m.web.Navigate(url)
		}
		showMain()
	})
	h := m.hwnd
	m.mu.Unlock()
	pPostMessageW.Call(h, wmRun, 0, 0)
	return nil
}

func showMain() {
	h := mainWin.hwnd
	cmd := uintptr(5) // SW_SHOW
	if r, _, _ := pIsIconic.Call(h); r != 0 {
		cmd = 9 // SW_RESTORE
	}
	pShowWindow.Call(h, cmd)
	pSetForegroundWindow.Call(h)
	mainWin.web.Resize()
	mainWin.web.Focus()
}

func scaled(h uintptr, v int32) int32 {
	dpi, _, _ := pGetDpiForWindow.Call(h)
	if dpi == 0 {
		dpi = 96
	}
	return v * int32(dpi) / 96
}

func mainLoop(ready chan<- error) {
	runtime.LockOSThread()
	pCoInitializeEx.Call(0, 2) // WebView2 needs a single-threaded apartment
	inst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := windows.UTF16PtrFromString("hopMain")
	title, _ := windows.UTF16PtrFromString("hop")
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	wc := wndClassEx{wndProc: windows.NewCallback(mainProc), instance: inst, cursor: cursor, className: cls}
	wc.size = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	h, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), mainStyle,
		0, 0, mainW, mainH, 0, 0, inst, 0)
	if h == 0 {
		ready <- errors.New("Fenster konnte nicht erstellt werden")
		return
	}
	// centered on the work area
	var wa rect
	pSystemParametersInfoW.Call(0x0030, 0, uintptr(unsafe.Pointer(&wa)), 0) // SPI_GETWORKAREA
	w, hh := min(scaled(h, mainW), wa.Right-wa.Left), min(scaled(h, mainH), wa.Bottom-wa.Top)
	pSetWindowPos.Call(h, 0, uintptr(wa.Left+(wa.Right-wa.Left-w)/2), uintptr(wa.Top+(wa.Bottom-wa.Top-hh)/2), uintptr(w), uintptr(hh), 0x4|0x10) // NOZORDER|NOACTIVATE
	Style(h, Acrylic)
	pSendMessageW.Call(h, wmSetIcon, 0, Icon(int(scaled(h, 16))))
	pSendMessageW.Call(h, wmSetIcon, 1, Icon(int(scaled(h, 32))))

	web, err := NewWeb(h, "main", func(msg Msg) {
		switch msg.Cmd {
		case "retry":
			mainWin.web.Navigate(mainWin.url)
			return
		case "close": // Esc on the offline page
			return
		}
		mainWin.mu.Lock()
		f := mainWin.handler
		mainWin.mu.Unlock()
		if f != nil {
			go f(msg)
		}
	})
	if err != nil {
		ready <- err
		return
	}
	mainWin.mu.Lock()
	mainWin.hwnd, mainWin.web = h, web
	mainWin.mu.Unlock()
	ready <- nil

	var m msgT
	for {
		if r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// Erase paints the window's background (WM_ERASEBKGND).
func Erase(h, dc uintptr) {
	var r rect
	pGetClientRect.Call(h, uintptr(unsafe.Pointer(&r)))
	b, _, _ := pCreateSolidBrush.Call(uintptr(Background()))
	pFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), b)
	pDeleteObject.Call(b)
}

func mainProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	web := mainWin.web
	switch msg {
	case wmRun:
		mainWin.mu.Lock()
		q := mainWin.queue
		mainWin.queue = nil
		mainWin.mu.Unlock()
		for _, f := range q {
			f()
		}
		return 0
	case wmEraseBkgnd:
		Erase(h, wp)
		return 1
	case wmSize:
		if web != nil {
			web.Resize()
		}
	case wmMove:
		if web != nil {
			_ = web.NotifyParentWindowPositionChanged()
		}
	case wmNcActivate:
		wp = 1 // Windows would replace the glass with a plain color in the background
	case wmSetFocus:
		if web != nil {
			web.Focus()
		}
	case wmGetMinMaxInfo:
		// MINMAXINFO: reserved, max size, max position, min track size, max track size
		mm := *(**[5]point)(unsafe.Pointer(&lp))
		mm[3] = point{scaled(h, minW), scaled(h, minH)}
		return 0
	case wmDpiChanged:
		r := *(**rect)(unsafe.Pointer(&lp))
		pSetWindowPos.Call(h, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x4|0x10)
		return 0
	case wmSettingChange:
		if ThemeChanged(lp) {
			Rethemed(h, Acrylic, web, "main")
		}
	case wmClose:
		pShowWindow.Call(h, 0)
		if web != nil {
			web.Eval("window.hopHidden && window.hopHidden()")
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(h, uintptr(msg), wp, lp)
	return r
}
