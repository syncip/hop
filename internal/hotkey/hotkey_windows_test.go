//go:build windows

package hotkey

import "testing"

func TestRegisterConflict(t *testing.T) {
	c, _ := Parse("Strg+Alt+Umschalt+F23")
	if err := Check(c); err != nil {
		t.Skip("combination in use on this machine:", err)
	}
	var m Manager
	if errs := m.Start([]Binding{{Combo: c, Fn: func() {}}}); len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := Check(c); err == nil {
		t.Fatal("second registration should fail while the first is active")
	}
	m.Stop()
	if err := Check(c); err != nil {
		t.Fatal("should be free again after Stop:", err)
	}
}
