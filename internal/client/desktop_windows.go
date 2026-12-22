//go:build windows

package client

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	procSystemParamsInfo = user32.NewProc("SystemParametersInfoW")
	procGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
)

// cornerPosition returns the top-left position (in DIP) for a w×h window in
// the lower right corner of the primary work area (above the taskbar).
func cornerPosition(w, h int) (int, int, bool) {
	var r struct{ Left, Top, Right, Bottom int32 }
	if ok, _, _ := procSystemParamsInfo.Call(0x30 /* SPI_GETWORKAREA */, 0, uintptr(unsafe.Pointer(&r)), 0); ok == 0 {
		return 0, 0, false
	}
	dpi := uintptr(96)
	if procGetDpiForSystem.Find() == nil {
		if d, _, _ := procGetDpiForSystem.Call(); d > 0 {
			dpi = d
		}
	}
	scale := func(v int32) int { return int(int64(v) * 96 / int64(dpi)) }
	x, y := scale(r.Right)-w-12, scale(r.Bottom)-h-12
	if x < scale(r.Left) || y < scale(r.Top) {
		return 0, 0, false
	}
	return x, y, true
}

func hide(c *exec.Cmd) *exec.Cmd {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return c
}

// RegisterToasts makes Windows show notifications with the name and icon of hop.
func RegisterToasts(icon []byte) {
	const id = "syncip.hop"
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\AppUserModelId\`+id, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if k.SetStringValue("DisplayName", "hop") != nil {
		return
	}
	if dir, err := os.UserCacheDir(); err == nil {
		p := filepath.Join(dir, "hop", "hop.png")
		if os.MkdirAll(filepath.Dir(p), 0o755) == nil && os.WriteFile(p, icon, 0o644) == nil {
			_ = k.SetStringValue("IconUri", p)
		}
	}
	toastID = id
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func AutostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue("hop")
	return err == nil
}

// MigrateLegacy moves autostart and shortcuts of the former "Wurmloch" client
// (installed by script, not by the installer) over to hop.
func MigrateLegacy() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	// Updated by a v0.3 client, the program is still called wurmloch.exe: put hop.exe,
	// hop-cli.exe and hop.com next to it; autostart and shortcuts then point there and
	// the next update removes the old files.
	if strings.EqualFold(filepath.Base(exe), "wurmloch.exe") {
		_ = copyIfMissing(exe, filepath.Join(dir, "hop.exe"))
		if cli := filepath.Join(dir, "wurmloch-cli.exe"); fileExists(cli) {
			_ = copyIfMissing(cli, filepath.Join(dir, "hop-cli.exe"))
			_ = copyIfMissing(cli, filepath.Join(dir, "hop.com"))
		}
	}
	target := appExe()
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err == nil {
		_, _, errOld := k.GetStringValue("Wurmloch")
		cur, _, errNew := k.GetStringValue("hop")
		if errOld == nil || (errNew == nil && !strings.EqualFold(strings.Trim(cur, `"`), target) && strings.Contains(strings.ToLower(cur), "wurmloch")) {
			_ = k.DeleteValue("Wurmloch")
			_ = k.SetStringValue("hop", `"`+target+`"`)
		}
		k.Close()
	}
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return
	}
	for d, args := range map[string]string{
		filepath.Join(appData, `Microsoft\Windows\SendTo`):              "send",
		filepath.Join(appData, `Microsoft\Windows\Start Menu\Programs`): "",
	} {
		old := filepath.Join(d, "Wurmloch.lnk")
		if !fileExists(old) {
			continue
		}
		ps := fmt.Sprintf(`$s = (New-Object -ComObject WScript.Shell).CreateShortcut(%s); $s.TargetPath = %s; $s.Arguments = %s; $s.WorkingDirectory = %s; $s.Save()`,
			psQuote(filepath.Join(d, "hop.lnk")), psQuote(target), psQuote(args), psQuote(filepath.Dir(target)))
		if hide(exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps)).Run() == nil {
			_ = os.Remove(old)
		}
	}
}

// appExe is the GUI executable to start: hop.exe next to a legacy wurmloch.exe if present.
func appExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if strings.EqualFold(filepath.Base(exe), "wurmloch.exe") {
		if h := filepath.Join(filepath.Dir(exe), "hop.exe"); fileExists(h) {
			return h
		}
	}
	return exe
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func copyIfMissing(src, dst string) error {
	if fileExists(dst) {
		return nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o755)
}

func SetAutostart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		_ = k.DeleteValue("Wurmloch") // name before the rename to hop
		err := k.DeleteValue("hop")
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	return k.SetStringValue("hop", `"`+appExe()+`"`)
}
