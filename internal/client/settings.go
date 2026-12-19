package client

import (
	"crypto/rand"
	"encoding/hex"
	"html/template"
	"net"
	"net/http"
	"strings"
	"sync"
)

// SettingsUI serves a small local settings page (127.0.0.1 only, random secret path).
type SettingsUI struct {
	Cfg     *Config
	OnSaved func()

	once sync.Once
	url  string
	err  error
}

var settingsTpl = template.Must(template.New("s").Parse(`<!DOCTYPE html>
<html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Wurmloch – Einstellungen</title>
<style>
:root{color-scheme:light dark;font-family:system-ui,"Segoe UI",sans-serif;--a:#6a4cff}
body{margin:0;background:Canvas;color:CanvasText;display:grid;place-items:center;min-height:100vh}
form{width:min(460px,92vw);display:grid;gap:14px;padding:28px;border:1px solid #8884;border-radius:16px}
h1{margin:0;font-size:22px} label{display:grid;gap:5px;font-size:13px;opacity:.9}
input[type=text],input[type=password]{font:inherit;padding:9px 11px;border:1px solid #8886;border-radius:8px;background:transparent;color:inherit}
.row{display:flex;gap:8px;align-items:center;font-size:14px} button{font:inherit;padding:10px;border:0;border-radius:8px;background:var(--a);color:#fff;cursor:pointer}
.keyrow{display:flex;gap:6px}.keyrow input{flex:1;font-family:ui-monospace,Consolas,monospace}
button.small{padding:6px 10px;background:transparent;color:inherit;border:1px solid #8886;font-size:13px}
.err{color:#d43c3c}.ok{color:#1f9d55}.hint{font-size:12px;opacity:.7;margin:0}
</style></head><body>
<form method="post">
<h1>Wurmloch</h1>
{{if .Err}}<p class="err">{{.Err}}</p>{{end}}{{if .OK}}<p class="ok">Gespeichert und verbunden als „{{.User}}“. Du kannst dieses Fenster schließen.</p>{{end}}
<label>Kopplungs-Link (optional, ersetzt Server + Schlüssel)<input type="text" name="link" placeholder="wurmloch://pair?..."></label>
<label>Server<input type="text" name="server" value="{{.C.Server}}" placeholder="https://clip.example.com"></label>
<label>Schlüssel (wie ein Passwort behandeln)
<span class="keyrow"><input type="password" id="key" name="key" value="{{.C.Key}}" placeholder="xxxxxxxx-xxxx-4xxx-xxxx-xxxxxxxxxxxx" autocomplete="off" spellcheck="false">
<button type="button" class="small" id="show">Anzeigen</button><button type="button" class="small" id="copy">Kopieren</button></span></label>
<label>Name dieses Geräts<input type="text" name="name" value="{{.C.DeviceName}}" maxlength="60"></label>
<label>Download-Ordner<input type="text" name="dl" value="{{.Downloads}}"></label>
<div class="row"><input type="checkbox" name="send" id="s" {{if .C.AutoSend}}checked{{end}}><label for="s">Kopierten Text automatisch senden</label></div>
<div class="row"><input type="checkbox" name="recv" id="r" {{if .C.AutoReceive}}checked{{end}}><label for="r">Empfangenen Text automatisch in die Zwischenablage</label></div>
<p class="hint">Inhalte, die Passwort-Manager als vertraulich markieren, werden nie automatisch gesendet.</p>
<p class="hint">Konfiguration: {{.Path}}</p>
<button type="submit">Speichern &amp; verbinden</button>
</form>
<script>
const k = document.getElementById('key'), show = document.getElementById('show'), copy = document.getElementById('copy');
let t;
show.onclick = () => {
  const vis = k.type === 'password';
  k.type = vis ? 'text' : 'password';
  show.textContent = vis ? 'Verbergen' : 'Anzeigen';
  clearTimeout(t);
  if (vis) t = setTimeout(() => { k.type = 'password'; show.textContent = 'Anzeigen'; }, 20000);
};
copy.onclick = async () => {
  try { await navigator.clipboard.writeText(k.value); }
  catch (e) { const ty = k.type; k.type = 'text'; k.select(); document.execCommand('copy'); k.type = ty; }
  copy.textContent = 'Kopiert ✓';
  setTimeout(() => copy.textContent = 'Kopieren', 1500);
};
</script>
</body></html>`))

func (s *SettingsUI) URL() (string, error) {
	s.once.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			s.err = err
			return
		}
		var b [16]byte
		_, _ = rand.Read(b[:])
		secret := "/" + hex.EncodeToString(b[:]) + "/"
		mux := http.NewServeMux()
		mux.HandleFunc(secret, s.handle)
		go func() { _ = http.Serve(ln, mux) }()
		s.url = "http://" + ln.Addr().String() + secret
	})
	return s.url, s.err
}

func (s *SettingsUI) handle(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{"C": s.Cfg, "Path": s.Cfg.Path(), "Downloads": s.Cfg.Downloads()}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != "" && !strings.HasPrefix(s.url, r.Header.Get("Origin")) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_ = r.ParseForm()
		c := *s.Cfg
		server, key := r.FormValue("server"), strings.ToLower(strings.TrimSpace(r.FormValue("key")))
		var err error
		if link := strings.TrimSpace(r.FormValue("link")); link != "" {
			server, key, err = ParsePairLink(link)
		}
		if err == nil {
			server, err = NormalizeServer(server)
		}
		c.Server, c.Key = server, key
		if n := strings.TrimSpace(r.FormValue("name")); n != "" {
			c.DeviceName = n
		}
		c.AutoSend = r.FormValue("send") != ""
		c.AutoReceive = r.FormValue("recv") != ""
		if dl := strings.TrimSpace(r.FormValue("dl")); dl != "" && dl != defaultDownloads() {
			c.DownloadDir = dl
		} else {
			c.DownloadDir = ""
		}
		var me *Me
		if err == nil {
			me, err = NewAPI(&c).Me()
		}
		if err != nil {
			data["C"] = &c
			data["Err"] = "Verbindung fehlgeschlagen: " + err.Error()
			_ = settingsTpl.Execute(w, data)
			return
		}
		*s.Cfg = c
		if err := s.Cfg.Save(); err != nil {
			data["Err"] = "Speichern fehlgeschlagen: " + err.Error()
			_ = settingsTpl.Execute(w, data)
			return
		}
		data["OK"], data["User"] = true, me.User.Name
		if s.OnSaved != nil {
			go s.OnSaved()
		}
	}
	_ = settingsTpl.Execute(w, data)
}
