package taskbar

import (
	"testing"
	"time"
)

func TestFreeSlot(t *testing.T) {
	for _, c := range []struct {
		name  string
		taken []span
		x     int32
		ok    bool
	}{
		{"empty", nil, 2100, true},
		{"apps far left", []span{{0, 48}, {48, 319}}, 2100, true},
		{"widgets button beside the icons", []span{{0, 319}, {2150, 2300}}, 1942, true},
		{"system icons are ignored", []span{{0, 319}, {2310, 2350}}, 2100, true},
		{"two obstacles", []span{{1900, 1960}, {2150, 2300}}, 1692, true},
		{"full taskbar", []span{{0, 2290}}, 0, false},
	} {
		x, ok := freeSlot(8, 2300, 200, 8, c.taken)
		if x != c.x || ok != c.ok {
			t.Errorf("%s: got %d %v, want %d %v", c.name, x, ok, c.x, c.ok)
		}
	}
}

func TestLines(t *testing.T) {
	now := time.Now()
	s := State{Text: "Hallo", From: "Pixel 9", Time: now.Add(-2 * time.Minute), Online: true}
	if a, b := lines(s, "", now); a != "Hallo" || b != "Pixel 9 · vor 2 Min." {
		t.Errorf("%q %q", a, b)
	}
	if _, b := lines(s, "Gesendet", now); b != "Gesendet" {
		t.Errorf("flash: %q", b)
	}
	s.Online = false
	if _, b := lines(s, "", now); b != "offline" {
		t.Errorf("offline: %q", b)
	}
	if a, _ := lines(State{Online: true}, "", now); a != "Noch nichts in hop" {
		t.Errorf("empty: %q", a)
	}
}
