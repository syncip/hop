// Package server implements the hop HTTP API, the live websocket and the web UI.
package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/syncip/hop/internal/fluent"
	"github.com/syncip/hop/internal/store"
	"github.com/syncip/hop/internal/version"
)

//go:embed web
var webFS embed.FS

type Config struct {
	Listen    string
	DataDir   string
	PublicURL string        // e.g. https://clip.example.com (used for pairing links); derived from the request if empty
	TTL       time.Duration // default lifetime of an item
	MaxTTL    time.Duration // longest lifetime a client may request; 0 = unlimited ("never" allowed)
	MaxFile   int64         // bytes
	MaxText   int           // bytes
	MaxItems  int           // per user
	MaxUser   int64         // bytes all items of a user may take; 0 = unlimited
	MinFree   int64         // bytes that uploads must leave free on the disk; 0 = no check
	// TrustedProxies may name the real client address in addition to private
	// addresses and Cloudflare, see clientIP.
	TrustedProxies []netip.Prefix
}

type Server struct {
	cfg   Config
	st    *store.Store
	hub   *hub
	fails *failLimiter
	// link previews (title/image of web pages in texts)
	preview *previewer
}

func New(cfg Config, st *store.Store) *Server {
	return &Server{cfg: cfg, st: st, hub: newHub(), fails: newFailLimiter(), preview: newPreviewer()}
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}
	go s.janitor(ctx)
	go s.serveControl(ctx)
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("hop-server %s lauscht auf %s (Daten: %s)", version.Version, s.cfg.Listen, s.cfg.DataDir)
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return s.st.Flush()
	case err := <-errc:
		return err
	}
}

func (s *Server) janitor(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for userID, ids := range s.st.Expire() {
				s.hub.broadcast(userID, map[string]any{"type": "items.deleted", "ids": ids})
			}
			if err := s.st.Flush(); err != nil {
				log.Printf("Speichern fehlgeschlagen: %v", err)
			}
		}
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/info", s.handleInfo)
	mux.HandleFunc("GET /api/v1/me", s.auth(s.handleMe))
	mux.HandleFunc("PATCH /api/v1/me", s.auth(s.handleUpdateMe))
	mux.HandleFunc("PATCH /api/v1/items/{id}", s.auth(s.handleUpdateItem))
	mux.HandleFunc("POST /api/v1/items/{id}/share", s.auth(s.handleShare))
	mux.HandleFunc("DELETE /api/v1/items/{id}/share", s.auth(s.handleUnshare))
	mux.HandleFunc("GET /s/{token}", s.handleSharePage)
	mux.HandleFunc("GET /s/{token}/dl", s.handleShareDownload)
	mux.HandleFunc("GET /api/v1/preview", s.auth(s.handlePreview))
	mux.HandleFunc("GET /api/v1/items", s.auth(s.handleListItems))
	mux.HandleFunc("POST /api/v1/items/text", s.auth(s.handleAddText))
	mux.HandleFunc("POST /api/v1/items/file", s.auth(s.handleAddFile))
	mux.HandleFunc("GET /api/v1/items/{id}", s.auth(s.handleGetItem))
	mux.HandleFunc("GET /api/v1/items/{id}/content", s.auth(s.handleItemContent))
	mux.HandleFunc("DELETE /api/v1/items/{id}", s.auth(s.handleDeleteItem))
	mux.HandleFunc("DELETE /api/v1/items", s.auth(s.handleClearItems))
	mux.HandleFunc("GET /api/v1/devices", s.auth(s.handleListDevices))
	mux.HandleFunc("PATCH /api/v1/devices/self", s.auth(s.handleRenameSelf))
	mux.HandleFunc("DELETE /api/v1/devices/{id}", s.auth(s.handleDeleteDevice))
	mux.HandleFunc("GET /api/v1/pair", s.auth(s.handlePair))
	mux.HandleFunc("GET /api/v1/pair/qr.png", s.auth(s.handlePairQR))
	mux.HandleFunc("GET /api/v1/ws", s.handleWS)
	mux.HandleFunc("GET /api/v1/admin/users", s.admin(s.handleAdminListUsers))
	mux.HandleFunc("POST /api/v1/admin/users", s.admin(s.handleAdminCreateUser))
	mux.HandleFunc("PATCH /api/v1/admin/users/{id}", s.admin(s.handleAdminUpdateUser))
	mux.HandleFunc("DELETE /api/v1/admin/users/{id}", s.admin(s.handleAdminDeleteUser))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/reset", s.admin(s.handleAdminResetUser))
	mux.HandleFunc("GET /dl/{id}/{sig}/{name}", s.handleSignedDownload)

	sub, _ := fs.Sub(webFS, "web")
	static := http.FileServer(http.FS(sub))
	mux.HandleFunc("GET /fluent.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = io.WriteString(w, fluent.CSS)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob: data: https:; media-src 'self' blob:; style-src 'self'; connect-src 'self' ws: wss:; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// ---------- auth ----------

type reqCtx struct {
	user     *store.User
	token    string
	deviceID string
	devName  string
}

type handlerFunc func(w http.ResponseWriter, r *http.Request, c *reqCtx)

var deviceIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)

