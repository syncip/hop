package client

import (
	"fmt"
	"github.com/syncip/hop/internal/popup"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// OpenURL opens a URL in the default browser.
func OpenURL(u string) error {
	switch runtime.GOOS {
	case "windows":
		return hide(exec.Command("rundll32", "url.dll,FileProtocolHandler", u)).Start()
	case "darwin":
		return exec.Command("open", u).Start()
	default:
		return exec.Command("xdg-open", u).Start()
	}
}

// Window sizes (device-independent pixels): docked = only the items, full = everything.
const (
	dockW, dockH = 430, 470
	fullW, fullH = 1040, 720
)

// OpenAppWindow opens a URL as a small standalone app window (Edge/Chrome --app)
// in the lower right corner, falling back to the default browser.
func OpenAppWindow(u string, appW, appH int) error {
	var browsers []string
	switch runtime.GOOS {
	case "windows":
		browsers = []string{
			filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
			filepath.Join(os.Getenv("LOCALAPPDATA"), `Google\Chrome\Application\chrome.exe`),
		}
	case "linux":
		for _, b := range []string{"chromium", "chromium-browser", "google-chrome", "microsoft-edge"} {
			if p, err := exec.LookPath(b); err == nil {
				browsers = append(browsers, p)
			}
		}
	}
	for _, p := range browsers {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		args := []string{"--app=" + u, fmt.Sprintf("--window-size=%d,%d", appW, appH), "--no-first-run", "--no-default-browser-check"}
		// A separate profile keeps the window small and independent of the normal browser
		// (otherwise --window-size is ignored when the browser is already running).
		if dir, err := os.UserCacheDir(); err == nil {
			// big windows get their own profile, so the browser cannot reuse the size of a small one
			profile := "window"
			if appW > 600 {
				profile = "menu"
			}
			args = append(args, "--user-data-dir="+filepath.Join(dir, "hop", profile))
		}
		// small windows sit in the lower right corner, big ones where the browser puts them
		if x, y, ok := cornerPosition(appW, appH); ok && appW <= 600 {
			args = append(args, fmt.Sprintf("--window-position=%d,%d", x, y))
		}
		return hide(exec.Command(p, args...)).Start()
	}
	return OpenURL(u)
}

// OpenClientWindow opens the hop web UI for this client. The window uses the
// client's own device id, so it counts as the same device. dock = compact view
// with just the items and the online count.
func OpenClientWindow(c *Config, dock bool) error {
	q := url.Values{}
	q.Set("key", c.Key)
	q.Set("device", c.DeviceID)
	q.Set("name", c.DeviceName)
	q.Set("platform", runtime.GOOS)
	w, h := fullW, fullH
	q.Set("dock", "0")
	if dock {
		q.Set("dock", "1")
		w, h = dockW, dockH
	}
	return OpenAppWindow(c.Server+"/#"+q.Encode(), w, h)
}

// ClientURL is the address of the hop web UI for this client (with the key and the
// device id in the hash, so the page counts as this device). extra adds hash values.
func ClientURL(c *Config, extra url.Values) string {
	q := url.Values{}
	q.Set("key", c.Key)
	q.Set("device", c.DeviceID)
	q.Set("name", c.DeviceName)
	q.Set("platform", runtime.GOOS)
	for k, v := range extra {
		q[k] = v
	}
	return c.Server + "/#" + q.Encode()
}

// OpenMenuWindow opens the big hop window (all features), optionally on a tab.
func OpenMenuWindow(c *Config, tab string) error {
	x := url.Values{"dock": {"0"}}
	if tab != "" {
		x.Set("tab", tab)
	}
	return OpenAppWindow(ClientURL(c, x), fullW, fullH)
}

// RevealFile shows a file in the file manager.
func RevealFile(path string) error {
	switch runtime.GOOS {
	case "windows":
		return hide(exec.Command("explorer", "/select,", path)).Start()
	case "darwin":
		return exec.Command("open", "-R", path).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(path)).Start()
	}
}

// Notify shows a desktop notification (best effort).
func Notify(title, msg string) {
	switch runtime.GOOS {
	case "windows":
		notifyWindows(title, msg)
	case "linux":
		if p, err := exec.LookPath("notify-send"); err == nil {
			_ = exec.Command(p, "-a", "hop", "-i", "edit-paste", title, msg).Start()
		}
	}
}

// NotifyClip shows a short, silent popup about a clipboard sync. A new popup
// replaces the previous one instead of piling up in the notification center.
func NotifyClip(title, msg string) {
	switch runtime.GOOS {
	case "windows":
		// own small popup window (no PowerShell, no entry in the notification center)
		if !popup.Show(title, msg) {
			notifyWindowsOpts(title, msg, true)
		}
	case "linux":
		if p, err := exec.LookPath("notify-send"); err == nil {
			_ = exec.Command(p, "-a", "hop", "-i", "edit-paste", "-t", "3000", "-u", "low",
				"-h", "string:x-canonical-private-synchronous:hop-clip", "-h", "int:transient:1", title, msg).Start()
		}
	}
}

// Snippet shortens text to one line for popups.
func Snippet(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return text
}

// toastID is the sender of Windows notifications. Until RegisterToasts has run it is
// PowerShell, which always exists.
var toastID = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`

func notifyWindows(title, msg string) { notifyWindowsOpts(title, msg, false) }

func notifyWindowsOpts(title, msg string, clip bool) {
	audio, extra := "", ""
	if clip {
		audio = "<audio silent='true'/>"
		extra = "$n.Tag = 'clip'; $n.Group = 'hop'; $n.ExpirationTime = [DateTimeOffset]::Now.AddSeconds(30)\n"
	}
	ps := fmt.Sprintf(`[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$t = [Security.SecurityElement]::Escape(%s); $m = [Security.SecurityElement]::Escape(%s)
$x.LoadXml("<toast duration='short'><visual><binding template='ToastGeneric'><text>$t</text><text>$m</text></binding></visual>%s</toast>")
$n = [Windows.UI.Notifications.ToastNotification]::new($x)
%s[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier(%s).Show($n)`,
		psQuote(title), psQuote(msg), audio, extra, psQuote(toastID))
	_ = hide(exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)).Start()
}

func psQuote(s string) string {
	out := "'"
	for _, r := range s {
		if r == '\'' {
			out += "''"
		} else {
			out += string(r)
		}
	}
	return out + "'"
}
