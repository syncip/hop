//go:build windows

// Package popup shows a small, short-lived notice in the lower right corner of the
// screen (above the taskbar) – drawn by hop itself, without PowerShell or the
// Windows notification center. It never takes the focus; a click closes it.
package popup

import (
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/syncip/hop/internal/winui"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	pRegisterClassExW           = user32.NewProc("RegisterClassExW")
	pCreateWindowExW            = user32.NewProc("CreateWindowExW")
	pDefWindowProcW             = user32.NewProc("DefWindowProcW")
	pGetMessageW                = user32.NewProc("GetMessageW")
	pTranslateMessage           = user32.NewProc("TranslateMessage")
	pDispatchMessageW           = user32.NewProc("DispatchMessageW")
	pPostMessageW               = user32.NewProc("PostMessageW")
	pShowWindow                 = user32.NewProc("ShowWindow")
	pSetWindowPos               = user32.NewProc("SetWindowPos")
	pSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	pSetTimer                   = user32.NewProc("SetTimer")
	pKillTimer                  = user32.NewProc("KillTimer")
	pBeginPaint                 = user32.NewProc("BeginPaint")
	pEndPaint                   = user32.NewProc("EndPaint")
	pFillRect                   = user32.NewProc("FillRect")
	pDrawTextW                  = user32.NewProc("DrawTextW")
	pInvalidateRect             = user32.NewProc("InvalidateRect")
	pSystemParametersInfoW      = user32.NewProc("SystemParametersInfoW")
	pGetDpiForWindow            = user32.NewProc("GetDpiForWindow")
	pIsWindowVisible            = user32.NewProc("IsWindowVisible")
	pLoadCursorW                = user32.NewProc("LoadCursorW")
	pCreateSolidBrush           = gdi32.NewProc("CreateSolidBrush")
	pDeleteObject               = gdi32.NewProc("DeleteObject")
	pCreateFontW                = gdi32.NewProc("CreateFontW")
	pSelectObject               = gdi32.NewProc("SelectObject")
	pSetTextColor               = gdi32.NewProc("SetTextColor")
	pSetBkMode                  = gdi32.NewProc("SetBkMode")
	pDrawIconEx                 = user32.NewProc("DrawIconEx")
)

const (
	wmPaint       = 0x000F
	wmTimer       = 0x0113
	wmLButtonUp   = 0x0202
	wmApp         = 0x8000
	wmShow        = wmApp + 1
	wsPopup       = 0x80000000
	wsExTopmost   = 0x00000008
	wsExToolWin   = 0x00000080
	wsExLayered   = 0x00080000
	wsExNoActive  = 0x08000000
	swHide        = 0
	swShowNoAct   = 4
	lwaAlpha      = 0x2
	hwndTopmost   = ^uintptr(0) // (HWND)-1
	swpNoActivate = 0x0010
	swpShowWindow = 0x0040
	dtWordBreak   = 0x0010
	dtEndEllipsis = 0x8000
	dtNoPrefix    = 0x0800
	dtSingleLine  = 0x0020
	dtEditControl = 0x2000
	timerHide     = 1
	timerFade     = 2
	timerSlide    = 3
	slideFor      = 180 * time.Millisecond
	visibleFor    = 2600 * time.Millisecond
	baseW, baseH  = 360, 84
)

type rect struct{ Left, Top, Right, Bottom int32 }

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     rect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ X, Y int32 }
	private uint32
}

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

var (
	once  sync.Once
	ready = make(chan uintptr, 1)
	hwnd  uintptr
	mu    sync.Mutex
	curT  string
	curB  string
	alpha = 0
	slide struct { // position and start of the opening animation
		x, y  int32
		start time.Time
	}
	onClick func()
)

// OnClick sets what a click on the popup does besides closing it (e.g. open hop).
func OnClick(f func()) {
	mu.Lock()
	onClick = f
	mu.Unlock()
}

