package taskbar

import (
	"bytes"
	"image"
	"image/draw"
	_ "image/png"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	pRegisterClassExW         = user32.NewProc("RegisterClassExW")
	pCreateWindowExW          = user32.NewProc("CreateWindowExW")
	pDefWindowProcW           = user32.NewProc("DefWindowProcW")
	pGetMessageW              = user32.NewProc("GetMessageW")
	pTranslateMessage         = user32.NewProc("TranslateMessage")
	pDispatchMessageW         = user32.NewProc("DispatchMessageW")
	pPostMessageW             = user32.NewProc("PostMessageW")
	pShowWindow               = user32.NewProc("ShowWindow")
	pSetWindowPos             = user32.NewProc("SetWindowPos")
	pSetTimer                 = user32.NewProc("SetTimer")
	pLoadCursorW              = user32.NewProc("LoadCursorW")
	pFindWindowW              = user32.NewProc("FindWindowW")
	pFindWindowExW            = user32.NewProc("FindWindowExW")
	pGetWindow                = user32.NewProc("GetWindow")
	pGetWindowRect            = user32.NewProc("GetWindowRect")
	pGetWindowLongW           = user32.NewProc("GetWindowLongW")
	pGetClassNameW            = user32.NewProc("GetClassNameW")
	pGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	pMonitorFromWindow        = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	pTrackMouseEvent          = user32.NewProc("TrackMouseEvent")
	pSetWinEventHook          = user32.NewProc("SetWinEventHook")
	pUpdateLayeredWindow      = user32.NewProc("UpdateLayeredWindow")
	pDrawTextW                = user32.NewProc("DrawTextW")
	pCreateCompatibleDC       = gdi32.NewProc("CreateCompatibleDC")
	pDeleteDC                 = gdi32.NewProc("DeleteDC")
	pCreateDIBSection         = gdi32.NewProc("CreateDIBSection")
	pSelectObject             = gdi32.NewProc("SelectObject")
	pDeleteObject             = gdi32.NewProc("DeleteObject")
	pCreateFontW              = gdi32.NewProc("CreateFontW")
	pSetTextColor             = gdi32.NewProc("SetTextColor")
	pSetBkMode                = gdi32.NewProc("SetBkMode")
	pGdiFlush                 = gdi32.NewProc("GdiFlush")
	pDragQueryFileW           = shell32.NewProc("DragQueryFileW")
	pDragFinish               = shell32.NewProc("DragFinish")
)

