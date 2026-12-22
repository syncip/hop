//go:build !windows

// Package flyout is the Win+V-like clipboard panel; on other systems hop uses a
// normal browser app window instead.
package flyout

import (
	"errors"

	"github.com/syncip/hop/internal/winui"
)

// Msg is a message from the page.
type Msg = winui.Msg

func Available() bool       { return false }
func OnMessage(func(Msg))   {}
func Toggle(string) error   { return errors.New("nicht unterstützt") }
func Hide()                 {}
func Eval(string)           {}
func PasteTarget() uintptr  { return 0 }
func Activate(uintptr) bool { return false }
func Visible() bool         { return false }
func Preload(string) error  { return nil }
