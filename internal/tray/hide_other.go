//go:build !windows

package tray

import "os/exec"

func hideCmd(c *exec.Cmd) {}
