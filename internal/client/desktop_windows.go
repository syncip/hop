//go:build windows

package client

import (
	"os"
	"os/exec"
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

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func AutostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue("Wurmloch")
	return err == nil
}

func SetAutostart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		err := k.DeleteValue("Wurmloch")
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue("Wurmloch", `"`+exe+`"`)
}
