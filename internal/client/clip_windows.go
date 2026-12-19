//go:build windows

package client

import (
	"syscall"
	"unsafe"
)

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	procRegisterClipboardFormatW = user32.NewProc("RegisterClipboardFormatW")
	procIsClipboardFormatAvail   = user32.NewProc("IsClipboardFormatAvailable")
	sensitiveFormats             []uintptr
)

func init() {
	// Formats set by password managers (KeePass, Bitwarden, 1Password, ...) and by
	// apps that opt out of clipboard history/cloud clipboard.
	for _, name := range []string{"ExcludeClipboardContentFromMonitorProcessing", "Clipboard Viewer Ignore"} {
		p, _ := syscall.UTF16PtrFromString(name)
		if id, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p))); id != 0 {
			sensitiveFormats = append(sensitiveFormats, id)
		}
	}
}

func windowsClipboardSensitive() bool {
	for _, f := range sensitiveFormats {
		if r, _, _ := procIsClipboardFormatAvail.Call(f); r != 0 {
			return true
		}
	}
	return false
}
