package client

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Agent keeps the local clipboard and hop in sync and caches the item list.
type Agent struct {
	API *API

	// Callbacks (all optional). They may be called from any goroutine.
	OnChange   func()     // item list or connection state changed
	OnIncoming func(Item) // an item from another device arrived
	OnAuthFail func()     // the key was rejected
	OnSent     func(Item) // the agent sent the local clipboard

	mu         sync.Mutex
	items      []Item
	online     bool
	lastErr    string
	lastSeen   string // clipboard text last observed locally
	lastSynced string // text last sent or received
	lastSentAt time.Time
	maxText    int

	rev       int             // counts changes of items, to notice events during a refresh
	loaded    bool            // items were fetched at least once
	seen      map[string]bool // ids of texts that were already taken over (or deliberately not)
	changedAt time.Time       // when the user last changed the local clipboard
	queue     []*outgoing     // copied texts waiting to be sent, oldest first
	wake      chan struct{}   // tells the sender to try (again) now
	refreshMu sync.Mutex

	// system clipboard, replaced in tests
	readClip      func() (string, error)
	writeClip     func(string) error
	clipSensitive func() bool
}

// outgoing is a copied text on its way to the server.
type outgoing struct {
	text  string
	added time.Time
	// ids of items with the same text that existed before the first attempt. Another
	// one from this device means that an attempt succeeded and only its answer got lost.
	before map[string]bool
}

// maxQueue limits how many copied texts are kept (in memory) while the server is unreachable.
const maxQueue = 50

func NewAgent(api *API) *Agent {
	return &Agent{API: api, maxText: 1 << 20, seen: map[string]bool{}, wake: make(chan struct{}, 1),
		readClip: ReadClipboard, writeClip: WriteClipboard, clipSensitive: ClipboardIsSensitive}
}

func (a *Agent) Items() []Item {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Item(nil), a.items...)
}

func (a *Agent) Status() (online bool, lastErr string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.online, a.lastErr
}

func (a *Agent) changed() {
	if a.OnChange != nil {
		a.OnChange()
	}
}

// Refresh loads the item list. The newest text that arrived while the connection
// was down goes into the clipboard, as if it had been received live.
func (a *Agent) Refresh() {
	incoming, err := a.refresh()
	if err != nil {
		if IsUnauthorized(err) && a.OnAuthFail != nil {
			a.OnAuthFail()
		}
		return
	}
	a.changed()
	if incoming != nil {
		a.receive(*incoming)
	}
}

func (a *Agent) refresh() (incoming *Item, err error) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	for try := 0; ; try++ {
		a.mu.Lock()
		rev := a.rev
		a.mu.Unlock()
		items, err := a.API.Items()
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		if a.rev != rev && try < 3 { // changed meanwhile, the answer may be outdated
			a.mu.Unlock()
			continue
		}
		a.items = items
		newest := true
		for _, it := range items { // newest first
			if it.Kind != "text" {
				continue
			}
			if newest && a.loaded && !a.seen[it.ID] && it.DeviceID != a.API.Cfg.DeviceID && it.Created.After(a.changedAt) {
				incoming = &it
			}
			newest = false
			a.seen[it.ID] = true
		}
		a.loaded = true
		a.mu.Unlock()
		return incoming, nil
	}
}

// Run blocks until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	if me, err := a.API.Me(); err == nil && me.Server.MaxText > 0 {
		a.maxText = me.Server.MaxText
	}
	if t, err := a.readClip(); err == nil {
		a.mu.Lock()
		a.lastSeen = t // do not send what was already in the clipboard at start
		a.mu.Unlock()
	}
	go a.sender(ctx)
	go a.API.Listen(ctx, a.handle, func(online bool, err error) {
		a.mu.Lock()
		a.online = online
		if err != nil {
			a.lastErr = err.Error()
		} else {
			a.lastErr = ""
		}
		a.mu.Unlock()
		if online {
			a.Refresh()
			a.wakeSender()
		} else {
			a.changed()
			if IsUnauthorized(err) && a.OnAuthFail != nil {
				a.OnAuthFail()
			}
		}
	})

	t := time.NewTicker(600 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.poll()
		}
	}
}

func (a *Agent) poll() {
	if ClipboardAvailable() {
		a.observe()
	}
}

// observe queues the clipboard text for sending if the user copied something new.
func (a *Agent) observe() {
	text, err := a.readClip()
	if err != nil {
		return
	}
	a.mu.Lock()
	if text == a.lastSeen {
		a.mu.Unlock()
		return
	}
	a.lastSeen = text
	a.changedAt = time.Now()
	skip := !a.API.Cfg.AutoSend || strings.TrimSpace(text) == "" || text == a.lastSynced || len(text) > a.maxText ||
		ContainsKey(text, a.API.Cfg.Key) // never leak the own key into the shared clipboard
	a.mu.Unlock()
	if skip || a.clipSensitive() {
		return
	}
	a.enqueue(text)
}

func (a *Agent) enqueue(text string) {
	a.mu.Lock()
	o := &outgoing{text: text, added: time.Now(), before: map[string]bool{}}
	for _, it := range a.items {
		if it.Kind == "text" && it.Text == text {
			o.before[it.ID] = true
		}
	}
	a.queue = append(a.queue, o)
	if len(a.queue) > maxQueue {
		a.queue = a.queue[len(a.queue)-maxQueue:]
	}
	a.mu.Unlock()
	a.wakeSender()
}