// Show displays title and body for a few seconds; a newer popup replaces an older one.
func Show(title, body string) bool {
	once.Do(func() { go loop() })
	h := <-ready
	ready <- h
	if h == 0 {
		return false
	}
	mu.Lock()
	curT, curB = title, body
	mu.Unlock()
	pPostMessageW.Call(h, wmShow, 0, 0)
	return true
}

func rgb(r, g, b byte) uintptr { return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16 }

func loop() {
	runtime.LockOSThread()
	cls, _ := syscall.UTF16PtrFromString("hopPopup")
	cursor, _, _ := pLoadCursorW.Call(0, 32512 /* IDC_ARROW */)
	wc := wndClassEx{lpfnWndProc: syscall.NewCallback(wndProc), lpszClassName: cls, hCursor: cursor}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	if r, _, _ := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		ready <- 0
		return
	}
	h, _, _ := pCreateWindowExW.Call(wsExTopmost|wsExToolWin|wsExLayered|wsExNoActive,
		uintptr(unsafe.Pointer(cls)), 0, wsPopup, 0, 0, baseW, baseH, 0, 0, 0, 0)
	if h == 0 {
		ready <- 0
		return
	}
	hwnd = h
	ready <- h
	var m msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func scale(h uintptr) float64 {
	if pGetDpiForWindow.Find() == nil {
		if d, _, _ := pGetDpiForWindow.Call(h); d > 0 {
			return float64(d) / 96
		}
	}
	return 1
}

func place(h uintptr) {
	s := scale(h)
	w, ht := int32(baseW*s), int32(baseH*s)
	var wa rect
	pSystemParametersInfoW.Call(0x30 /* SPI_GETWORKAREA */, 0, uintptr(unsafe.Pointer(&wa)), 0)
	m := int32(12 * s)
	x, y := wa.Right-w-m, wa.Bottom-ht-m
	pSetWindowPos.Call(h, hwndTopmost, uintptr(x), uintptr(y), uintptr(w), uintptr(ht), swpNoActivate|swpShowWindow)
	slide.x, slide.y = x, y
}

// step moves the popup in from the right edge of the screen, like Windows notifications.
func step(h uintptr) {
	t := float64(time.Since(slide.start)) / float64(slideFor)
	if t >= 1 {
		t = 1
		pKillTimer.Call(h, timerSlide)
	}
	rest := (1 - t) * (1 - t) * (1 - t)
	pSetWindowPos.Call(h, 0, uintptr(slide.x+int32(48*scale(h)*rest)), uintptr(slide.y), 0, 0, 0x1|0x4|swpNoActivate) // NOSIZE|NOZORDER
	setAlpha(h, int(255*(1-rest)))
}

func setAlpha(h uintptr, a int) {
	alpha = a
	pSetLayeredWindowAttributes.Call(h, 0, uintptr(a), lwaAlpha)
}