func tokenFrom(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return ""
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, token, deviceID, devName, platform string) (*reqCtx, bool) {
	ip := s.clientIP(r)
	if s.fails.blocked(ip) {
		httpError(w, http.StatusTooManyRequests, "zu viele Fehlversuche, bitte später erneut versuchen")
		return nil, false
	}
	if token == "" {
		httpError(w, http.StatusUnauthorized, "Schlüssel fehlt")
		return nil, false
	}
	u := s.st.UserByToken(token)
	if u == nil {
		s.fails.fail(ip)
		httpError(w, http.StatusUnauthorized, "unbekannter Schlüssel")
		return nil, false
	}
	c := &reqCtx{user: u, token: strings.ToLower(strings.TrimSpace(token))}
	if deviceIDRe.MatchString(deviceID) {
		c.deviceID = deviceID
		c.devName = cleanLabel(devName, 60)
		if c.devName == "" {
			c.devName = "Unbenanntes Gerät"
		}
		if s.st.TouchDevice(u.ID, deviceID, c.devName, cleanLabel(platform, 30)) {
			s.broadcastDevices(u.ID)
		}
	}
	return c, true
}

func (s *Server) auth(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.authenticate(w, r, tokenFrom(r), r.Header.Get("X-Device-Id"),
			headerUnescape(r.Header.Get("X-Device-Name")), headerUnescape(r.Header.Get("X-Device-Platform")))
		if ok {
			h(w, r, c)
		}
	}
}

func (s *Server) admin(h handlerFunc) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request, c *reqCtx) {
		if !c.user.Admin {
			httpError(w, http.StatusForbidden, "nur für Admins")
			return
		}
		h(w, r, c)
	})
}

func headerUnescape(v string) string {
	if u, err := url.QueryUnescape(v); err == nil {
		return u
	}
	return v
}

func cleanLabel(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// failLimiter blocks an IP after too many failed logins within a minute.
type failLimiter struct {
	mu    sync.Mutex
	count map[string]int
	reset time.Time
}

func newFailLimiter() *failLimiter { return &failLimiter{count: map[string]int{}, reset: time.Now()} }

func (f *failLimiter) roll() {
	if time.Since(f.reset) > time.Minute {
		f.count = map[string]int{}
		f.reset = time.Now()
	}
}

func (f *failLimiter) fail(ip string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roll()
	f.count[ip]++
}

func (f *failLimiter) blocked(ip string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roll()
	return f.count[ip] >= 20
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) publicBase(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return strings.TrimRight(s.cfg.PublicURL, "/")
	}
	proto := "http"
	if r.TLS != nil {
		proto = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
		proto = p
	}
	host := r.Host
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		host = h
	}
	return proto + "://" + host
}