func (a *Agent) wakeSender() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// sender sends copied texts in order. While the server is unreachable they stay
// queued; it tries again after a while and as soon as the connection is back.
func (a *Agent) sender(ctx context.Context) {
	backoff := 2 * time.Second
	for {
		var retry <-chan time.Time
		if a.flush() {
			backoff = 2 * time.Second
		} else {
			retry = time.After(backoff)
			backoff = min(2*backoff, 30*time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
		case <-retry:
		}
	}
}

// flush sends all queued texts. It reports false if some have to wait for the server.
func (a *Agent) flush() bool {
	for {
		a.mu.Lock()
		if !a.API.Cfg.AutoSend { // switched off meanwhile
			a.queue = nil
		}
		if len(a.queue) == 0 {
			a.mu.Unlock()
			return true
		}
		o := a.queue[0]
		sent := false
		for _, it := range a.items {
			if it.Kind == "text" && it.Text == o.text && it.DeviceID == a.API.Cfg.DeviceID && !o.before[it.ID] {
				sent = true
			}
		}
		a.mu.Unlock()
		if !sent {
			if _, err := a.sendText(o.text); err != nil && temporary(err) {
				return false
			}
		}
		a.mu.Lock()
		if len(a.queue) > 0 && a.queue[0] == o {
			a.queue = a.queue[1:]
		}
		a.mu.Unlock()
	}
}

// temporary reports whether sending may succeed later: no connection, the server
// is overloaded or restarting, or a proxy in front of it cannot reach it.
func temporary(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return true
	}
	return ae.Status >= 500 || ae.Status == http.StatusTooManyRequests || ae.Status == http.StatusRequestTimeout
}

// SendClipboard sends the current clipboard text right now (manual action).
func (a *Agent) SendClipboard() (*Item, error) {
	text, err := a.readClip()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, errEmptyClipboard
	}
	a.mu.Lock()
	if text != a.lastSeen {
		a.changedAt = time.Now()
	}
	a.lastSeen = text // the poll loop must not send it a second time
	dup := text == a.lastSynced && time.Since(a.lastSentAt) < 3*time.Second
	for _, o := range a.queue { // the poll loop is just about to send it
		dup = dup || (o.text == text && time.Since(o.added) < 3*time.Second)
	}
	a.mu.Unlock()
	if dup { // the poll loop sent exactly this a moment ago
		return nil, nil
	}
	return a.sendText(text)
}

type clipErr string

func (e clipErr) Error() string { return string(e) }

const errEmptyClipboard = clipErr("Die Zwischenablage enthält keinen Text")

func (a *Agent) sendText(text string) (*Item, error) {
	it, err := a.API.SendText(text, 0)
	if err != nil {
		log.Printf("Senden fehlgeschlagen: %v", err)
		return nil, err
	}
	a.mu.Lock()
	a.lastSynced = text
	a.lastSentAt = time.Now()
	a.mu.Unlock()
	a.addItem(*it)
	if a.OnSent != nil {
		a.OnSent(*it)
	}
	return it, nil
}

func (a *Agent) addItem(it Item) {
	a.mu.Lock()
	for _, x := range a.items {
		if x.ID == it.ID {
			a.mu.Unlock()
			return
		}
	}
	a.items = append([]Item{it}, a.items...)
	a.rev++
	a.mu.Unlock()
	a.changed()
}

// CopyToClipboard puts a text item into the local clipboard without echoing it back.
func (a *Agent) CopyToClipboard(text string) error {
	a.mu.Lock()
	a.lastSeen, a.lastSynced = text, text
	a.mu.Unlock()
	return a.writeClip(text)
}

// receive takes over an item from another device.
func (a *Agent) receive(it Item) {
	if it.Kind == "text" && a.API.Cfg.AutoReceive {
		if err := a.CopyToClipboard(it.Text); err != nil {
			log.Printf("Zwischenablage setzen fehlgeschlagen: %v", err)
		}
	}
	if a.OnIncoming != nil {
		a.OnIncoming(it)
	}
}

func (a *Agent) handle(ev Event) {
	switch ev.Type {
	case "item.added":
		if ev.Item == nil {
			return
		}
		it := *ev.Item
		a.addItem(it)
		if it.DeviceID == a.API.Cfg.DeviceID {
			return
		}
		if it.Kind == "text" {
			a.mu.Lock()
			known := a.seen[it.ID] // a refresh was faster
			a.seen[it.ID] = true
			a.mu.Unlock()
			if known {
				return
			}
		}
		a.receive(it)
	case "item.updated":
		if ev.Item == nil {
			return
		}
		a.mu.Lock()
		for i := range a.items {
			if a.items[i].ID == ev.Item.ID {
				a.items = append([]Item(nil), a.items...)
				a.items[i] = *ev.Item
				break
			}
		}
		a.rev++
		a.mu.Unlock()
		a.changed()
	case "items.deleted":
		del := map[string]bool{}
		for _, id := range ev.IDs {
			del[id] = true
		}
		a.mu.Lock()
		kept := a.items[:0:0]
		for _, x := range a.items {
			if !del[x.ID] {
				kept = append(kept, x)
			}
		}
		a.items = kept
		a.rev++
		a.mu.Unlock()
		a.changed()
	}
}

// ContainsKey reports whether text contains the user's key (case-insensitive).
func ContainsKey(text, key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key != "" && strings.Contains(strings.ToLower(text), key)
}
