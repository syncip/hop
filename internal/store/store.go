// Package store persists users, devices and clipboard items of a hop server.
//
// Metadata lives in a single JSON file (state.json) that is written atomically;
// file contents live in <data>/files/<item-id>. For a personal clipboard server
// with a few users and a few hundred items this is simple and robust.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound  = errors.New("nicht gefunden")
	ErrQuota     = errors.New("Speicherplatz des Nutzers ist voll")
	ErrLastAdmin = errors.New("der letzte Admin kann nicht entfernt werden")
)

type User struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TokenHash string    `json:"token_hash"`
	Admin     bool      `json:"admin"`
	Created   time.Time `json:"created"`
	// DefaultTTL is the user's preferred lifetime in seconds for new items:
	// 0 = server default, -1 = never expire.
	DefaultTTL int64 `json:"default_ttl,omitempty"`
}

type Device struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Name      string    `json:"name"`
	Platform  string    `json:"platform"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

type Item struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	Kind       string    `json:"kind"` // "text" or "file"
	Text       string    `json:"text,omitempty"`
	FileName   string    `json:"file_name,omitempty"`
	Mime       string    `json:"mime,omitempty"`
	Size       int64     `json:"size"`
	Created    time.Time `json:"created"`
	Expires    time.Time `json:"expires"`
	DeviceID   string    `json:"device_id,omitempty"`
	DeviceName string    `json:"device_name,omitempty"`
	ShareToken string    `json:"share_token,omitempty"` // non-empty = public link active
	Edited     time.Time `json:"edited,omitzero"`
}

// Never is the expiry of items that do not expire.
var Never = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)

type state struct {
	Secret  string             `json:"secret"`
	Users   map[string]*User   `json:"users"`
	Devices map[string]*Device `json:"devices"` // key: userID + "/" + deviceID
	Items   map[string]*Item   `json:"items"`
}

type Store struct {
	dir   string
	mu    sync.RWMutex
	st    state
	dirty bool
}

// NewToken returns a random UUID v4. It is the secret key of a user.
func NewToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func newID() string {
	var b [9]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// HashToken normalizes and hashes a user key. Only hashes are stored.
func HashToken(token string) string {
	t := strings.ToLower(strings.TrimSpace(token))
	sum := sha256.Sum256([]byte("wurmloch:" + t)) // prefix from before the rename to hop – keep, or all keys break
	return hex.EncodeToString(sum[:])
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir}
	s.st = state{Users: map[string]*User{}, Devices: map[string]*Device{}, Items: map[string]*Item{}}
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &s.st); err != nil {
			return nil, fmt.Errorf("state.json beschädigt: %w", err)
		}
		if s.st.Users == nil {
			s.st.Users = map[string]*User{}
		}
		if s.st.Devices == nil {
			s.st.Devices = map[string]*Device{}
		}
		if s.st.Items == nil {
			s.st.Items = map[string]*Item{}
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, err
	}
	if s.st.Secret == "" {
		var b [32]byte
		_, _ = rand.Read(b[:])
		s.st.Secret = hex.EncodeToString(b[:])
		s.dirty = true
	}
	return s, s.Flush()
}

func (s *Store) Secret() []byte { return []byte(s.st.Secret) }

func (s *Store) FilePath(itemID string) string {
	return filepath.Join(s.dir, "files", filepath.Base(itemID))
}

// Flush writes the state to disk if it changed.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func (s *Store) flushLocked() error {
	if !s.dirty {
		return nil
	}
	b, err := json.MarshalIndent(&s.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, "state.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, "state.json")); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

func (s *Store) save() error { s.dirty = true; return s.flushLocked() }

// ---- users ----

// CreateUser creates a user and returns it together with its (only shown once) key.
func (s *Store) CreateUser(name string, admin bool) (*User, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token := NewToken()
	u := &User{ID: newID(), Name: strings.TrimSpace(name), TokenHash: HashToken(token), Admin: admin, Created: time.Now().UTC()}
	s.st.Users[u.ID] = u
	return u, token, s.save()
}

func (s *Store) UserByToken(token string) *User {
	h := HashToken(token)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.st.Users {
		if u.TokenHash == h {
			c := *u
			return &c
		}
	}
	return nil
}

func (s *Store) Users() []User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]User, 0, len(s.st.Users))
	for _, u := range s.st.Users {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// FindUser resolves a user by id or (case-insensitive) name.
func (s *Store) FindUser(idOrName string) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if u, ok := s.st.Users[idOrName]; ok {
		c := *u
		return &c, nil
	}
	var found *User
	for _, u := range s.st.Users {
		if strings.EqualFold(u.Name, idOrName) {
			if found != nil {
				return nil, fmt.Errorf("Name %q ist nicht eindeutig, bitte ID verwenden", idOrName)
			}
			found = u
		}
	}
	if found == nil {
		return nil, ErrNotFound
	}
	c := *found
	return &c, nil
}

func (s *Store) adminCountLocked() int {
	n := 0
	for _, u := range s.st.Users {
		if u.Admin {
			n++
		}
	}
	return n
}

func (s *Store) UpdateUser(id string, name *string, admin *bool) (*User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.st.Users[id]
	if !ok {
		return nil, ErrNotFound
	}
	if admin != nil && !*admin && u.Admin && s.adminCountLocked() <= 1 {
		return nil, ErrLastAdmin
	}
	if name != nil {
		u.Name = strings.TrimSpace(*name)
	}
	if admin != nil {
		u.Admin = *admin
	}
	c := *u
	return &c, s.save()
}

// ResetToken gives a user a new key; the old one stops working immediately.
func (s *Store) ResetToken(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.st.Users[id]
	if !ok {
		return "", ErrNotFound
	}
	token := NewToken()
	u.TokenHash = HashToken(token)
	return token, s.save()
}

// DeleteUser removes a user with all devices and items. It returns removed item ids.
func (s *Store) DeleteUser(id string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.st.Users[id]
	if !ok {
		return nil, ErrNotFound
	}
	if u.Admin && s.adminCountLocked() <= 1 {
		return nil, ErrLastAdmin
	}
	delete(s.st.Users, id)
	for k, d := range s.st.Devices {
		if d.UserID == id {
			delete(s.st.Devices, k)
		}
	}
	var removed []string
	for k, it := range s.st.Items {
		if it.UserID == id {
			removed = append(removed, k)
			delete(s.st.Items, k)
			_ = os.Remove(s.FilePath(k))
		}
	}
	return removed, s.save()
}

// ---- devices ----

// TouchDevice registers or updates a device. It reports whether the device list changed
// in a way that is visible to clients (new device, new name or platform).
func (s *Store) TouchDevice(userID, deviceID, name, platform string) bool {
	if deviceID == "" {
		return false
	}
	key := userID + "/" + deviceID
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.st.Devices[key]
	if !ok {
		if name == "" {
			return false // only a heartbeat of a removed device: do not re-create it
		}
		s.st.Devices[key] = &Device{ID: deviceID, UserID: userID, Name: name, Platform: platform, FirstSeen: now, LastSeen: now}
		_ = s.save()
		return true
	}
	changed := false
	if name != "" && d.Name != name {
		d.Name, changed = name, true
	}
	if platform != "" && d.Platform != platform {
		d.Platform, changed = platform, true
	}
	d.LastSeen = now
	if changed {
		_ = s.save()
	} else {
		s.dirty = true // flushed periodically
	}
	return changed
}

func (s *Store) Devices(userID string) []Device {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Device
	for _, d := range s.st.Devices {
		if d.UserID == userID {
			out = append(out, *d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}

func (s *Store) DeleteDevice(userID, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + "/" + deviceID
	if _, ok := s.st.Devices[key]; !ok {
		return ErrNotFound
	}
	delete(s.st.Devices, key)
	return s.save()
}

// ---- items ----

func (s *Store) NewItemID() string { return newID() }

// AddItem stores an item. With maxBytes > 0 it fails with ErrQuota if the user's items would exceed that size.
func (s *Store) AddItem(it *Item, maxItems int, maxBytes int64) (removed []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxBytes > 0 {
		sum := it.Size
		for _, x := range s.st.Items {
			if x.UserID == it.UserID {
				sum += x.Size
			}
		}
		if sum > maxBytes {
			return nil, ErrQuota
		}
	}
	s.st.Items[it.ID] = it
	// Enforce the per-user item limit by dropping the oldest items.
	if maxItems > 0 {
		var mine []*Item
		for _, x := range s.st.Items {
			if x.UserID == it.UserID {
				mine = append(mine, x)
			}
		}
		if len(mine) > maxItems {
			sort.Slice(mine, func(i, j int) bool { return mine[i].Created.Before(mine[j].Created) })
			for _, x := range mine[:len(mine)-maxItems] {
				delete(s.st.Items, x.ID)
				_ = os.Remove(s.FilePath(x.ID))
				removed = append(removed, x.ID)
			}
		}
	}
	return removed, s.save()
}

func (s *Store) Items(userID string) []Item {
	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Item
	for _, it := range s.st.Items {
		if it.UserID == userID && it.Expires.After(now) {
			out = append(out, *it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

func (s *Store) Item(userID, id string) (*Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, ok := s.st.Items[id]
	if !ok || it.UserID != userID || time.Now().After(it.Expires) {
		return nil, ErrNotFound
	}
	c := *it
	return &c, nil
}

// ItemByID returns an item regardless of owner (used for signed download links).
// SetDefaultTTL stores the user's preferred lifetime for new items.
func (s *Store) SetDefaultTTL(id string, ttl int64) (*User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.st.Users[id]
	if !ok {
		return nil, ErrNotFound
	}
	u.DefaultTTL = ttl
	c := *u
	return &c, s.save()
}

// UpdateItem applies fn to a user's item and saves it.
func (s *Store) UpdateItem(userID, id string, fn func(*Item)) (*Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.st.Items[id]
	if !ok || it.UserID != userID || time.Now().After(it.Expires) {
		return nil, ErrNotFound
	}
	fn(it)
	c := *it
	return &c, s.save()
}

// ItemByShare finds an item by its public share token.
func (s *Store) ItemByShare(token string) (*Item, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, it := range s.st.Items {
		if it.ShareToken == token && time.Now().Before(it.Expires) {
			c := *it
			return &c, nil
		}
	}
	return nil, ErrNotFound
}

// NewShareToken returns a random, URL-safe token for public links.
func NewShareToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (s *Store) ItemByID(id string) (*Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, ok := s.st.Items[id]
	if !ok || time.Now().After(it.Expires) {
		return nil, ErrNotFound
	}
	c := *it
	return &c, nil
}

func (s *Store) DeleteItem(userID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.st.Items[id]
	if !ok || it.UserID != userID {
		return ErrNotFound
	}
	delete(s.st.Items, id)
	_ = os.Remove(s.FilePath(id))
	return s.save()
}

// ClearItems removes all items of a user and returns their ids.
func (s *Store) ClearItems(userID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for id, it := range s.st.Items {
		if it.UserID == userID {
			ids = append(ids, id)
			delete(s.st.Items, id)
			_ = os.Remove(s.FilePath(id))
		}
	}
	return ids, s.save()
}

// Expire removes expired items and orphaned files. It returns removed items per user.
func (s *Store) Expire() map[string][]string {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := map[string][]string{}
	for id, it := range s.st.Items {
		if now.After(it.Expires) {
			removed[it.UserID] = append(removed[it.UserID], id)
			delete(s.st.Items, id)
			_ = os.Remove(s.FilePath(id))
		}
	}
	// Remove files without metadata (e.g. aborted uploads).
	entries, _ := os.ReadDir(filepath.Join(s.dir, "files"))
	for _, e := range entries {
		name := e.Name()
		if _, ok := s.st.Items[name]; ok {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(s.dir, "files", name))
		}
	}
	if len(removed) > 0 {
		_ = s.save()
	}
	return removed
}

// Usage returns the number of items and their total size for a user.
func (s *Store) Usage(userID string) (count int, bytes int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, it := range s.st.Items {
		if it.UserID == userID {
			count++
			bytes += it.Size
		}
	}
	return
}