func (s *Server) sign(itemID string) string {
	m := hmac.New(sha256.New, s.st.Secret())
	m.Write([]byte("dl:" + itemID))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

type itemJSON struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Text        string    `json:"text,omitempty"`
	FileName    string    `json:"file_name,omitempty"`
	Mime        string    `json:"mime,omitempty"`
	Size        int64     `json:"size"`
	Created     time.Time `json:"created"`
	Expires     time.Time `json:"expires"`
	DeviceID    string    `json:"device_id,omitempty"`
	DeviceName  string    `json:"device_name,omitempty"`
	DownloadURL string    `json:"download_url,omitempty"`
	Never       bool      `json:"never,omitempty"`     // does not expire
	Edited      time.Time `json:"edited,omitzero"`     // last change of text or file name
	ShareURL    string    `json:"share_url,omitempty"` // public link (relative to the server), if shared
}

func (s *Server) itemOut(it store.Item) itemJSON {
	o := itemJSON{ID: it.ID, Kind: it.Kind, Text: it.Text, FileName: it.FileName, Mime: itemMime(&it), Size: it.Size,
		Created: it.Created, Expires: it.Expires, DeviceID: it.DeviceID, DeviceName: it.DeviceName, Edited: it.Edited}
	o.Never = !it.Expires.Before(store.Never)
	if it.ShareToken != "" {
		o.ShareURL = "/s/" + it.ShareToken
	}
	if it.Kind == "file" {
		o.DownloadURL = "/dl/" + it.ID + "/" + s.sign(it.ID) + "/" + url.PathEscape(it.FileName)
	}
	return o
}

type deviceJSON struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Platform  string    `json:"platform"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Online    bool      `json:"online"`
}

func (s *Server) devicesOut(userID string) []deviceJSON {
	online := s.hub.online(userID)
	out := []deviceJSON{}
	for _, d := range s.st.Devices(userID) {
		out = append(out, deviceJSON{ID: d.ID, Name: d.Name, Platform: d.Platform, FirstSeen: d.FirstSeen, LastSeen: d.LastSeen, Online: online[d.ID]})
	}
	return out
}

func (s *Server) broadcastDevices(userID string) {
	s.hub.broadcast(userID, map[string]any{"type": "devices", "devices": s.devicesOut(userID)})
}

// expiry computes when an item expires. v is the requested lifetime in seconds
// (empty/0 = the user's default, falling back to the server default; -1 = never).
func (s *Server) expiry(v string, u *store.User) time.Time {
	sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || sec == 0 {
		sec = u.DefaultTTL
	}
	now := time.Now().UTC()
	if sec == 0 {
		return now.Add(s.cfg.TTL)
	}
	if sec < 0 {
		if s.cfg.MaxTTL <= 0 {
			return store.Never
		}
		return now.Add(s.cfg.MaxTTL)
	}
	d := time.Duration(sec) * time.Second
	if sec > int64(100*365*24*3600) || (s.cfg.MaxTTL > 0 && d > s.cfg.MaxTTL) {
		if s.cfg.MaxTTL <= 0 {
			return store.Never
		}
		d = s.cfg.MaxTTL
	}
	return now.Add(d)
}

func (s *Server) newItem(c *reqCtx, kind string, expires time.Time) *store.Item {
	now := time.Now().UTC()
	return &store.Item{ID: s.st.NewItemID(), UserID: c.user.ID, Kind: kind, Created: now, Expires: expires,
		DeviceID: c.deviceID, DeviceName: c.devName}
}

func (s *Server) publishAdded(userID string, it *store.Item, removed []string) {
	s.hub.broadcast(userID, map[string]any{"type": "item.added", "item": s.itemOut(*it)})
	if len(removed) > 0 {
		s.hub.broadcast(userID, map[string]any{"type": "items.deleted", "ids": removed})
	}
}

// ---------- handlers ----------

func (s *Server) serverInfo() map[string]any {
	return map[string]any{
		"name":      "hop",
		"version":   version.Version,
		"ttl":       int64(s.cfg.TTL.Seconds()),
		"max_ttl":   int64(s.cfg.MaxTTL.Seconds()),
		"never":     s.cfg.MaxTTL <= 0,
		"max_file":  s.cfg.MaxFile,
		"max_text":  s.cfg.MaxText,
		"max_items": s.cfg.MaxItems,
		"max_user":  s.cfg.MaxUser,
	}
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.serverInfo())
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	n, b := s.st.Usage(c.user.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":      map[string]any{"id": c.user.ID, "name": c.user.Name, "admin": c.user.Admin},
		"device_id": c.deviceID,
		"server":    s.serverInfo(),
		"usage":     map[string]any{"items": n, "bytes": b},
		"settings":  map[string]any{"default_ttl": c.user.DefaultTTL},
	})
}

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	var req struct {
		DefaultTTL *int64 `json:"default_ttl"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if req.DefaultTTL != nil {
		v := *req.DefaultTTL
		if v < -1 {
			v = -1
		}
		if v == -1 && s.cfg.MaxTTL > 0 {
			httpError(w, http.StatusBadRequest, "Dieser Server erlaubt kein „nie löschen“")
			return
		}
		if v > 0 && s.cfg.MaxTTL > 0 && time.Duration(v)*time.Second > s.cfg.MaxTTL {
			v = int64(s.cfg.MaxTTL.Seconds())
		}
		u, err := s.st.SetDefaultTTL(c.user.ID, v)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err.Error())
			return
		}
		c.user = u
	}
	s.handleMe(w, r, c)
}