const (
	wmTimer      = 0x0113
	wmMouseMove  = 0x0200
	wmLButtonDn  = 0x0201
	wmLButtonUp  = 0x0202
	wmRButtonUp  = 0x0205
	wmMButtonUp  = 0x0208
	wmDropFiles  = 0x0233
	wmMouseLeave = 0x02A3
	wmUpdate     = 0x8000 + 1
	wmObstacles  = 0x8000 + 2

	exStyle  = 0x08 | 0x10 | 0x80 | 0x80000 | 0x08000000 // TOPMOST | ACCEPTFILES | TOOLWINDOW | LAYERED | NOACTIVATE
	baseW    = 208
	edge     = 6
	flashFor = 3 * time.Second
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
	private uint32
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

var (
	mu         sync.Mutex
	started    bool
	enabled    bool
	hwnd       uintptr
	state      State
	flash      string
	flashUntil time.Time
	handlers   Handlers
	taken      []span
	takenKnown bool
	visible    atomic.Bool

	// only used by the window's own thread
	logo       image.Image
	hover      bool
	pressed    bool
	shownKey   drawKey
	kick       = make(chan struct{}, 1)
	lastFgKick time.Time
)

// drawKey is everything the picture depends on.
type drawKey struct {
	x, y, w, h     int32
	dpi            uint32
	line1, line2   string
	online, dark   bool
	hover, pressed bool
	flash          bool
}

// Supported reports whether this is Windows 11.
func Supported() bool { return windows.RtlGetVersion().BuildNumber >= 22000 }

// Start shows the display. icon is the PNG of the program icon.
func Start(icon []byte, h Handlers) {
	if !Supported() {
		return
	}
	mu.Lock()
	handlers, enabled = h, true
	first := !started
	started = true
	mu.Unlock()
	if first {
		logo, _, _ = image.Decode(bytes.NewReader(icon))
		go loop()
		go watchObstacles()
	}
	post(wmUpdate)
}

// Stop hides the display.
func Stop() {
	mu.Lock()
	enabled = false
	mu.Unlock()
	post(wmUpdate)
}

// Visible reports whether the display can be seen right now.
func Visible() bool { return visible.Load() }

// Set changes the content.
func Set(s State) {
	mu.Lock()
	state = s
	mu.Unlock()
	post(wmUpdate)
}

// Flash shows a short note such as "Gesendet" in the second line for a moment.
func Flash(note string) {
	mu.Lock()
	flash, flashUntil = note, time.Now().Add(flashFor)
	mu.Unlock()
	post(wmUpdate)
}

func post(m uintptr) {
	mu.Lock()
	h := hwnd
	mu.Unlock()
	if h != 0 {
		pPostMessageW.Call(h, m, 0, 0)
	}
}

func utf16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func loop() {
	runtime.LockOSThread()
	// exact coordinates on this thread, whatever the rest of the program uses
	if p := user32.NewProc("SetThreadDpiAwarenessContext"); p.Find() == nil {
		p.Call(^uintptr(3)) // per monitor v2
	}
	cursor, _, _ := pLoadCursorW.Call(0, 32512)
	wc := wndClassEx{wndProc: syscall.NewCallback(wndProc), className: utf16("hopTaskbar"), cursor: cursor}
	wc.size = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	h, _, _ := pCreateWindowExW.Call(exStyle, uintptr(unsafe.Pointer(wc.className)), uintptr(unsafe.Pointer(utf16("hop"))),
		0x80000000 /* WS_POPUP */, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		return
	}
	mu.Lock()
	hwnd = h
	mu.Unlock()
	pSetTimer.Call(h, 1, 250, 0)
	// Clicking the taskbar raises it above this window: put it back at once.
	pSetWinEventHook.Call(3, 3, 0, syscall.NewCallback(func(hook, event, w, obj, child, thread, t uintptr) uintptr {
		update()
		if time.Since(lastFgKick) > time.Second { // a program may have been opened or closed
			lastFgKick = time.Now()
			kickObstacles()
		}
		return 0
	}), 0, 0, 0)
	update()
	var m msgT
	for {
		if r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func kickObstacles() {
	select {
	case kick <- struct{}{}:
	default:
	}
}

func wndProc(h uintptr, m uint32, wp, lp uintptr) uintptr {
	run := func(f func()) {
		if f != nil {
			go f()
		}
	}
	mu.Lock()
	hs := handlers
	mu.Unlock()
	switch m {
	case wmTimer, wmUpdate, wmObstacles:
		update()
		return 0
	case wmMouseMove:
		if !hover {
			hover = true
			t := struct {
				size, flags uint32
				hwnd        uintptr
				hover       uint32
			}{flags: 2 /* TME_LEAVE */, hwnd: h}
			t.size = uint32(unsafe.Sizeof(t))
			pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&t)))
			update()
		}
		return 0
	case wmMouseLeave:
		hover, pressed = false, false
		update()
		return 0
	case wmLButtonDn:
		pressed = true
		update()
		return 0
	case wmLButtonUp:
		pressed = false
		update()
		run(hs.Open)
		return 0
	case wmMButtonUp:
		run(hs.Copy)
		return 0
	case wmRButtonUp:
		trayMenu()
		return 0
	case wmDropFiles:
		if files := droppedFiles(wp); len(files) > 0 && hs.Files != nil {
			go hs.Files(files)
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(h, uintptr(m), wp, lp)
	return r
}

func droppedFiles(drop uintptr) []string {
	defer pDragFinish.Call(drop)
	n, _, _ := pDragQueryFileW.Call(drop, 0xFFFFFFFF, 0, 0)
	var files []string
	for i := uintptr(0); i < n; i++ {
		l, _, _ := pDragQueryFileW.Call(drop, i, 0, 0)
		b := make([]uint16, l+1)
		pDragQueryFileW.Call(drop, i, uintptr(unsafe.Pointer(&b[0])), l+1)
		files = append(files, windows.UTF16ToString(b))
	}
	return files
}

// trayMenu opens the menu of hop's tray icon at the mouse, by telling the window of
// the tray library (fyne.io/systray) that its icon was right-clicked.
func trayMenu() {
	cls := utf16("SystrayClass")
	for w := uintptr(0); ; {
		w, _, _ = pFindWindowExW.Call(0, w, uintptr(unsafe.Pointer(cls)), 0)
		if w == 0 {
			return
		}
		var pid uint32
		pGetWindowThreadProcessId.Call(w, uintptr(unsafe.Pointer(&pid)))
		if pid == windows.GetCurrentProcessId() {
			pPostMessageW.Call(w, 0x0400+1 /* WM_USER+1 */, 0, wmRButtonUp)
			return
		}
	}
}

func windowRect(h uintptr) (r rect) {
	pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return
}

func taskbar() uintptr {
	h, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(utf16("Shell_TrayWnd"))), 0)
	return h
}

