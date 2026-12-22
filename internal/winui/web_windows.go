package winui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"github.com/syncip/hop/internal/fluent"
)

// Msg is a message from a page to the client (window.chrome.webview.postMessage(JSON)).
type Msg struct {
	Cmd string `json:"cmd"`           // pick, pasted, copy, download, open, menu, settings, close, retry
	ID  string `json:"id,omitempty"`  // item id
	URL string `json:"url,omitempty"` // for open
	Tab string `json:"tab,omitempty"` // for menu
}

// NewWeb fills a window with a WebView2 page. kind ("flyout" or "main") becomes a
// class of the page. Must run on the thread of the window.
func NewWeb(h uintptr, kind string, onMsg func(Msg)) (*edge.Chromium, error) {
	w := edge.NewChromium()
	if dir, err := os.UserCacheDir(); err == nil {
		w.DataPath = filepath.Join(dir, "hop", "flyout") // shared, so both windows know the same settings
	}
	w.MessageCallback = func(s string) {
		var m Msg
		if json.Unmarshal([]byte(s), &m) == nil && m.Cmd != "" {
			onMsg(m)
		}
	}
	w.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if navigationFailed(args) {
			w.NavigateToString(offlinePage)
		}
	}
	if !w.Embed(h) {
		return nil, errors.New("WebView2 nicht verfügbar")
	}
	w.Init(themeScript(kind))
	SetWebBackground(w)
	if s, err := w.GetSettings(); err == nil {
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutAreDevToolsEnabled(os.Getenv("HOP_DEVTOOLS") != "")
		_ = s.PutIsStatusBarEnabled(false)
		_ = s.PutIsBuiltInErrorPageEnabled(false)
		_ = s.PutAreBrowserAcceleratorKeysEnabled(false)
		_ = s.PutIsZoomControlEnabled(false)
		_ = s.PutIsSwipeNavigationEnabled(false)
	}
	w.Resize()
	_ = w.Show()
	return w, nil
}

// SetWebBackground makes the page transparent for the backdrop, or gives it the
// color of the window so nothing flashes while it loads.
func SetWebBackground(w *edge.Chromium) {
	c := w.GetController()
	if c == nil {
		return
	}
	if c2 := c.GetICoreWebView2Controller2(); c2 != nil {
		bg := edge.COREWEBVIEW2_COLOR{}
		if !HasBackdrop() {
			b := byte(Background())
			bg = edge.COREWEBVIEW2_COLOR{A: 255, R: b, G: b, B: b}
		}
		_ = c2.PutDefaultBackgroundColor(bg)
	}
}

// Rethemed updates a window and its page after the user changed the Windows theme.
func Rethemed(h uintptr, b Backdrop, w *edge.Chromium, kind string) {
	Style(h, b)
	if w == nil {
		return
	}
	SetWebBackground(w)
	w.Init(themeScript(kind)) // for pages loaded later
	w.Eval(themeScript(kind))
}

// ThemeChanged reports whether a WM_SETTINGCHANGE message is about colors.
func ThemeChanged(lp uintptr) bool {
	if lp == 0 {
		return false
	}
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&lp))) == "ImmersiveColorSet"
}

// navigationFailed: the library does not expose the fields of the event.
func navigationFailed(args *edge.ICoreWebView2NavigationCompletedEventArgs) bool {
	vtbl := *(**[6]uintptr)(unsafe.Pointer(args)) // IUnknown (3), IsSuccess, WebErrorStatus, NavigationId
	self := uintptr(unsafe.Pointer(args))
	var ok int32
	var status uint32
	_, _, _ = syscall.SyscallN(vtbl[3], self, uintptr(unsafe.Pointer(&ok)))
	_, _, _ = syscall.SyscallN(vtbl[4], self, uintptr(unsafe.Pointer(&status)))
	const canceled = 14 // e.g. replaced by another navigation or turned into a download
	return ok == 0 && status != canceled
}

// offlinePage is shown instead of the browser's error page. It tries again by itself.
var offlinePage = `<!DOCTYPE html><html lang="de"><head><meta charset="utf-8"><meta name="color-scheme" content="light dark"><style>` + fluent.CSS + `</style></head>
<body class="offline"><div><i class="fi">&#xF384;</i><h1>Keine Verbindung</h1><p>Der hop-Server ist gerade nicht erreichbar. hop verbindet sich automatisch, sobald es wieder geht.</p>
<button class="primary" id="r">Erneut versuchen</button></div>
<script>
const post = (cmd) => chrome.webview.postMessage(JSON.stringify({ cmd }));
document.getElementById("r").onclick = () => post("retry");
setInterval(() => { if (!document.hidden) post("retry"); }, 15000);
document.addEventListener("keydown", (e) => { if (e.key === "Escape") post("close"); });
</script></body></html>`