// handleUpdateItem changes an item: {"ttl": seconds from now, -1 = never} and/or
// {"text": "…"} (text items) or {"file_name": "…"} (files).
func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	var req struct {
		TTL      int64   `json:"ttl"`
		Text     *string `json:"text"`
		FileName *string `json:"file_name"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxText)+4096)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.TTL == 0 && req.Text == nil && req.FileName == nil) {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage oder Text zu groß")
		return
	}
	cur, err := s.st.Item(c.user.ID, r.PathValue("id"))
	if err != nil {
		httpError(w, http.StatusNotFound, "Inhalt nicht gefunden (evtl. abgelaufen)")
		return
	}
	if req.Text != nil {
		switch {
		case cur.Kind != "text":
			httpError(w, http.StatusBadRequest, "nur Texte lassen sich bearbeiten")
			return
		case *req.Text == "":
			httpError(w, http.StatusBadRequest, "Text ist leer")
			return
		case len(*req.Text) > s.cfg.MaxText:
			httpError(w, http.StatusRequestEntityTooLarge, "Text zu groß")
			return
		case !utf8.ValidString(*req.Text):
			httpError(w, http.StatusBadRequest, "Text ist kein gültiges UTF-8")
			return
		}
	}
	var name string
	if req.FileName != nil {
		if cur.Kind != "file" {
			httpError(w, http.StatusBadRequest, "nur Dateien haben einen Namen")
			return
		}
		name = sanitizeFileName(*req.FileName)
	}
	var exp time.Time
	if req.TTL != 0 {
		exp = s.expiry(strconv.FormatInt(req.TTL, 10), c.user)
	}
	s.changeItem(w, c, cur.ID, func(it *store.Item) {
		if !exp.IsZero() {
			it.Expires = exp
		}
		if req.Text != nil {
			it.Text = *req.Text
			it.Size = int64(len(it.Text))
			it.Edited = time.Now().UTC()
		}
		if req.FileName != nil {
			it.FileName = name
			it.Edited = time.Now().UTC()
		}
	})
}

func (s *Server) handleShare(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	s.changeItem(w, c, r.PathValue("id"), func(it *store.Item) {
		if it.ShareToken == "" {
			it.ShareToken = store.NewShareToken()
		}
	})
}

func (s *Server) handleUnshare(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	s.changeItem(w, c, r.PathValue("id"), func(it *store.Item) { it.ShareToken = "" })
}

func (s *Server) changeItem(w http.ResponseWriter, c *reqCtx, id string, fn func(*store.Item)) {
	it, err := s.st.UpdateItem(c.user.ID, id, fn)
	if err != nil {
		httpError(w, http.StatusNotFound, "Inhalt nicht gefunden (evtl. abgelaufen)")
		return
	}
	out := s.itemOut(*it)
	s.hub.broadcast(c.user.ID, map[string]any{"type": "item.updated", "item": out})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListItems(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	out := []itemJSON{}
	for _, it := range s.st.Items(c.user.ID) {
		out = append(out, s.itemOut(it))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleGetItem(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	it, err := s.st.Item(c.user.ID, r.PathValue("id"))
	if err != nil {
		httpError(w, http.StatusNotFound, "Inhalt nicht gefunden (evtl. abgelaufen)")
		return
	}
	writeJSON(w, http.StatusOK, s.itemOut(*it))
}

func (s *Server) handleAddText(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	var req struct {
		Text string `json:"text"`
		TTL  int64  `json:"ttl"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxText)+4096)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage oder Text zu groß")
		return
	}
	if req.Text == "" {
		httpError(w, http.StatusBadRequest, "Text ist leer")
		return
	}
	if len(req.Text) > s.cfg.MaxText {
		httpError(w, http.StatusRequestEntityTooLarge, "Text zu groß")
		return
	}
	if !utf8.ValidString(req.Text) {
		httpError(w, http.StatusBadRequest, "Text ist kein gültiges UTF-8")
		return
	}
	it := s.newItem(c, "text", s.expiry(strconv.FormatInt(req.TTL, 10), c.user))
	it.Text = req.Text
	it.Size = int64(len(req.Text))
	it.Mime = "text/plain"
	removed, err := s.st.AddItem(it, s.cfg.MaxItems, 0) // texts are small and always welcome
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.publishAdded(c.user.ID, it, removed)
	writeJSON(w, http.StatusCreated, s.itemOut(*it))
}

func sanitizeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = cleanLabel(name, 200)
	name = strings.Trim(name, ". ")
	if name == "" || name == "/" {
		name = "datei"
	}
	return name
}

// handleAddFile accepts the raw file as request body (no multipart), so large files stream to disk.
// The file name comes from ?name= (URL-encoded); the lifetime from ?ttl= (seconds).
func (s *Server) handleAddFile(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	if r.ContentLength > s.cfg.MaxFile {
		httpError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Datei zu groß (max. %d MB)", s.cfg.MaxFile>>20))
		return
	}
	if err := s.checkSpace(c.user.ID, r.ContentLength); err != nil {
		s.spaceError(w, err)
		return
	}
	name := sanitizeFileName(r.URL.Query().Get("name"))
	it := s.newItem(c, "file", s.expiry(r.URL.Query().Get("ttl"), c.user))
	it.FileName = name
	it.Mime = r.Header.Get("Content-Type")
	if it.Mime == "" || it.Mime == "application/x-www-form-urlencoded" || it.Mime == "application/octet-stream" {
		it.Mime = mimeByName(name)
	}

	final := s.st.FilePath(it.ID)
	tmp := final + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		httpError(w, http.StatusInternalServerError, "Datei kann nicht gespeichert werden")
		return
	}
	n, err := io.Copy(f, &diskReader{r: http.MaxBytesReader(w, r.Body, s.cfg.MaxFile), check: func() error { return s.checkDisk(0) }})
	cerr := f.Close()
	if err != nil || cerr != nil {
		_ = os.Remove(tmp)
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Datei zu groß (max. %d MB)", s.cfg.MaxFile>>20))
		} else if errors.Is(err, errDiskFull) {
			s.spaceError(w, err)
		} else {
			httpError(w, http.StatusBadRequest, "Upload abgebrochen")
		}
		return
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		httpError(w, http.StatusInternalServerError, "Datei kann nicht gespeichert werden")
		return
	}
	it.Size = n
	removed, err := s.st.AddItem(it, s.cfg.MaxItems, s.cfg.MaxUser)
	if err != nil {
		_ = os.Remove(final)
		if errors.Is(err, store.ErrQuota) {
			s.spaceError(w, err)
			return
		}
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.publishAdded(c.user.ID, it, removed)
	writeJSON(w, http.StatusCreated, s.itemOut(*it))
}

