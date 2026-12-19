// Package hotkey registers system-wide keyboard shortcuts (Windows only;
// on other systems Supported() is false and bind your desktop's shortcut
// settings to the wurmloch CLI instead).
package hotkey

import (
	"errors"
	"fmt"
	"strings"
)

// Modifier bits (same values as Win32 MOD_*).
const (
	ModAlt   = 0x1
	ModCtrl  = 0x2
	ModShift = 0x4
	ModWin   = 0x8
)

// Combo is a parsed shortcut like Strg+Alt+C.
type Combo struct {
	Mods uint32
	VK   uint32
	Text string // canonical German spelling, e.g. "Strg+Alt+C"
}

var keyNames = map[string]uint32{
	"SPACE": 0x20, "LEERTASTE": 0x20, "INSERT": 0x2D, "EINFG": 0x2D, "PAUSE": 0x13,
	"HOME": 0x24, "POS1": 0x24, "END": 0x23, "ENDE": 0x23, "PAGEUP": 0x21, "BILDAUF": 0x21, "PAGEDOWN": 0x22, "BILDAB": 0x22,
}

var vkNames = map[uint32]string{0x20: "Leertaste", 0x2D: "Einfg", 0x13: "Pause", 0x24: "Pos1", 0x23: "Ende", 0x21: "BildAuf", 0x22: "BildAb"}

// Parse reads shortcuts like "Strg+Alt+C", "ctrl+shift+v", "Win+Alt+F8".
// At least one of Strg/Alt/Win is required, so normal typing is not affected.
func Parse(s string) (Combo, error) {
	var c Combo
	parts := strings.Split(strings.ReplaceAll(s, " ", ""), "+")
	if len(parts) < 2 {
		return c, errors.New("Tastenkürzel braucht eine Zusatztaste, z. B. Strg+Alt+C")
	}
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToUpper(p) {
		case "STRG", "CTRL", "CONTROL":
			c.Mods |= ModCtrl
		case "ALT":
			c.Mods |= ModAlt
		case "SHIFT", "UMSCHALT", "⇧":
			c.Mods |= ModShift
		case "WIN", "WINDOWS", "SUPER", "META":
			c.Mods |= ModWin
		default:
			return c, fmt.Errorf("unbekannte Zusatztaste %q", p)
		}
	}
	if c.Mods&(ModCtrl|ModAlt|ModWin) == 0 {
		return c, errors.New("Tastenkürzel braucht Strg, Alt oder Win")
	}
	key := strings.ToUpper(parts[len(parts)-1])
	switch {
	case len(key) == 1 && (key[0] >= 'A' && key[0] <= 'Z' || key[0] >= '0' && key[0] <= '9'):
		c.VK = uint32(key[0])
	case len(key) >= 2 && len(key) <= 3 && key[0] == 'F':
		var n int
		if _, err := fmt.Sscanf(key[1:], "%d", &n); err != nil || n < 1 || n > 24 {
			return c, fmt.Errorf("unbekannte Taste %q", parts[len(parts)-1])
		}
		c.VK = uint32(0x70 + n - 1)
	default:
		vk, ok := keyNames[key]
		if !ok {
			return c, fmt.Errorf("unbekannte Taste %q (erlaubt: A–Z, 0–9, F1–F24, Leertaste, Einfg, Pos1, Ende, BildAuf, BildAb, Pause)", parts[len(parts)-1])
		}
		c.VK = vk
	}
	var b []string
	if c.Mods&ModCtrl != 0 {
		b = append(b, "Strg")
	}
	if c.Mods&ModAlt != 0 {
		b = append(b, "Alt")
	}
	if c.Mods&ModShift != 0 {
		b = append(b, "Umschalt")
	}
	if c.Mods&ModWin != 0 {
		b = append(b, "Win")
	}
	switch {
	case c.VK >= 0x70 && c.VK <= 0x87:
		b = append(b, fmt.Sprintf("F%d", c.VK-0x70+1))
	case vkNames[c.VK] != "":
		b = append(b, vkNames[c.VK])
	default:
		b = append(b, string(rune(c.VK)))
	}
	c.Text = strings.Join(b, "+")
	return c, nil
}

// Binding is a shortcut with the function it triggers.
type Binding struct {
	Combo Combo
	Fn    func()
}
