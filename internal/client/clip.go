package client

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/atotto/clipboard"
)

// ReadClipboard returns the current text of the system clipboard.
func ReadClipboard() (string, error) { return clipboard.ReadAll() }

// WriteClipboard sets the text of the system clipboard.
func WriteClipboard(s string) error { return clipboard.WriteAll(s) }

// ClipboardAvailable reports whether a clipboard backend exists (on Linux: xclip, xsel or wl-clipboard).
func ClipboardAvailable() bool { return !clipboard.Unsupported }

// ClipboardIsSensitive reports whether the current clipboard content was marked by a
// password manager as "do not sync / do not keep in history". Such content is never sent.
func ClipboardIsSensitive() bool {
	if runtime.GOOS == "windows" {
		return windowsClipboardSensitive()
	}
	return linuxClipboardSensitive()
}

func linuxClipboardSensitive() bool {
	var out []byte
	var err error
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if _, e := exec.LookPath("wl-paste"); e == nil {
			out, err = exec.Command("wl-paste", "--list-types").Output()
		}
	} else if _, e := exec.LookPath("xclip"); e == nil {
		out, err = exec.Command("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o").Output()
	}
	if err != nil || len(out) == 0 {
		return false
	}
	s := string(out)
	return strings.Contains(s, "x-kde-passwordManagerHint") || strings.Contains(s, "ExcludeClipboardContentFromMonitorProcessing")
}