func (s *Server) serveItemFile(w http.ResponseWriter, r *http.Request, it *store.Item) {
	if it.Kind == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, it.Text)
		return
	}
	f, err := os.Open(s.st.FilePath(it.ID))
	if err != nil {
		httpError(w, http.StatusNotFound, "Datei nicht mehr vorhanden")
		return
	}
	defer f.Close()
	disp := "attachment"
	m := itemMime(it)
	if r.URL.Query().Get("inline") == "1" && inlineMime(m) {
		disp = "inline"
	}
	w.Header().Set("Content-Type", m)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": it.FileName}))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, "", it.Created, f)
}

var mediaTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".mkv": "video/x-matroska",
	".ogv": "video/ogg", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".opus": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac", ".heic": "image/heic", ".bmp": "image/bmp",
	".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8", ".zip": "application/zip",
}

// mimeByName guesses the type from the file extension (own table first: minimal containers have no mime.types).
func mimeByName(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if m, ok := mediaTypes[ext]; ok {
		return m
	}
	if m := mime.TypeByExtension(ext); m != "" {
		return m
	}
	return "application/octet-stream"
}

// itemMime is the stored type, or a guess from the name for older uploads without one.
func itemMime(it *store.Item) string {
	if it.Kind == "file" && (it.Mime == "" || it.Mime == "application/octet-stream") {
		return mimeByName(it.FileName)
	}
	return it.Mime
}

// inlineMime: types that may be shown or played directly (no scripts): images except SVG, audio, video.
func inlineMime(m string) bool {
	return (strings.HasPrefix(m, "image/") && m != "image/svg+xml") || strings.HasPrefix(m, "audio/") || strings.HasPrefix(m, "video/")
}

func (s *Server) handleItemContent(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	it, err := s.st.Item(c.user.ID, r.PathValue("id"))
	if err != nil {
		httpError(w, http.StatusNotFound, "Inhalt nicht gefunden (evtl. abgelaufen)")
		return
	}
	s.serveItemFile(w, r, it)
}

