//go:build !windows

// Package popup shows a short notice drawn by hop itself (Windows only; other
// systems use their notification service instead).
package popup

// Show is not supported here; callers fall back to desktop notifications.
func Show(title, body string) bool { return false }

// OnClick is a no-op outside Windows.
func OnClick(f func()) {}