func wndProc(h uintptr, m uint32, wp, lp uintptr) uintptr {
	switch m {
	case wmShow:
		pKillTimer.Call(h, timerFade)
		winui.Style(h, 0)
		if v, _, _ := pIsWindowVisible.Call(h); v == 0 && winui.Animations() {
			setAlpha(h, 0)
			place(h)
			slide.start = time.Now()
			step(h)
			pSetTimer.Call(h, timerSlide, 10, 0)
		} else {
			setAlpha(h, 255)
			place(h)
		}
		pShowWindow.Call(h, swShowNoAct)
		pInvalidateRect.Call(h, 0, 1)
		pSetTimer.Call(h, timerHide, uintptr(visibleFor.Milliseconds()), 0)
		return 0
	case wmTimer:
		switch wp {
		case timerSlide:
			step(h)
		case timerHide:
			pKillTimer.Call(h, timerHide)
			pSetTimer.Call(h, timerFade, 16, 0)
		case timerFade:
			if alpha <= 20 {
				pKillTimer.Call(h, timerFade)
				pShowWindow.Call(h, swHide)
			} else {
				setAlpha(h, alpha-20)
			}
		}
		return 0
	case wmLButtonUp:
		pKillTimer.Call(h, timerHide)
		pKillTimer.Call(h, timerFade)
		pShowWindow.Call(h, swHide)
		mu.Lock()
		f := onClick
		mu.Unlock()
		if f != nil {
			go f()
		}
		return 0
	case wmPaint:
		paint(h)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(h, uintptr(m), wp, lp)
	return r
}

// Segoe UI Variable exists since Windows 11; GDI falls back to Segoe UI.
const fontFace = "Segoe UI Variable Text"

func font(size float64, weight int) uintptr {
	face, _ := syscall.UTF16PtrFromString(fontFace)
	f, _, _ := pCreateFontW.Call(uintptr(int32(-size)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1 /* DEFAULT_CHARSET */, 0, 0, 5 /* CLEARTYPE_QUALITY */, 0, uintptr(unsafe.Pointer(face)))
	return f
}

func paint(h uintptr) {
	var ps paintStruct
	dc, _, _ := pBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
	s := scale(h)
	w, ht := int32(baseW*s), int32(baseH*s)

	surface, text, sub := rgb(0xf9, 0xf9, 0xf9), rgb(0x1b, 0x1b, 0x1b), rgb(0x5f, 0x5f, 0x5f)
	if winui.Dark() {
		surface, text, sub = rgb(0x2c, 0x2c, 0x2c), rgb(0xff, 0xff, 0xff), rgb(0xcf, 0xcf, 0xcf)
	}
	bg, _, _ := pCreateSolidBrush.Call(surface)
	full := rect{0, 0, w, ht}
	pFillRect.Call(dc, uintptr(unsafe.Pointer(&full)), bg)
	pDeleteObject.Call(bg)
	size := int(32 * s)
	pDrawIconEx.Call(dc, uintptr(int32(16*s)), uintptr(int32(16*s)), winui.Icon(size), uintptr(size), uintptr(size), 0, 0, 3 /* DI_NORMAL */)

	mu.Lock()
	title, body := curT, curB
	mu.Unlock()
	pSetBkMode.Call(dc, 1 /* TRANSPARENT */)
	pad := int32(64 * s)

	ft := font(14*s, 600)
	old, _, _ := pSelectObject.Call(dc, ft)
	pSetTextColor.Call(dc, text)
	tr := rect{pad, int32(13 * s), w - int32(16*s), int32(33 * s)}
	t16, _ := syscall.UTF16FromString(title)
	pDrawTextW.Call(dc, uintptr(unsafe.Pointer(&t16[0])), uintptr(len(t16)-1), uintptr(unsafe.Pointer(&tr)), dtSingleLine|dtEndEllipsis|dtNoPrefix)

	fb := font(12*s, 400)
	pSelectObject.Call(dc, fb)
	pSetTextColor.Call(dc, sub)
	br := rect{pad, int32(34 * s), w - int32(16*s), int32(68 * s)}
	// one long text wraps; a second line (the sender) always stays visible
	flags := uintptr(dtWordBreak | dtEndEllipsis | dtNoPrefix | dtEditControl)
	lines := strings.SplitN(body, "\n", 2)
	if len(lines) == 2 {
		flags = dtSingleLine | dtEndEllipsis | dtNoPrefix
	}
	for _, l := range lines {
		l16, _ := syscall.UTF16FromString(strings.TrimSpace(l))
		pDrawTextW.Call(dc, uintptr(unsafe.Pointer(&l16[0])), uintptr(len(l16)-1), uintptr(unsafe.Pointer(&br)), flags)
		br.Top += int32(17 * s)
	}

	pSelectObject.Call(dc, old)
	pDeleteObject.Call(ft)
	pDeleteObject.Call(fb)
}
