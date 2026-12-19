//go:build windows

package tray

import (
	"os/exec"
	"syscall"
)

func hideCmd(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