func (s *Server) handleSignedDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !hmac.Equal([]byte(r.PathValue("sig")), []byte(s.sign(id))) {
		httpError(w, http.StatusNotFound, "Link ungültig")
		return
	}
	it, err := s.st.ItemByID(id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Inhalt nicht gefunden (evtl. abgelaufen)")
		return
	}
	s.serveItemFile(w, r, it)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	id := r.PathValue("id")
	if err := s.st.DeleteItem(c.user.ID, id); err != nil {
		httpError(w, http.StatusNotFound, "Inhalt nicht gefunden")
		return
	}
	s.hub.broadcast(c.user.ID, map[string]any{"type": "items.deleted", "ids": []string{id}})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleClearItems(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	ids, err := s.st.ClearItems(c.user.ID)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(ids) > 0 {
		s.hub.broadcast(c.user.ID, map[string]any{"type": "items.deleted", "ids": ids})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	writeJSON(w, http.StatusOK, map[string]any{"devices": s.devicesOut(c.user.ID)})
}

func (s *Server) handleRenameSelf(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	// The rename itself happens in authenticate() via the X-Device-Name header.
	if c.deviceID == "" {
		httpError(w, http.StatusBadRequest, "X-Device-Id fehlt")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": s.devicesOut(c.user.ID)})
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	if err := s.st.DeleteDevice(c.user.ID, r.PathValue("id")); err != nil {
		httpError(w, http.StatusNotFound, "Gerät nicht gefunden")
		return
	}
	s.broadcastDevices(c.user.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pairLink(r *http.Request, token string) string {
	return "hop://pair?server=" + url.QueryEscape(s.publicBase(r)) + "&key=" + url.QueryEscape(token)
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	writeJSON(w, http.StatusOK, map[string]any{"server": s.publicBase(r), "key": c.token, "link": s.pairLink(r, c.token)})
}

func (s *Server) handlePairQR(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	token := c.token
	// Admins may render the QR code of another user's key they just created/reset.
	if k := r.URL.Query().Get("key"); k != "" && c.user.Admin {
		token = strings.ToLower(strings.TrimSpace(k))
	}
	png, err := qrcode.Encode(s.pairLink(r, token), qrcode.Medium, 320)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// ---------- websocket ----------

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	token := tokenFrom(r)
	if token == "" {
		token = q.Get("key")
	}
	c, ok := s.authenticate(w, r, token, q.Get("device"), q.Get("name"), q.Get("platform"))
	if !ok {
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ws.SetReadLimit(4096)
	conn := &wsConn{userID: c.user.ID, deviceID: c.deviceID, send: make(chan []byte, 64)}
	s.hub.add(conn)
	if c.deviceID != "" {
		s.broadcastDevices(c.user.ID)
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer func() {
		cancel()
		s.hub.remove(conn)
		if c.deviceID != "" {
			s.st.TouchDevice(c.user.ID, c.deviceID, "", "")
			s.broadcastDevices(c.user.ID)
		}
		_ = ws.CloseNow()
	}()

	// Reader: we do not expect messages, but must read to notice disconnects.
	go func() {
		defer cancel()
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	}()

	hello, _ := json.Marshal(map[string]any{"type": "hello", "device_id": c.deviceID})
	if err := ws.Write(ctx, websocket.MessageText, hello); err != nil {
		return
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-conn.send:
			if !ok {
				_ = ws.Close(websocket.StatusPolicyViolation, "Schlüssel ungültig")
				return
			}
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Write(wctx, websocket.MessageText, msg)
			wcancel()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
			s.st.TouchDevice(c.user.ID, c.deviceID, "", "")
		}
	}
}

// ---------- admin ----------

type userJSON struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Admin   bool      `json:"admin"`
	Created time.Time `json:"created"`
	Devices int       `json:"devices"`
	Items   int       `json:"items"`
	Bytes   int64     `json:"bytes"`
	Key     string    `json:"key,omitempty"`
}

func (s *Server) userOut(u store.User) userJSON {
	n, b := s.st.Usage(u.ID)
	return userJSON{ID: u.ID, Name: u.Name, Admin: u.Admin, Created: u.Created, Devices: len(s.st.Devices(u.ID)), Items: n, Bytes: b}
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	out := []userJSON{}
	for _, u := range s.st.Users() {
		out = append(out, s.userOut(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	var req struct {
		Name  string `json:"name"`
		Admin bool   `json:"admin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		httpError(w, http.StatusBadRequest, "Name fehlt")
		return
	}
	u, token, err := s.st.CreateUser(cleanLabel(req.Name, 60), req.Admin)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := s.userOut(*u)
	out.Key = token
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	var req struct {
		Name  *string `json:"name"`
		Admin *bool   `json:"admin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if req.Name != nil {
		n := cleanLabel(*req.Name, 60)
		req.Name = &n
	}
	u, err := s.st.UpdateUser(r.PathValue("id"), req.Name, req.Admin)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.userOut(*u))
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	id := r.PathValue("id")
	if _, err := s.st.DeleteUser(id); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.closeUser(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminResetUser(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	id := r.PathValue("id")
	token, err := s.st.ResetToken(id)
	if err != nil {
		httpError(w, http.StatusNotFound, err.Error())
		return
	}
	s.hub.closeUser(id)
	writeJSON(w, http.StatusOK, map[string]string{"key": token})
}
