package server

import (
	"fmt"
	"html/template"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/syncip/hop/internal/store"
)

// Public share links: /s/{token} shows a small page for people without hop,
// /s/{token}/dl delivers the content. A link stops working when the item is
// unshared, deleted or expires.

var sharePage = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="de"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>{{.Title}} – hop</title>
<link rel="icon" href="/icon.svg">
<link rel="stylesheet" href="/share.css">
</head><body>
<main class="share">
  <header><img src="/icon.svg" alt="" width="36" height="36"><span>hop</span></header>
  {{if .Missing}}
  <h1>Link nicht mehr gültig</h1>
  <p class="muted">Der Inhalt ist abgelaufen, wurde gelöscht oder nicht mehr geteilt.</p>
  {{else}}
  <p class="muted">Jemand hat {{if .IsText}}einen Text{{else}}eine Datei{{end}} mit dir geteilt.</p>
  {{if .IsText}}
    <pre id="text">{{.Text}}</pre>
    <div class="row">
      <button id="copy" type="button">Kopieren</button>
      <a class="button secondary" href="{{.DL}}?download=1">Als Datei laden</a>
    </div>
  {{else}}
    {{if .IsImage}}<img class="preview" src="{{.DL}}?inline=1" alt="">{{end}}
    {{if .IsVideo}}<video class="preview" src="{{.DL}}?inline=1" controls preload="metadata" playsinline></video>{{end}}
    {{if .IsAudio}}<audio class="preview-audio" src="{{.DL}}?inline=1" controls preload="metadata"></audio>{{end}}
    <h1 class="name">{{.Title}}</h1>
    <p class="muted">{{.Size}}</p>
    <a class="button" href="{{.DL}}">Herunterladen</a>
  {{end}}
  <p class="muted small">{{if .ExpiresISO}}Verfügbar bis <time datetime="{{.ExpiresISO}}">{{.Expires}}</time>.{{else}}Läuft nicht ab.{{end}}</p>
  {{end}}
</main>
<script src="/share.js"></script>
</body></html>`))

// shareItem looks up the shared item. On failure it returns the HTTP status to answer with.
func (s *Server) shareItem(r *http.Request) (*store.Item, int) {
	ip := s.clientIP(r)
	if s.fails.blocked(ip) {
		return nil, http.StatusTooManyRequests
	}
	it, err := s.st.ItemByShare(r.PathValue("token"))
	if err != nil {
		s.fails.fail(ip)
		return nil, http.StatusNotFound
	}
	return it, 0
}

func (s *Server) handleSharePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'self'; script-src 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	it, status := s.shareItem(r)
	if it == nil {
		w.WriteHeader(status)
		_ = sharePage.Execute(w, map[string]any{"Missing": true, "Title": "Nicht gefunden"})
		return
	}
	title := it.FileName
	if it.Kind == "text" {
		title = "Geteilter Text"
	}
	expires, iso := "", ""
	if it.Expires.Before(store.Never) {
		expires = it.Expires.UTC().Format("02.01.2006, 15:04") + " UTC"
		iso = it.Expires.UTC().Format(time.RFC3339)
	}
	mime := itemMime(it)
	_ = sharePage.Execute(w, map[string]any{
		"Title":      title,
		"IsText":     it.Kind == "text",
		"IsImage":    strings.HasPrefix(mime, "image/") && mime != "image/svg+xml",
		"IsVideo":    strings.HasPrefix(mime, "video/"),
		"IsAudio":    strings.HasPrefix(mime, "audio/"),
		"Text":       it.Text,
		"Size":       humanBytes(it.Size),
		"DL":         "/s/" + it.ShareToken + "/dl",
		"Expires":    expires,
		"ExpiresISO": iso,
	})
}

func (s *Server) handleShareDownload(w http.ResponseWriter, r *http.Request) {
	it, status := s.shareItem(r)
	if it == nil {
		httpError(w, status, "Link nicht mehr gültig")
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if it.Kind == "text" && r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "hop-" + it.Created.Format("20060102-150405") + ".txt"}))
	}
	s.serveItemFile(w, r, it)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return strings.Replace(fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp]), ".", ",", 1)
}