func dpiOf(h uintptr) uint32 {
	if d, _, _ := pGetDpiForWindow.Call(h); d != 0 {
		return uint32(d)
	}
	return 96
}

func monitorRect(h uintptr) rect {
	mi := struct {
		size          uint32
		monitor, work rect
		flags         uint32
	}{}
	mi.size = uint32(unsafe.Sizeof(mi))
	m, _, _ := pMonitorFromWindow.Call(h, 2)
	pGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi)))
	return mi.monitor
}

// fullscreen reports whether a video, game or presentation covers the taskbar's screen.
func fullscreen(screen rect) bool {
	f, _, _ := pGetForegroundWindow.Call()
	if f == 0 {
		return false
	}
	r := windowRect(f)
	if r.Left > screen.Left || r.Top > screen.Top || r.Right < screen.Right || r.Bottom < screen.Bottom {
		return false
	}
	if style, _, _ := pGetWindowLongW.Call(f, ^uintptr(15)); style&0x00C00000 == 0x00C00000 { // GWL_STYLE, WS_CAPTION
		return false // an ordinary maximized window
	}
	b := make([]uint16, 64)
	pGetClassNameW.Call(f, uintptr(unsafe.Pointer(&b[0])), 64)
	switch windows.UTF16ToString(b) {
	case "Progman", "WorkerW", "XamlExplorerHostIslandWindow", "Windows.UI.Core.CoreWindow", "Shell_TrayWnd":
		return false // desktop, task view, start menu
	}
	return true
}

// update brings position, visibility and picture up to date. It runs four times per
// second and does nothing but a few cheap queries if nothing has changed.
func update() {
	mu.Lock()
	h, on, st, fl, spans, known := hwnd, enabled && takenKnown, state, flash, taken, takenKnown
	if time.Now().After(flashUntil) {
		fl = ""
	}
	mu.Unlock()
	hide := func() {
		if visible.Swap(false) {
			pShowWindow.Call(h, 0)
			shownKey = drawKey{}
		}
	}
	bar := taskbar()
	if !on || !known || bar == 0 {
		hide()
		return
	}
	br, screen := windowRect(bar), monitorRect(bar)
	vis, _, _ := pIsWindowVisible.Call(bar)
	// not at the bottom, or (partly) slid out because it hides automatically
	if vis == 0 || br.Bottom > screen.Bottom+2 || br.Right-br.Left < br.Bottom-br.Top || fullscreen(screen) {
		hide()
		return
	}
	dpi := dpiOf(bar)
	s := func(v int32) int32 { return v * int32(dpi) / 96 }
	right := br.Right
	if n, _, _ := pFindWindowExW.Call(bar, 0, uintptr(unsafe.Pointer(utf16("TrayNotifyWnd"))), 0); n != 0 {
		if r := windowRect(n); r.Left > br.Left {
			right = r.Left
		}
	}
	x, ok := freeSlot(br.Left+s(8), right-s(4), s(baseW), s(8), spans)
	if !ok {
		hide()
		return
	}
	l1, l2 := lines(st, fl, time.Now())
	k := drawKey{x: x, y: br.Top, w: s(baseW), h: br.Bottom - br.Top, dpi: dpi, line1: l1, line2: l2,
		online: st.Online, dark: darkTaskbar(), hover: hover, pressed: pressed, flash: fl != ""}
	if k != shownKey {
		paint(h, k)
		shownKey = k
	}
	if !visible.Swap(true) {
		pShowWindow.Call(h, 4) // SW_SHOWNOACTIVATE
	}
	if !above(h, bar) {
		pSetWindowPos.Call(h, ^uintptr(0), 0, 0, 0, 0, 0x1|0x2|0x10) // HWND_TOPMOST, NOSIZE|NOMOVE|NOACTIVATE
	}
}

