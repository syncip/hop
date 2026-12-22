// Package winui makes hop's windows look and behave like parts of Windows 11:
// Mica and acrylic backgrounds, rounded corners, the system's accent color, light
// and dark mode, and the main window that hosts the web UI.
package winui

import (
	"encoding/binary"
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	pDwmSetWindowAttribute        = dwmapi.NewProc("DwmSetWindowAttribute")
	pDwmExtendFrameIntoClientArea = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	pCreateIconFromResourceEx     = user32.NewProc("CreateIconFromResourceEx")
	pSystemParametersInfoW        = user32.NewProc("SystemParametersInfoW")
)

// Backdrop is the system-drawn background of a window.
type Backdrop uint32

const (
	Mica    Backdrop = 2 // main windows
	Acrylic Backdrop = 3 // short-lived panels
)

const themeKey = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`

func dword(name string, def uint64) uint64 {
	k, err := registry.OpenKey(registry.CURRENT_USER, themeKey, registry.QUERY_VALUE)
	if err != nil {
		return def
	}
	defer k.Close()
	if v, _, err := k.GetIntegerValue(name); err == nil {
		return v
	}
	return def
}

// Dark reports whether apps use the dark theme.
func Dark() bool {
	if t := os.Getenv("HOP_THEME"); t != "" { // for testing
		return t == "dark"
	}
	return dword("AppsUseLightTheme", 1) == 0
}

func build() uint32 { return windows.RtlGetVersion().BuildNumber }

// HasBackdrop reports whether Windows draws Mica and acrylic (Windows 11 22H2 or
// newer, with transparency effects switched on).
func HasBackdrop() bool { return build() >= 22621 && dword("EnableTransparency", 1) != 0 }

// Animations reports whether the user wants animations in windows.
func Animations() bool {
	on := int32(1)
	pSystemParametersInfoW.Call(0x1042, 0, uintptr(unsafe.Pointer(&on)), 0) // SPI_GETCLIENTAREAANIMATION
	return on != 0
}

type rgb struct{ r, g, b byte }

func (c rgb) String() string { return fmt.Sprintf("#%02x%02x%02x", c.r, c.g, c.b) }

// accents returns the shades of the user's accent color that WinUI uses for
// surfaces and for text, in the light and in the dark theme.
func accents() (lightFill, lightText, darkFill, darkText rgb) {
	lightFill, lightText, darkFill, darkText = rgb{0, 0x67, 0xc0}, rgb{0, 0x3e, 0x92}, rgb{0x4c, 0xc2, 0xff}, rgb{0x99, 0xeb, 0xff}
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Accent`, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	// eight RGBA values: light 3, 2, 1, accent, dark 1, 2, 3, complement
	p, _, err := k.GetBinaryValue("AccentPalette")
	if err != nil || len(p) < 32 {
		return
	}
	at := func(i int) rgb { return rgb{p[4*i], p[4*i+1], p[4*i+2]} }
	return at(4), at(5), at(1), at(0)
}

// Style gives a window the current theme, rounded corners and the backdrop.
func Style(h uintptr, b Backdrop) {
	set := func(attr, v uint32) {
		pDwmSetWindowAttribute.Call(h, uintptr(attr), uintptr(unsafe.Pointer(&v)), 4)
	}
	dark := uint32(0)
	if Dark() {
		dark = 1
	}
	set(20, dark) // DWMWA_USE_IMMERSIVE_DARK_MODE
	set(33, 2)    // DWMWA_WINDOW_CORNER_PREFERENCE = round
	if b == 0 {
		return
	}
	set(2, 2) // DWMWA_NCRENDERING_POLICY = enabled (shadow for a popup window)
	if HasBackdrop() {
		m := [4]int32{-1, -1, -1, -1} // the backdrop fills the whole window
		pDwmExtendFrameIntoClientArea.Call(h, uintptr(unsafe.Pointer(&m)))
		set(38, uint32(b)) // DWMWA_SYSTEMBACKDROP_TYPE
	} else {
		m := [4]int32{}
		pDwmExtendFrameIntoClientArea.Call(h, uintptr(unsafe.Pointer(&m)))
		if build() >= 22621 {
			set(38, 1) // none
		}
	}
}

// Background is the color (0x00BBGGRR) behind the page: black lets the backdrop
// through, otherwise it is the page's own background.
func Background() uint32 {
	switch {
	case HasBackdrop():
		return 0
	case Dark():
		return 0x202020
	}
	return 0xf3f3f3
}

// themeScript tells the page (fluent.css) about the look. It also runs again when
// the user changes the theme or accent color.
func themeScript(kind string) string {
	lf, lt, df, dt := accents()
	return fmt.Sprintf(`(() => {
  const w = window.hopWin ||= { kind: %q, sheet: new CSSStyleSheet() };
  w.sheet.replaceSync(":root{--win-accent:%s;--win-accent-text:%s}@media(prefers-color-scheme:dark){:root{--win-accent:%s;--win-accent-text:%s}}");
  if (!document.adoptedStyleSheets.includes(w.sheet)) document.adoptedStyleSheets = [...document.adoptedStyleSheets, w.sheet];
  const mark = () => {
    const e = document.documentElement;
    if (!e) return false;
    e.classList.add("win", w.kind);
    e.classList.toggle("backdrop", %t);
    return true;
  };
  if (!mark()) new MutationObserver((_, o) => { if (mark()) o.disconnect(); }).observe(document, { childList: true });
})();`, kind, lf, lt, df, dt, HasBackdrop())
}

var (
	iconMu   sync.Mutex
	iconData []byte
	icons    = map[int]uintptr{}
)

// Setup sets the program icon (an .ico file) and switches the tray menu to the
// theme of Windows.
func Setup(ico []byte) {
	iconMu.Lock()
	iconData = ico
	iconMu.Unlock()
	if build() < 18362 {
		return
	}
	// Not documented, but the only way to get themed Win32 menus; used by many programs.
	ux, err := windows.LoadLibraryEx("uxtheme.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return
	}
	if p, err := windows.GetProcAddressByOrdinal(ux, 135); err == nil {
		_, _, _ = syscall.SyscallN(p, 1) // SetPreferredAppMode(AllowDark)
	}
	if p, err := windows.GetProcAddressByOrdinal(ux, 136); err == nil {
		_, _, _ = syscall.SyscallN(p) // FlushMenuThemes
	}
}

// Icon returns the program icon for the given size in pixels.
func Icon(size int) uintptr {
	iconMu.Lock()
	defer iconMu.Unlock()
	if h, ok := icons[size]; ok {
		return h
	}
	d := iconData
	if len(d) < 6 {
		return 0
	}
	// pick the smallest image that is large enough, else the largest
	best, bestW := -1, 0
	for i := 0; i < int(binary.LittleEndian.Uint16(d[4:])) && 6+16*(i+1) <= len(d); i++ {
		w := int(d[6+16*i])
		if w == 0 {
			w = 256
		}
		if best < 0 || (bestW < size && w > bestW) || (w >= size && w < bestW) {
			best, bestW = i, w
		}
	}
	if best < 0 {
		return 0
	}
	e := d[6+16*best:]
	n, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
	if uint64(off)+uint64(n) > uint64(len(d)) || n == 0 {
		return 0
	}
	h, _, _ := pCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&d[off])), uintptr(n), 1, 0x30000, uintptr(size), uintptr(size), 0)
	icons[size] = h
	return h
}
