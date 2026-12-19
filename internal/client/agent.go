package client

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
)

// Agent keeps the local clipboard and the Wurmloch in sync and caches the item list.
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
}

func NewAgent(api *API) *Agent { return &Agent{API: api, maxText: 1 << 20} }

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

func (a *Agent) Refresh() {
	items, err := a.API.Items()
	if err != nil {
		if IsUnauthorized(err) && a.OnAuthFail != nil {
			a.OnAuthFail()
		}
		return
	}
	a.mu.Lock()
	a.items = items
	a.mu.Unlock()
	a.changed()
}

// Run blocks until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	if me, err := a.API.Me(); err == nil && me.Server.MaxText > 0 {
		a.maxText = me.Server.MaxText
	}
	if t, err := ReadClipboard(); err == nil {
		a.lastSeen = t // do not send what was already in the clipboard at start
	}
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
	if !ClipboardAvailable() {
		return
	}
	text, err := ReadClipboard()
	if err != nil {
		return
	}
	a.mu.Lock()
	if text == a.lastSeen {
		a.mu.Unlock()
		return
	}
	a.lastSeen = text
	skip := !a.API.Cfg.AutoSend || strings.TrimSpace(text) == "" || text == a.lastSynced || len(text) > a.maxText ||
		ContainsKey(text, a.API.Cfg.Key) // never leak the own key into the shared clipboard
	a.mu.Unlock()
	if skip || ClipboardIsSensitive() {
		return
	}
	a.sendText(text)
}

// SendClipboard sends the current clipboard text right now (manual action).
func (a *Agent) SendClipboard() (*Item, error) {
	text, err := ReadClipboard()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, errEmptyClipboard
	}
	a.mu.Lock()
	a.lastSeen = text // the poll loop must not send it a second time
	dup := text == a.lastSynced && time.Since(a.lastSentAt) < 3*time.Second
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
	a.mu.Unlock()
	a.changed()
}

// CopyToClipboard puts a text item into the local clipboard without echoing it back.
func (a *Agent) CopyToClipboard(text string) error {
	a.mu.Lock()
	a.lastSeen, a.lastSynced = text, text
	a.mu.Unlock()
	return WriteClipboard(text)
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
		if it.Kind == "text" && a.API.Cfg.AutoReceive {
			if err := a.CopyToClipboard(it.Text); err != nil {
				log.Printf("Zwischenablage setzen fehlgeschlagen: %v", err)
			}
		}
		if a.OnIncoming != nil {
			a.OnIncoming(it)
		}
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
		a.mu.Unlock()
		a.changed()
	}
}

// ContainsKey reports whether text contains the user's key (case-insensitive).
func ContainsKey(text, key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key != "" && strings.Contains(strings.ToLower(text), key)
}
