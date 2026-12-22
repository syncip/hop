package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syncip/hop/internal/server"
	"github.com/syncip/hop/internal/store"
)

// testHop is a real server with two devices; "down" simulates an outage and
// "loseAnswer" one where requests arrive but their answers do not.
type testHop struct {
	pc, phone        *API
	down, loseAnswer atomic.Bool
}

func newTestHop(t *testing.T) *testHop {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, key, _ := st.CreateUser("Anna", true)
	h := server.New(server.Config{TTL: time.Hour, MaxFile: 1 << 20, MaxText: 1 << 16, MaxItems: 100}, st).Handler()
	x := &testHop{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if x.down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if x.loseAnswer.Load() {
			h.ServeHTTP(httptest.NewRecorder(), r)
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	dev := func(id string) *API {
		return NewAPI(&Config{Server: ts.URL, Key: key, DeviceID: id, DeviceName: id, AutoSend: true, AutoReceive: true})
	}
	x.pc, x.phone = dev("pc-device"), dev("phone-device")
	return x
}

// newTestAgent returns an agent of the PC with a fake clipboard.
func newTestAgent(x *testHop) (*Agent, *string) {
	clip := new(string)
	a := NewAgent(x.pc)
	a.readClip = func() (string, error) { return *clip, nil }
	a.writeClip = func(s string) error { *clip = s; return nil }
	a.clipSensitive = func() bool { return false }
	return a, clip
}

func send(t *testing.T, api *API, text string) Item {
	t.Helper()
	it, err := api.SendText(text, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // the clock of Windows is coarse, keep the order unambiguous
	return *it
}

func texts(t *testing.T, api *API) (out []string) {
	t.Helper()
	items, err := api.Items()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		out = append(out, it.Text)
	}
	return
}

func TestEditedTextReachesList(t *testing.T) {
	x := newTestHop(t)
	a, clip := newTestAgent(x)
	it := send(t, x.phone, "alt")
	a.handle(Event{Type: "item.added", Item: &it})
	it.Text = "neu"
	a.handle(Event{Type: "item.updated", Item: &it})
	if got := a.Items(); len(got) != 1 || got[0].Text != "neu" {
		t.Fatalf("items = %+v", got)
	}
	if *clip != "alt" {
		t.Fatalf("an edit changed the clipboard to %q", *clip)
	}
}

func TestMissedTextIsTakenOverOnce(t *testing.T) {
	x := newTestHop(t)
	a, clip := newTestAgent(x)
	incoming := 0
	a.OnIncoming = func(Item) { incoming++ }
	send(t, x.phone, "vor dem Start")
	a.Refresh()
	if *clip != "" || incoming != 0 {
		t.Fatalf("old text was taken over at start: %q", *clip)
	}
	send(t, x.phone, "verpasst 1")
	last := send(t, x.phone, "verpasst 2")
	a.Refresh()
	if *clip != "verpasst 2" || incoming != 1 {
		t.Fatalf("clipboard = %q, incoming = %d", *clip, incoming)
	}
	*clip = "eigenes"
	a.Refresh()
	a.handle(Event{Type: "item.added", Item: &last}) // late event for the same item
	if *clip != "eigenes" || incoming != 1 {
		t.Fatalf("taken over twice: clipboard = %q, incoming = %d", *clip, incoming)
	}
}

func TestMissedTextDoesNotReplaceNewerClipboard(t *testing.T) {
	x := newTestHop(t)
	a, clip := newTestAgent(x)
	a.Refresh()
	send(t, x.phone, "verpasst")
	time.Sleep(20 * time.Millisecond)
	x.pc.Cfg.AutoSend = false
	*clip = "danach kopiert"
	a.observe()
	a.Refresh()
	if *clip != "danach kopiert" {
		t.Fatalf("clipboard = %q", *clip)
	}
}

func TestOfflineTextsAreSentLater(t *testing.T) {
	x := newTestHop(t)
	a, clip := newTestAgent(x)
	a.Refresh()
	x.down.Store(true)
	for _, s := range []string{"eins", "zwei"} {
		*clip = s
		a.observe()
	}
	if a.flush() {
		t.Fatal("flush succeeded without server")
	}
	x.down.Store(false)
	if !a.flush() {
		t.Fatal("flush failed")
	}
	if got := texts(t, x.phone); len(got) != 2 || got[0] != "zwei" || got[1] != "eins" {
		t.Fatalf("server has %q", got)
	}
}

func TestLostAnswerDoesNotDuplicate(t *testing.T) {
	x := newTestHop(t)
	a, clip := newTestAgent(x)
	a.Refresh()
	*clip = "einmal"
	a.observe()
	x.loseAnswer.Store(true)
	if a.flush() {
		t.Fatal("flush succeeded without answer")
	}
	x.loseAnswer.Store(false)
	a.Refresh()
	a.flush()
	if got := texts(t, x.phone); len(got) != 1 {
		t.Fatalf("server has %q", got)
	}
}

func TestTemporary(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{errors.New("keine Verbindung"), true},
		{&APIError{Status: 502}, true}, {&APIError{Status: 522}, true}, {&APIError{Status: 429}, true},
		{&APIError{Status: 401}, false}, {&APIError{Status: 413}, false},
	} {
		if got := temporary(c.err); got != c.want {
			t.Errorf("%v: got %v", c.err, got)
		}
	}
}
