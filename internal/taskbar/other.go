//go:build !windows

package taskbar

// Supported is false: the display exists on Windows 11 only.
func Supported() bool               { return false }
func Start(icon []byte, h Handlers) {}
func Stop()                         {}
func Visible() bool                 { return false }
func Set(s State)                   {}
func Flash(note string)             {}
