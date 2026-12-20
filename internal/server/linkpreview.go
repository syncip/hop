package server

// Link previews: GET /api/v1/preview?url=… returns title, description and image of a
// web page (Open Graph / Twitter Card / <title>), YouTube via oEmbed. The server
// fetches the page itself so the clients need no CORS tricks – with guards against
// requests into the local network (only public IPs, also after redirects), a short
// timeout, a size limit and a cache.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

type linkPreview struct {
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Image       string `json:"image,omitempty"`
	Site        string `json:"site,omitempty"`
	Kind        string `json:"kind,omitempty"` // "video" for YouTube/Twitch/Vimeo …
}

type previewEntry struct {
	p   linkPreview
	err bool
	at  time.Time
}

type previewer struct {
	mu     sync.Mutex
	cache  map[string]previewEntry
	client *http.Client
	// allowPrivate disables the public-IP check (tests only).
	allowPrivate bool
}

func newPreviewer() *previewer {
	p := &previewer{cache: map[string]previewEntry{}}
	dialer := &net.Dialer{
		Timeout: 4 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			if p.allowPrivate {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || !publicIP(ip) {
				return fmt.Errorf("Adresse %s ist nicht öffentlich", host)
			}
			return nil
		},
	}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
		Proxy:                 nil,
	}
	p.client = &http.Client{
		Transport: tr,
		Timeout:   8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 {
				return errors.New("zu viele Weiterleitungen")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("ungültige Weiterleitung")
			}
			return nil
		},
	}
	return p
}

func publicIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// 100.64.0.0/10 (CGNAT), 0.0.0.0/8, 192.0.0.0/24, 198.18.0.0/15, 240.0.0.0/4
		switch {
		case v4[0] == 100 && v4[1]&0xc0 == 64, v4[0] == 0, v4[0] == 192 && v4[1] == 0 && v4[2] == 0,
			v4[0] == 198 && (v4[1] == 18 || v4[1] == 19), v4[0] >= 240:
			return false
		}
	}
	return true
}

const previewTTL = 6 * time.Hour

func (p *previewer) get(ctx context.Context, raw string) (linkPreview, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2048 {
		return linkPreview{}, errors.New("ungültige Adresse")
	}
	u.Fragment = ""
	key := u.String()
	p.mu.Lock()
	if e, ok := p.cache[key]; ok && time.Since(e.at) < previewTTL {
		p.mu.Unlock()
		if e.err {
			return linkPreview{}, errors.New("keine Vorschau")
		}
		return e.p, nil
	}
	p.mu.Unlock()

	res, err := p.fetch(ctx, u)
	p.mu.Lock()
	if len(p.cache) > 1000 {
		for k, e := range p.cache {
			if time.Since(e.at) > previewTTL || len(p.cache) > 800 {
				delete(p.cache, k)
			}
		}
	}
	p.cache[key] = previewEntry{p: res, err: err != nil, at: time.Now()}
	p.mu.Unlock()
	return res, err
}

var ytIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// youTubeID extracts the video id of youtube.com/watch?v=, youtu.be/, /shorts/, /live/ and /embed/ links.
func youTubeID(u *url.URL) string {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	host = strings.TrimPrefix(host, "m.")
	var id string
	switch host {
	case "youtu.be":
		id = strings.Trim(u.Path, "/")
	case "youtube.com", "music.youtube.com", "youtube-nocookie.com":
		if v := u.Query().Get("v"); v != "" {
			id = v
		} else {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) == 2 && (parts[0] == "shorts" || parts[0] == "live" || parts[0] == "embed") {
				id = parts[1]
			}
		}
	}
	if ytIDRe.MatchString(id) {
		return id
	}
	return ""
}

func (p *previewer) fetch(ctx context.Context, u *url.URL) (linkPreview, error) {
	out := linkPreview{URL: u.String(), Site: strings.TrimPrefix(u.Hostname(), "www.")}
	if id := youTubeID(u); id != "" {
		out.Kind = "video"
		out.Site = "YouTube"
		out.Image = "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
		var o struct {
			Title  string `json:"title"`
			Author string `json:"author_name"`
		}
		if err := p.getJSON(ctx, "https://www.youtube.com/oembed?format=json&url="+url.QueryEscape("https://www.youtube.com/watch?v="+id), &o); err == nil {
			out.Title = o.Title
			out.Description = o.Author
		}
		if out.Title == "" { // oEmbed is sometimes refused (403): read the video page instead
			if wu, err := url.Parse("https://www.youtube.com/watch?v=" + id); err == nil {
				if pg, err := p.page(ctx, wu); err == nil {
					out.Title = pg.Title
				}
			}
		}
		if out.Title == "" {
			out.Title = "YouTube-Video"
		}
		return out, nil
	}

	pg, err := p.page(ctx, u)
	if err != nil {
		return out, err
	}
	if pg.Site == "" {
		pg.Site = out.Site
	}
	pg.URL = out.URL
	return pg, nil
}

