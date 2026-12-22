// Package taskbar shows the newest content of hop on the Windows 11 taskbar, left of
// the system icons. Windows offers no interface for this, so it is a small window of
// its own that follows the taskbar and hides whenever there is no room for it.
package taskbar

import (
	"fmt"
	"time"
)

// State is what the display shows.
type State struct {
	Text   string    // newest content, already masked if it looks like a password
	From   string    // device it came from
	Time   time.Time // when it was sent
	Online bool
}

// Handlers are called for actions on the display, each in its own goroutine.
type Handlers struct {
	Open  func()               // click
	Copy  func()               // middle click
	Files func(paths []string) // files dropped onto it
}

type span struct{ Left, Right int32 }

// freeSlot finds the rightmost gap of the given width left of right that touches none
// of the taken spans. left is the edge that must stay free.
func freeSlot(left, right, width, gap int32, taken []span) (int32, bool) {
	x := right - width
	for moved := true; moved; {
		moved = false
		for _, t := range taken {
			if t.Right > t.Left && t.Left < x+width+gap && t.Right > x-gap && t.Left < right {
				x, moved = t.Left-gap-width, true
			}
		}
		if x < left {
			return 0, false
		}
	}
	return x, true
}

// ago is a short German description of how long something is past.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "gerade eben"
	case d < time.Hour:
		return fmt.Sprintf("vor %d Min.", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("vor %d Std.", int(d.Hours()))
	case d < 48*time.Hour:
		return "gestern"
	}
	return fmt.Sprintf("vor %d Tagen", int(d.Hours()/24))
}

// lines returns the two lines of text for a state; flash replaces the second one.
func lines(s State, flash string, now time.Time) (string, string) {
	first := s.Text
	if first == "" {
		first = "Noch nichts in hop"
	}
	switch {
	case flash != "":
		return first, flash
	case !s.Online:
		return first, "offline"
	case s.Text == "":
		return first, "Einfach etwas kopieren"
	case s.From == "":
		return first, ago(now.Sub(s.Time))
	}
	return first, s.From + " · " + ago(now.Sub(s.Time))
}
