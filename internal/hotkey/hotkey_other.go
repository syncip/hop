//go:build !windows

package hotkey

import "errors"

func Supported() bool { return false }

type Manager struct{}

func (m *Manager) Start(bindings []Binding) map[string]error { return nil }
func (m *Manager) Stop()                                     {}

func Check(c Combo) error { return errors.New("globale Tastenkürzel werden hier nicht unterstützt") }

func CopySelection() bool { return false }

func Paste() {}
