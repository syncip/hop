package client

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/syncip/hop/internal/fluent"
	"github.com/syncip/hop/internal/hotkey"
	"github.com/syncip/hop/internal/taskbar"
	"github.com/syncip/hop/internal/version"
)

// SettingsUI serves a small local settings page (127.0.0.1 only, random secret path).
type SettingsUI struct {
	Cfg      *Config
	OnSaved  func() // server, key or name changed: reconnect
	OnOption func() // a single option changed

	once sync.Once
	url  string
	err  error
}

// Every option takes effect at once; only the connection has a button, because it
// is checked against the server first.
var settingsTpl = template.Must(template.New("s").Funcs(template.FuncMap{"css": func() template.CSS { return template.CSS(fluent.CSS) }}).Parse(`<!DOCTYPE html>
<html lang="de" class="win"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>hop – Einstellungen</title>
<style>{{css}}</style></head><body>
{{define "toggle"}}<span class="c"><span class="on-off"></span><input type="checkbox" role="switch" name="{{.Name}}" aria-label="{{.Label}}" {{if .On}}checked{{end}}></span>{{end}}
{{define "hotkey"}}<div class="set"><div class="t">{{.Label}}<span class="d">{{.Hint}}</span></div><span class="c"><input type="text" class="hk" name="{{.Name}}" value="{{.Value}}" aria-label="{{.Label}}" readonly><button type="button" class="hkclear">Aus</button></span></div>{{end}}
<div class="settings-page">
<header>{{if .Configured}}<button type="button" class="ib" id="back" title="Zurück" aria-label="Zurück" hidden><i class="fi">&#xE72B;</i></button>{{end}}<h1>{{if .Configured}}hop auf diesem PC{{else}}hop einrichten{{end}}</h1></header>
{{if .Err}}<div class="bar-info err" role="alert"><i class="fi">&#xEA39;</i><span>{{.Err}}</span></div>{{end}}
{{if .OK}}<div class="bar-info ok" role="status"><i class="fi">&#xE930;</i><span>Verbunden als „{{.User}}“.</span></div>{{end}}

{{if .Configured}}
<h2>Senden und empfangen</h2>
<div class="set"><i class="fi">&#xE8C8;</i><div class="t">Kopierten Text automatisch senden<span class="d">Aus: nur per Tastenkürzel oder Tray-Menü. Vertrauliche Inhalte aus Passwort-Managern werden nie automatisch gesendet.</span></div>{{template "toggle" .TSend}}</div>
<div class="set"><i class="fi">&#xE77F;</i><div class="t">Empfangenen Text in die Zwischenablage übernehmen<span class="d">Danach lässt er sich mit Strg+V einfügen</span></div>{{template "toggle" .TRecv}}</div>
<div class="set"><i class="fi">&#xE896;</i><div class="t">Download-Ordner<span class="d">Hier landen Dateien aus hop</span></div><span class="c"><input type="text" name="dl" value="{{.Downloads}}" spellcheck="false" aria-label="Download-Ordner"></span></div>

<h2>Tastenkürzel</h2>
{{if .Hotkeys}}
{{template "hotkey" .HList}}{{template "hotkey" .HSend}}{{template "hotkey" .HRecv}}
<p class="muted small">Ins Feld klicken und die Kombination drücken (mit Strg, Alt oder Win).</p>
{{else}}
<div class="set"><div class="t">In den Tastatur-Einstellungen des Desktops festlegen<span class="d"><code>hop copy</code> sendet die Zwischenablage, <code>hop get --clip</code> holt den neuesten Text.</span></div></div>
{{end}}

<h2>Anzeige</h2>
{{if .Taskbar}}<div class="set"><i class="fi">&#xE90E;</i><div class="t">In der Taskleiste anzeigen<span class="d">Der neueste Inhalt neben den Systemsymbolen. Klick: Liste, Mittelklick: kopieren, Dateien darauf ziehen: senden</span></div>{{template "toggle" .TBar}}</div>{{end}}
<div class="set"><i class="fi">&#xED1A;</i><div class="t">Mögliche Passwörter verdecken<span class="d">Texte, die wie Passwörter oder Schlüssel aussehen, erscheinen im Tray-Menü und in Hinweisen als ••••</span></div>{{template "toggle" .TMask}}</div>
<div class="set"><i class="fi">&#xEA8F;</i><div class="t">Kurzer Hinweis beim Senden und Empfangen<span class="d">Lautlos und ohne Eintrag im Benachrichtigungscenter{{if .Taskbar}}. Entfällt, solange die Anzeige in der Taskleiste zu sehen ist{{end}}</span></div>{{template "toggle" .TPopup}}</div>

<h2>Start und Updates</h2>
<div class="set"><i class="fi">&#xE7E8;</i><div class="t">Beim Anmelden starten</div>{{template "toggle" .TStart}}</div>
<div class="set"><i class="fi">&#xE895;</i><div class="t">Automatisch nach Updates suchen<span class="d">hop {{.Version}}</span></div>{{template "toggle" .TUpdate}}</div>
{{end}}

<h2>Verbindung</h2>
<form method="post">
{{if not .Configured}}<div class="set"><i class="fi">&#xE71B;</i><div class="t">Kopplungs-Link<span class="d">Aus der Weboberfläche unter „Verbinden“. Server und Schlüssel sind dann nicht nötig.</span></div><span class="c"><input type="text" name="link" placeholder="hop://pair?…" spellcheck="false" aria-label="Kopplungs-Link" autofocus></span></div>{{end}}
<div class="set"><i class="fi">&#xE774;</i><div class="t">Server</div><span class="c"><input type="text" name="server" value="{{.C.Server}}" placeholder="https://clip.example.com" spellcheck="false" aria-label="Server"></span></div>
<div class="set"><i class="fi">&#xE8D7;</i><div class="t">Schlüssel<span class="d">Wie ein Passwort behandeln</span></div><span class="c"><input type="password" id="key" name="key" value="{{.C.Key}}" autocomplete="off" spellcheck="false" aria-label="Schlüssel"><button type="button" class="ib" id="show" title="Anzeigen" aria-label="Schlüssel anzeigen"><i class="fi">&#xE7B3;</i></button><button type="button" class="ib" id="copy" title="Kopieren" aria-label="Schlüssel kopieren"><i class="fi">&#xE8C8;</i></button></span></div>
<div class="set"><i class="fi">&#xE7F8;</i><div class="t">Name dieses Geräts</div><span class="c"><input type="text" name="name" value="{{.C.DeviceName}}" maxlength="60" aria-label="Name dieses Geräts"></span></div>
{{if .Configured}}<div class="set"><i class="fi">&#xE710;</i><div class="t">Weiteres Gerät verbinden<span class="d">Der Kopplungs-Link enthält Server und Schlüssel</span></div><span class="c"><button type="button" id="link" data-link="{{.Link}}">Kopplungs-Link kopieren</button></span></div>{{end}}
<p><button type="submit" class="primary">{{if .Configured}}Speichern und neu verbinden{{else}}Verbinden{{end}}</button></p>
</form>
<p class="muted small">Konfiguration: {{.Path}}</p>
</div>
<div id="toast" class="toast" style="position:fixed;left:50%;transform:translateX(-50%)" hidden></div>
<script>
const $ = (id) => document.getElementById(id), k = $("key");
let hideKey, hideToast;
function toast(m) {
  $("toast").textContent = m; $("toast").hidden = false;
  clearTimeout(hideToast); hideToast = setTimeout(() => ($("toast").hidden = true), 3500);
}
async function set(name, value) {
  try {
    const r = await (await fetch(location.pathname + "set", { method: "POST", body: new URLSearchParams({ name, value }) })).json();
    if (r.error) toast(r.error);
    return r;
  } catch (e) { toast("hop läuft nicht mehr – bitte neu starten"); return { error: "x" }; }
}
for (const c of document.querySelectorAll("input[type=checkbox]")) {
  const label = c.previousElementSibling, show = () => (label.textContent = c.checked ? "Ein" : "Aus");
  show();
  c.onchange = async () => { show(); const r = await set(c.name, c.checked ? "1" : ""); if (r.error) { c.checked = !c.checked; show(); } };
}
const dl = document.querySelector("[name=dl]");
if (dl) dl.onchange = async () => { const r = await set("dl", dl.value); if (r.value) dl.value = r.value; if (!r.error) toast("Gespeichert"); };
if ($("back") && window.chrome?.webview) {
  $("back").hidden = false;
  $("back").onclick = () => chrome.webview.postMessage(JSON.stringify({ cmd: "menu", tab: "settings" }));
}
$("show").onclick = () => {
  const vis = k.type === "password";
  k.type = vis ? "text" : "password";
  $("show").title = vis ? "Verbergen" : "Anzeigen";
  clearTimeout(hideKey);
  if (vis) hideKey = setTimeout(() => { k.type = "password"; $("show").title = "Anzeigen"; }, 20000);
};
async function copy(text) {
  try { await navigator.clipboard.writeText(text); }
  catch (e) { const t = document.createElement("textarea"); t.value = text; document.body.append(t); t.select(); document.execCommand("copy"); t.remove(); }
}
$("copy").onclick = async () => { await copy(k.value); toast("Schlüssel kopiert"); };
if ($("link")) $("link").onclick = async () => { await copy($("link").dataset.link); toast("Kopplungs-Link kopiert"); };
const names = { Control: "", Alt: "", Shift: "", Meta: "", OS: "", " ": "Leertaste", Insert: "Einfg", Home: "Pos1", End: "Ende", PageUp: "BildAuf", PageDown: "BildAb", Pause: "Pause" };
async function setKey(f, v) {
  const old = f.dataset.v ?? f.defaultValue;
  f.value = v;
  const r = await set(f.name, v);
  f.value = f.dataset.v = r.error ? old : r.value;
}
for (const f of document.querySelectorAll(".hk")) {
  f.addEventListener("keydown", (e) => {
    if (e.key === "Tab") return;
    e.preventDefault();
    if (e.key === "Escape") { f.blur(); return; }
    if (e.key === "Backspace" || e.key === "Delete") { setKey(f, "aus"); return; }
    const key = e.code.startsWith("Key") ? e.code.slice(3) : e.code.startsWith("Digit") ? e.code.slice(5) : /^F\d+$/.test(e.key) ? e.key : names[e.key];
    if (key === undefined || key === "") return; // modifier alone or unsupported key
    if (!(e.ctrlKey || e.altKey || e.metaKey)) { toast("Bitte mit Strg, Alt oder Win kombinieren"); return; }
    setKey(f, [e.ctrlKey && "Strg", e.altKey && "Alt", e.shiftKey && "Umschalt", e.metaKey && "Win", key].filter(Boolean).join("+"));
  });
}
for (const b of document.querySelectorAll(".hkclear")) b.onclick = () => setKey(b.previousElementSibling, "aus");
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
		mux.HandleFunc("POST "+secret+"set", s.handleSet)
		go func() { _ = http.Serve(ln, mux) }()
		s.url = "http://" + ln.Addr().String() + secret
	})
	return s.url, s.err
}

type toggle struct {
	Name, Label string
	On          bool
}

type hotkeyField struct{ Name, Label, Hint, Value string }

func (s *SettingsUI) data() map[string]any {
	c := s.Cfg
	return map[string]any{"C": c, "Configured": c.Configured(), "Path": c.Path(), "Downloads": c.Downloads(), "Version": version.Version,
		"Link": PairLink(c.Server, c.Key), "Hotkeys": hotkey.Supported(),
		"TSend":   toggle{"send", "Kopierten Text automatisch senden", c.AutoSend},
		"TRecv":   toggle{"recv", "Empfangenen Text in die Zwischenablage übernehmen", c.AutoReceive},
		"TMask":   toggle{"mask", "Mögliche Passwörter verdecken", !c.ShowSecrets},
		"TPopup":  toggle{"popup", "Kurzer Hinweis beim Senden und Empfangen", !c.NoClipPopup},
		"Taskbar": taskbar.Supported(),
		"TBar":    toggle{"taskbar", "In der Taskleiste anzeigen", !c.NoTaskbar},
		"TStart":  toggle{"autostart", "Beim Anmelden starten", AutostartEnabled()},
		"TUpdate": toggle{"updates", "Automatisch nach Updates suchen", !c.NoUpdateCheck},
		"HList":   hotkeyField{"hk_hist", "hop-Liste öffnen", "Wie Win+V: Ein Klick auf einen Eintrag fügt ihn ein", orOff(c.HistoryHotkey())},
		"HSend":   hotkeyField{"hk_send", "Markierung senden", "Kopiert die Markierung und sendet sie an hop", orOff(c.SendHotkey())},
		"HRecv":   hotkeyField{"hk_recv", "Neuesten Text holen", "Legt den neuesten Text aus hop in die Zwischenablage", orOff(c.ReceiveHotkey())},
	}
}

// foreign reports whether a request was sent by another website.
func (s *SettingsUI) foreign(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o != "" && !strings.HasPrefix(s.url, o+"/")
}

// handle shows the page and saves the connection.
func (s *SettingsUI) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		_ = settingsTpl.Execute(w, s.data())
		return
	}
	if s.foreign(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	c := *s.Cfg
	var err error
	c.Server, c.Key = r.FormValue("server"), strings.ToLower(strings.TrimSpace(r.FormValue("key")))
	if link := strings.TrimSpace(r.FormValue("link")); link != "" {
		c.Server, c.Key, err = ParsePairLink(link)
	}
	if err == nil {
		c.Server, err = NormalizeServer(c.Server)
	}
	if n := strings.TrimSpace(r.FormValue("name")); n != "" {
		c.DeviceName = n
	}
	var me *Me
	if err == nil {
		me, err = NewAPI(&c).Me()
	}
	if err == nil {
		old := *s.Cfg
		*s.Cfg = c
		if err = s.Cfg.Save(); err != nil {
			*s.Cfg = old
		}
	}
	data := s.data()
	if err != nil {
		data["C"] = &c // keep what was typed
		data["Err"] = "Nicht gespeichert: " + err.Error()
	} else {
		data["OK"], data["User"] = true, me.User.Name
		if s.OnSaved != nil {
			go s.OnSaved()
		}
	}
	_ = settingsTpl.Execute(w, data)
}

// handleSet changes one option and answers {"value": …} or {"error": …}.
func (s *SettingsUI) handleSet(w http.ResponseWriter, r *http.Request) {
	if s.foreign(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	value, err := s.set(r.FormValue("name"), strings.TrimSpace(r.FormValue("value")))
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	if s.OnOption != nil {
		s.OnOption()
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"value": value})
}

func (s *SettingsUI) set(name, v string) (string, error) {
	c, on := *s.Cfg, v != ""
	value := v
	switch name {
	case "send":
		c.AutoSend = on
	case "recv":
		c.AutoReceive = on
	case "mask":
		c.ShowSecrets = !on
	case "popup":
		c.NoClipPopup = !on
	case "taskbar":
		c.NoTaskbar = !on
	case "updates":
		c.NoUpdateCheck = !on
	case "autostart":
		return v, SetAutostart(on)
	case "dl":
		c.DownloadDir = v
		if v == defaultDownloads() {
			c.DownloadDir = ""
		}
		value = c.Downloads()
	case "hk_send", "hk_recv", "hk_hist":
		field, cur, def := &c.HotkeySend, c.SendHotkey(), DefaultHotkeySend
		if name == "hk_recv" {
			field, cur, def = &c.HotkeyReceive, c.ReceiveHotkey(), DefaultHotkeyReceive
		} else if name == "hk_hist" {
			field, cur, def = &c.HotkeyHistory, c.HistoryHotkey(), DefaultHotkeyHistory
		}
		if k, err := hotkey.Parse(v); err == nil && k.Text != cur {
			for _, other := range []string{c.SendHotkey(), c.ReceiveHotkey(), c.HistoryHotkey()} {
				if strings.EqualFold(other, k.Text) {
					return "", errors.New("Diese Kombination nutzt hop schon für etwas anderes")
				}
			}
		}
		var err error
		if *field, err = s.checkHotkey(v, cur, def); err != nil {
			return "", err
		}
		value = orOff(map[string]string{"hk_send": c.SendHotkey(), "hk_recv": c.ReceiveHotkey(), "hk_hist": c.HistoryHotkey()}[name])
	default:
		return "", errors.New("unbekannte Einstellung")
	}
	if err := c.Save(); err != nil {
		return "", err
	}
	*s.Cfg = c
	return value, nil
}

func orOff(v string) string {
	if v == "" {
		return HotkeyOff
	}
	return v
}

// checkHotkey validates a shortcut from the form and returns the value to store.
// A combination this client already holds counts as free.
func (s *SettingsUI) checkHotkey(v, current, def string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, HotkeyOff) {
		return HotkeyOff, nil
	}
	c, err := hotkey.Parse(v)
	if err != nil {
		return "", err
	}
	if c.Text != current {
		if err := hotkey.Check(c); err != nil {
			return "", err
		}
	}
	if c.Text == def {
		return "", nil
	}
	return c.Text, nil
}