// page fetches an HTML page (or image) and reads its preview metadata.
func (p *previewer) page(ctx context.Context, u *url.URL) (linkPreview, error) {
	out := linkPreview{URL: u.String()}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; hop-linkpreview; +https://github.com/syncip/hop)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5")
	req.Header.Set("Accept-Language", "de,en;q=0.8")
	resp, err := p.client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "image/") {
		out.Image = resp.Request.URL.String()
		out.Title = pathTitle(resp.Request.URL)
		return out, nil
	}
	if ct != "text/html" && ct != "application/xhtml+xml" {
		return out, errors.New("keine Webseite")
	}
	b := readHead(io.LimitReader(resp.Body, 3<<20))
	page := string(b)
	if !utf8.ValidString(page) {
		page = latin1(b)
	}
	meta := parseMeta(page)
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(meta[k]); v != "" {
				return v
			}
		}
		return ""
	}
	out.Title = pick("og:title", "twitter:title", "<title>")
	out.Description = pick("og:description", "twitter:description", "description")
	if s := pick("og:site_name"); s != "" {
		out.Site = s
	}
	if img := pick("og:image:secure_url", "og:image", "og:image:url", "twitter:image", "twitter:image:src"); img != "" {
		if iu, err := resp.Request.URL.Parse(img); err == nil && (iu.Scheme == "https" || iu.Scheme == "http") {
			out.Image = iu.String()
		}
	}
	h := strings.ToLower(u.Hostname())
	if t := pick("og:type"); strings.HasPrefix(t, "video") || strings.HasSuffix(h, "twitch.tv") || strings.HasSuffix(h, "vimeo.com") {
		out.Kind = "video"
	}
	if out.Title == "" && out.Image == "" {
		return out, errors.New("keine Vorschau")
	}
	out.Title = clip(out.Title, 200)
	out.Description = clip(out.Description, 300)
	return out, nil
}

func (p *previewer) getJSON(ctx context.Context, u string, v any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", "hop-linkpreview")
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(v)
}

var (
	metaTagRe = regexp.MustCompile(`(?is)<meta\s+[^>]*>`)
	attrRe    = regexp.MustCompile(`(?is)([a-z:_-]+)\s*=\s*("([^"]*)"|'([^']*)'|([^\s>]+))`)
	titleRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

// parseMeta collects <meta property|name=… content=…> values (first wins) and the <title>.
func parseMeta(page string) map[string]string {
	if i := strings.Index(strings.ToLower(page), "</head>"); i > 0 {
		page = page[:i]
	}
	m := map[string]string{}
	for _, tag := range metaTagRe.FindAllString(page, 200) {
		attrs := map[string]string{}
		for _, a := range attrRe.FindAllStringSubmatch(tag, -1) {
			attrs[strings.ToLower(a[1])] = a[3] + a[4] + a[5]
		}
		k := strings.ToLower(attrs["property"])
		if k == "" {
			k = strings.ToLower(attrs["name"])
		}
		if k == "" || attrs["content"] == "" {
			continue
		}
		if _, ok := m[k]; !ok {
			m[k] = html.UnescapeString(attrs["content"])
		}
	}
	if t := titleRe.FindStringSubmatch(page); t != nil {
		m["<title>"] = strings.Join(strings.Fields(html.UnescapeString(t[1])), " ")
	}
	return m
}

// readHead reads until </head> (pages like YouTube put megabytes of scripts before it).
func readHead(r io.Reader) []byte {
	var out []byte
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		start := len(out) - n - 8
		if start < 0 {
			start = 0
		}
		if strings.Contains(strings.ToLower(string(out[start:])), "</head>") || err != nil {
			return out
		}
	}
}

func pathTitle(u *url.URL) string {
	p := strings.Trim(u.Path, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	if p == "" {
		return u.Hostname()
	}
	if s, err := url.PathUnescape(p); err == nil {
		return s
	}
	return p
}

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request, c *reqCtx) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	p, err := s.preview.get(ctx, r.URL.Query().Get("url"))
	if err != nil {
		w.Header().Set("Cache-Control", "private, max-age=600")
		httpError(w, http.StatusNotFound, "keine Vorschau verfügbar")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	writeJSON(w, http.StatusOK, p)
}
