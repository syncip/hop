package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

type Item struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Text        string    `json:"text"`
	FileName    string    `json:"file_name"`
	Mime        string    `json:"mime"`
	Size        int64     `json:"size"`
	Created     time.Time `json:"created"`
	Expires     time.Time `json:"expires"`
	DeviceID    string    `json:"device_id"`
	DeviceName  string    `json:"device_name"`
	DownloadURL string    `json:"download_url"`
}

// Title is a short one-line description used in menus and lists.
func (it Item) Title(max int) string {
	s := it.FileName
	if it.Kind == "text" {
		s = strings.Join(strings.Fields(it.Text), " ")
	}
	r := []rune(s)
	if len(r) > max {
		s = string(r[:max-1]) + "…"
	}
	return s
}

type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Platform string    `json:"platform"`
	LastSeen time.Time `json:"last_seen"`
	Online   bool      `json:"online"`
}

type Me struct {
	User struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Admin bool   `json:"admin"`
	} `json:"user"`
	Server struct {
		Version string `json:"version"`
		TTL     int64  `json:"ttl"`
		MaxTTL  int64  `json:"max_ttl"`
		MaxFile int64  `json:"max_file"`
		MaxText int    `json:"max_text"`
	} `json:"server"`
}

type API struct {
	Cfg      *Config
	Platform string
	hc       *http.Client
}

func NewAPI(cfg *Config) *API {
	return &API{Cfg: cfg, Platform: runtime.GOOS, hc: &http.Client{Timeout: 0}}
}

type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string { return e.Msg }

func IsUnauthorized(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusUnauthorized
}

func (a *API) req(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	r, err := http.NewRequestWithContext(ctx, method, a.Cfg.Server+path, body)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+a.Cfg.Key)
	r.Header.Set("X-Device-Id", a.Cfg.DeviceID)
	r.Header.Set("X-Device-Name", url.QueryEscape(a.Cfg.DeviceName))
	r.Header.Set("X-Device-Platform", a.Platform)
	r.Header.Set("User-Agent", "wurmloch-client")
	return r, nil
}

func (a *API) do(r *http.Request, out any) error {
	resp, err := a.hc.Do(r)
	if err != nil {
		return fmt.Errorf("Server nicht erreichbar: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return &APIError{Status: resp.StatusCode, Msg: e.Error}
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (a *API) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = strings.NewReader(string(b))
	}
	r, err := a.req(ctx, method, path, body)
	if err != nil {
		return err
	}
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	return a.do(r, out)
}

func timeout(sec int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), time.Duration(sec)*time.Second)
}

func (a *API) Me() (*Me, error) {
	ctx, cancel := timeout(15)
	defer cancel()
	var m Me
	return &m, a.call(ctx, "GET", "/api/v1/me", nil, &m)
}

func (a *API) Items() ([]Item, error) {
	ctx, cancel := timeout(20)
	defer cancel()
	var r struct{ Items []Item }
	return r.Items, a.call(ctx, "GET", "/api/v1/items", nil, &r)
}

func (a *API) Devices() ([]Device, error) {
	ctx, cancel := timeout(15)
	defer cancel()
	var r struct{ Devices []Device }
	return r.Devices, a.call(ctx, "GET", "/api/v1/devices", nil, &r)
}

func (a *API) SendText(text string, ttl time.Duration) (*Item, error) {
	ctx, cancel := timeout(30)
	defer cancel()
	var it Item
	return &it, a.call(ctx, "POST", "/api/v1/items/text", map[string]any{"text": text, "ttl": int64(ttl.Seconds())}, &it)
}

// SendFile uploads a file; progress (may be nil) is called with the bytes sent so far.
func (a *API) SendFile(path string, ttl time.Duration, progress func(sent, total int64)) (*Item, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, fmt.Errorf("%s ist ein Ordner – bitte vorher zippen", path)
	}
	return a.SendReader(filepath.Base(path), f, st.Size(), ttl, progress)
}