// above reports whether window h lies over the taskbar.
func above(h, bar uintptr) bool {
	for w, i := bar, 0; i < 200; i++ {
		w, _, _ = pGetWindow.Call(w, 3) // GW_HWNDPREV
		if w == h {
			return true
		}
		if w == 0 {
			break
		}
	}
	return false
}

// darkTaskbar: the taskbar follows the "Windows mode", not the "app mode".
func darkTaskbar() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("SystemUsesLightTheme")
	return err != nil || v == 0
}

// ---------------- drawing ----------------

type color struct{ r, g, b, a float64 } // 0…1, not premultiplied

// canvas is a picture with premultiplied alpha; text comes from GDI as a mask.
type canvas struct {
	w, h int
	pix  []byte // BGRA
	dc   uintptr
	mask []byte // the DIB selected into dc
}

func (c *canvas) blend(x, y int, col color, cover float64) {
	a := col.a * cover
	if a <= 0 || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	p := c.pix[4*(y*c.w+x):]
	for i, v := range [4]float64{col.b, col.g, col.r, 1} {
		p[i] = byte(math.Min(255, v*a*255+float64(p[i])*(1-a)+.5))
	}
}

func (c *canvas) roundRect(r rect, radius float64, col color) {
	cx, cy := float64(r.Left+r.Right)/2, float64(r.Top+r.Bottom)/2
	hw, hh := float64(r.Right-r.Left)/2-radius, float64(r.Bottom-r.Top)/2-radius
	for y := int(r.Top); y < int(r.Bottom); y++ {
		for x := int(r.Left); x < int(r.Right); x++ {
			dx, dy := math.Max(0, math.Abs(float64(x)+.5-cx)-hw), math.Max(0, math.Abs(float64(y)+.5-cy)-hh)
			c.blend(x, y, col, math.Max(0, math.Min(1, radius+.5-math.Hypot(dx, dy))))
		}
	}
}

func (c *canvas) text(s string, r rect, face string, px float64, weight int, col color) {
	if s == "" {
		return
	}
	clear(c.mask)
	f, _, _ := pCreateFontW.Call(uintptr(int32(-math.Round(px))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 4 /* ANTIALIASED_QUALITY */, 0, uintptr(unsafe.Pointer(utf16(face))))
	old, _, _ := pSelectObject.Call(c.dc, f)
	pSetTextColor.Call(c.dc, 0xFFFFFF)
	pSetBkMode.Call(c.dc, 1)
	u, _ := windows.UTF16FromString(s)
	pDrawTextW.Call(c.dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&r)), 0x20|0x4|0x8000|0x800) // SINGLELINE|VCENTER|END_ELLIPSIS|NOPREFIX
	pGdiFlush.Call()
	pSelectObject.Call(c.dc, old)
	pDeleteObject.Call(f)
	for y := max(0, int(r.Top)); y < min(c.h, int(r.Bottom)); y++ {
		for x := max(0, int(r.Left)); x < min(c.w, int(r.Right)); x++ {
			if m := c.mask[4*(y*c.w+x)+1]; m > 0 {
				c.blend(x, y, col, float64(m)/255)
			}
		}
	}
}

