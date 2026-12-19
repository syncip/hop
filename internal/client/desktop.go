package client

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// OpenAppWindow opens a URL as a standalone app window (Edge/Chrome --app) if possible.
func OpenAppWindow(u string) error {
	if runtime.GOOS == "windows" {
		for _, p := range []string{
			filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
			filepath.Join(os.Getenv("LOCALAPPDATA"), `Google\Chrome\Application\chrome.exe`),
		} {
			if _, err := os.Stat(p); err == nil {
				return hide(exec.Command(p, "--app="+u)).Start()
			}
		}
	} else if runtime.GOOS == "linux" {
		for _, b := range []string{"chromium", "chromium-browser", "google-chrome", "microsoft-edge"} {
			if p, err := exec.LookPath(b); err == nil {
				return exec.Command(p, "--app="+u).Start()
			}
		}
	}
	return OpenURL(u)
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
			_ = exec.Command(p, "-a", "Wurmloch", "-i", "edit-paste", title, msg).Start()
		}
	}
}

func notifyWindows(title, msg string) {
	ps := fmt.Sprintf(`[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$t = [Security.SecurityElement]::Escape(%s); $m = [Security.SecurityElement]::Escape(%s)
$x.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$t</text><text>$m</text></binding></visual></toast>")
$n = [Windows.UI.Notifications.ToastNotification]::new($x)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show($n)`,
		psQuote(title), psQuote(msg))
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
