//go:build !windows

// Package winui makes hop's windows look and behave like parts of Windows 11.
package winui

import "errors"

// Msg is a message from a page to the client.
type Msg struct {
	Cmd, ID, URL, Tab string
}

func Setup([]byte)                {}
func OnMessage(func(Msg))         {}
func OpenMain(string, bool) error { return errors.New("nicht unterstützt") }