// logo draws the program icon, averaged down to size; gray while offline.
func (c *canvas) logo(x0, y0, size int, online bool) {
	if logo == nil {
		return
	}
	b := logo.Bounds()
	src := image.NewRGBA(b)
	draw.Draw(src, b, logo, b.Min, draw.Src)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var sum [4]float64
			n := 0.0
			for sy := y * b.Dy() / size; sy < max((y+1)*b.Dy()/size, y*b.Dy()/size+1); sy++ {
				for sx := x * b.Dx() / size; sx < max((x+1)*b.Dx()/size, x*b.Dx()/size+1); sx++ {
					p := src.Pix[src.PixOffset(b.Min.X+sx, b.Min.Y+sy):]
					for i := range sum {
						sum[i] += float64(p[i])
					}
					n++
				}
			}
			if sum[3] == 0 {
				continue
			}
			col := color{sum[0] / sum[3], sum[1] / sum[3], sum[2] / sum[3], sum[3] / n / 255}
			if !online {
				g := .3*col.r + .59*col.g + .11*col.b
				col = color{g, g, g, col.a * .6}
			}
			c.blend(x0+x, y0+y, col, 1)
		}
	}
}

// paint draws the display and moves it to its place in one step.
func paint(h uintptr, k drawKey) {
	bi := struct {
		size            uint32
		w, h            int32
		planes, bits    uint16
		compression     uint32
		image           uint32
		xppm, yppm      int32
		used, important uint32
		_               uint32
	}{size: 40, w: k.w, h: -k.h, planes: 1, bits: 32}
	dc, _, _ := pCreateCompatibleDC.Call(0)
	defer pDeleteDC.Call(dc)
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		return
	}
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(dc, bmp)
	defer pSelectObject.Call(dc, old)

	n := int(k.w * k.h * 4)
	c := &canvas{w: int(k.w), h: int(k.h), pix: make([]byte, n), dc: dc, mask: unsafe.Slice((*byte)(bits), n)}
	c.draw(k)
	copy(c.mask, c.pix)

	pos, size, zero := point{k.x, k.y}, point{k.w, k.h}, point{}
	blend := [4]byte{0, 0, 255, 1} // AC_SRC_OVER, opaque, AC_SRC_ALPHA
	pUpdateLayeredWindow.Call(h, 0, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&zero)), 0, uintptr(unsafe.Pointer(&blend)), 2)
}

func (c *canvas) draw(k drawKey) {
	f := float64(k.dpi) / 96
	s := func(v float64) int32 { return int32(math.Round(v * f)) }
	for i := 3; i < len(c.pix); i += 4 {
		c.pix[i] = 1 // invisible, but the mouse is caught everywhere
	}
	fg, sub, ok := color{0, 0, 0, .894}, color{0, 0, 0, .62}, color{.06, .48, .06, 1}
	fill, stroke := color{1, 1, 1, .7}, color{0, 0, 0, .06}
	if k.dark {
		fg, sub, ok = color{1, 1, 1, 1}, color{1, 1, 1, .72}, color{.42, .8, .37, 1}
		fill, stroke = color{1, 1, 1, .08}, color{1, 1, 1, .07}
	}
	if k.hover {
		if k.pressed {
			fill.a *= .6
		}
		// same shape as the hover of the taskbar buttons
		r := rect{0, s(4), k.w, k.h - s(4)}
		c.roundRect(r, 4*f, stroke)
		c.roundRect(rect{r.Left + 1, r.Top + 1, r.Right - 1, r.Bottom - 1}, 4*f-1, fill)
	}
	icon := s(20)
	c.logo(int(s(10)), int(k.h-icon)/2, int(icon), k.online)
	left, right, mid := s(40), k.w-s(8), k.h/2
	const face = "Segoe UI Variable Text"
	if k.h < s(38) { // small taskbar: one line
		t, col := k.line1, fg
		if k.flash {
			t, col = k.line2, ok
		}
		c.text(t, rect{left, 0, right, k.h}, face, 12*f, 400, col)
		return
	}
	c.text(k.line1, rect{left, mid - s(17), right, mid}, face, 12*f, 400, fg)
	if k.flash {
		c.text("\uE73E", rect{left, mid, left + s(14), mid + s(16)}, "Segoe Fluent Icons", 11*f, 400, ok)
		c.text(k.line2, rect{left + s(16), mid - s(1), right, mid + s(15)}, face, 11*f, 400, ok)
		return
	}
	c.text(k.line2, rect{left, mid - s(1), right, mid + s(15)}, face, 11*f, 400, sub)
}
