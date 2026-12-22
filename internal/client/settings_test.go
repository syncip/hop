package client

import (
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsOptions(t *testing.T) {
	t.Setenv("HOP_CONFIG", filepath.Join(t.TempDir(), "hop.json"))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Server, cfg.Key, cfg.AutoSend = "https://clip.example.com", strings.Repeat("a", 32), true
	changed := 0
	ui := &SettingsUI{Cfg: cfg, OnOption: func() { changed++ }}
	page, err := ui.URL()
	if err != nil {
		t.Fatal(err)
	}
	set := func(name, value, origin string) (int, string) {
		req, _ := http.NewRequest("POST", page+"set", strings.NewReader(url.Values{"name": {name}, "value": {value}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}

	if code, _ := set("send", "", "https://evil.example"); code != http.StatusForbidden || !cfg.AutoSend {
		t.Fatalf("foreign origin: status %d, AutoSend %v", code, cfg.AutoSend)
	}
	u, _ := url.Parse(page)
	if code, body := set("send", "", "http://"+u.Host); code != 200 || strings.Contains(body, "error") || cfg.AutoSend {
		t.Fatalf("send off: %d %s", code, body)
	}
	set("mask", "", "")
	set("popup", "", "")
	set("taskbar", "", "")
	set("hk_send", "aus", "")
	saved, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.AutoSend || !saved.ShowSecrets || !saved.NoClipPopup || !saved.NoTaskbar || saved.SendHotkey() != "" {
		t.Fatalf("not saved: %+v", saved)
	}
	if _, body := set("hk_recv", cfg.HistoryHotkey(), ""); !strings.Contains(body, "error") {
		t.Fatalf("shortcut used twice was accepted: %s", body)
	}
	if _, body := set("nonsense", "1", ""); !strings.Contains(body, "error") {
		t.Fatalf("unknown option was accepted: %s", body)
	}
	if changed != 5 {
		t.Fatalf("OnOption called %d times, want 5", changed)
	}

	res, err := http.Get(page)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if !strings.HasSuffix(strings.TrimSpace(string(b)), "</html>") || strings.Contains(string(b), "ZgotmplZ") {
		t.Fatal("settings page is incomplete")
	}
}
