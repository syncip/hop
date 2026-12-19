package hotkey

import "testing"

func TestParse(t *testing.T) {
	for in, want := range map[string]string{"strg+alt+c": "Strg+Alt+C", "Ctrl + Shift + V": "Strg+Umschalt+V", "Win+Alt+F8": "Alt+Win+F8", "Alt+Leertaste": "Alt+Leertaste"} {
		c, err := Parse(in)
		if err != nil || c.Text != want {
			t.Errorf("%q: %q %v", in, c.Text, err)
		}
	}
	for _, bad := range []string{"C", "Shift+C", "Strg+", "Strg+Ä", "Foo+C"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}
