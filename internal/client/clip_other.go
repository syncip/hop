//go:build !windows

package client

func windowsClipboardSensitive() bool { return false }