func (a *API) SendReader(name string, rd io.Reader, size int64, ttl time.Duration, progress func(sent, total int64)) (*Item, error) {
	if progress != nil {
		rd = &progressReader{r: rd, total: size, fn: progress}
	}
	q := url.Values{"name": {name}}
	if ttl > 0 {
		q.Set("ttl", strconv.FormatInt(int64(ttl.Seconds()), 10))
	}
	r, err := a.req(context.Background(), "POST", "/api/v1/items/file?"+q.Encode(), rd)
	if err != nil {
		return nil, err
	}
	if size >= 0 {
		r.ContentLength = size
	}
	if ct := mime.TypeByExtension(filepath.Ext(name)); ct != "" {
		r.Header.Set("Content-Type", ct)
	} else {
		r.Header.Set("Content-Type", "application/octet-stream")
	}
	var it Item
	return &it, a.do(r, &it)
}

type progressReader struct {
	r     io.Reader
	sent  int64
	total int64
	fn    func(int64, int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.sent += int64(n)
	p.fn(p.sent, p.total)
	return n, err
}

func (a *API) Delete(id string) error {
	ctx, cancel := timeout(15)
	defer cancel()
	return a.call(ctx, "DELETE", "/api/v1/items/"+url.PathEscape(id), nil, nil)
}

func (a *API) Clear() error {
	ctx, cancel := timeout(15)
	defer cancel()
	return a.call(ctx, "DELETE", "/api/v1/items", nil, nil)
}

func (a *API) Unregister() error {
	ctx, cancel := timeout(10)
	defer cancel()
	return a.call(ctx, "DELETE", "/api/v1/devices/"+url.PathEscape(a.Cfg.DeviceID), nil, nil)
}

// Download stores a file item in dir and returns the path. Existing files are not overwritten.
func (a *API) Download(it Item, dir string, progress func(got, total int64)) (string, error) {
	r, err := a.req(context.Background(), "GET", "/api/v1/items/"+url.PathEscape(it.ID)+"/content", nil)
	if err != nil {
		return "", err
	}
	resp, err := a.hc.Do(r)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", &APIError{Status: resp.StatusCode, Msg: "Download fehlgeschlagen: " + resp.Status}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := uniquePath(filepath.Join(dir, filepath.Base(it.FileName)))
	f, err := os.OpenFile(path+".part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	var rd io.Reader = resp.Body
	if progress != nil {
		rd = &progressReader{r: rd, total: it.Size, fn: progress}
	}
	_, err = io.Copy(f, rd)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path + ".part")
		return "", err
	}
	return path, os.Rename(path+".part", path)
}

func uniquePath(p string) string {
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		c := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(c); errors.Is(err, os.ErrNotExist) {
			return c
		}
	}
}

// Event is a live message from the server.
type Event struct {
	Type    string   `json:"type"`
	Item    *Item    `json:"item"`
	IDs     []string `json:"ids"`
	Devices []Device `json:"devices"`
}

// Listen keeps a websocket open and calls fn for each event until ctx ends.
// onState reports connection changes. Reconnects with backoff.
func (a *API) Listen(ctx context.Context, fn func(Event), onState func(online bool, err error)) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := a.listenOnce(ctx, fn, func() { backoff = time.Second; onState(true, nil) })
		if ctx.Err() != nil {
			return
		}
		onState(false, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (a *API) listenOnce(ctx context.Context, fn func(Event), connected func()) error {
	u := strings.Replace(a.Cfg.Server, "http", "ws", 1) + "/api/v1/ws?" + url.Values{
		"device": {a.Cfg.DeviceID}, "name": {a.Cfg.DeviceName}, "platform": {a.Platform},
	}.Encode()
	h := http.Header{}
	h.Set("Authorization", "Bearer "+a.Cfg.Key)
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	c, resp, err := websocket.Dial(dctx, u, &websocket.DialOptions{HTTPHeader: h})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return &APIError{Status: 401, Msg: "Schlüssel ungültig"}
		}
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(8 << 20)
	connected()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return err
		}
		var ev Event
		if json.Unmarshal(data, &ev) == nil {
			fn(ev)
		}
	}
}
