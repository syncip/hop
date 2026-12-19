//go:build !windows

package client

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func hide(c *exec.Cmd) *exec.Cmd { return c }

func cornerPosition(w, h int) (int, int, bool) { return 0, 0, false }

func autostartFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart", "wurmloch.desktop")
}

func AutostartEnabled() bool {
	_, err := os.Stat(autostartFile())
	return err == nil
}

func SetAutostart(on bool) error {
	p := autostartFile()
	if !on {
		err := os.Remove(p)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Wurmloch
Comment=Geteilte Zwischenablage
Exec=%s tray
Icon=wurmloch
Terminal=false
X-GNOME-Autostart-enabled=true
`, exe)
	return os.WriteFile(p, []byte(content), 0o644)
}
