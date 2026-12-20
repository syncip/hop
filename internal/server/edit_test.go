package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestEditItem(t *testing.T) {
	ts, other, key := setup(t)
	var it itemJSON
	_, b := do(t, "POST", ts.URL+"/api/v1/items/text", key, `{"text":"alt"}`)
	_ = json.Unmarshal(b, &it)
	if r, _ := do(t, "PATCH", ts.URL+"/api/v1/items/"+it.ID, other, `{"text":"x"}`); r.StatusCode != 404 {
		t.Fatalf("foreign edit: %d", r.StatusCode)
	}
	if r, _ := do(t, "PATCH", ts.URL+"/api/v1/items/"+it.ID, key, `{"text":""}`); r.StatusCode != 400 {
		t.Fatalf("empty edit: %d", r.StatusCode)
	}
	r, b := do(t, "PATCH", ts.URL+"/api/v1/items/"+it.ID, key, `{"text":"neu ✓"}`)
	_ = json.Unmarshal(b, &it)
	if r.StatusCode != 200 || it.Text != "neu ✓" || it.Size != int64(len("neu ✓")) || it.Edited.IsZero() {
		t.Fatalf("edit: %d %s", r.StatusCode, b)
	}

	// files: rename, range requests and inline playback for media
	r, b = do(t, "POST", ts.URL+"/api/v1/items/file?name=clip.mp4", key, "0123456789", "Content-Type", "application/octet-stream")
	_ = json.Unmarshal(b, &it)
	if r.StatusCode != 201 || it.Mime != "video/mp4" {
		t.Fatalf("upload: %d %s", r.StatusCode, b)
	}
	if r, _ := do(t, "PATCH", ts.URL+"/api/v1/items/"+it.ID, key, `{"text":"x"}`); r.StatusCode != 400 {
		t.Fatalf("text edit on file: %d", r.StatusCode)
	}
	_, b = do(t, "PATCH", ts.URL+"/api/v1/items/"+it.ID, key, `{"file_name":"../urlaub.mp4"}`)
	_ = json.Unmarshal(b, &it)
	if it.FileName != "urlaub.mp4" {
		t.Fatalf("rename: %s", b)
	}
	r, b = do(t, "GET", ts.URL+it.DownloadURL+"?inline=1", "", "", "Range", "bytes=2-5")
	if r.StatusCode != 206 || string(b) != "2345" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "inline") {
		t.Fatalf("range: %d %q %s", r.StatusCode, b, r.Header.Get("Content-Disposition"))
	}
}

func TestYouTubeID(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=1": "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ":                    "dQw4w9WgXcQ",
		"https://m.youtube.com/shorts/dQw4w9WgXcQ":        "dQw4w9WgXcQ",
		"https://www.youtube.com/channel/abc":             "",
		"https://example.com/watch?v=dQw4w9WgXcQ":         "",
	} {
		u, _ := url.Parse(in)
		if got := youTubeID(u); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestLinkPreview(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><head><title>Fallback</title>
<meta property="og:title" content="Tom &amp; Jerry">
<meta content="/bild.jpg" property='og:image'>
<meta name="description" content="Beschreibung">
</head><body><meta property="og:title" content="falsch"></body></html>`)
	}))
	defer page.Close()

	p := newPreviewer()
	if _, err := p.get(context.Background(), page.URL); err == nil {
		t.Fatal("private address must be refused")
	}
	p = newPreviewer()
	p.allowPrivate = true
	got, err := p.get(context.Background(), page.URL+"/x#frag")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Tom & Jerry" || got.Description != "Beschreibung" || got.Image != page.URL+"/bild.jpg" {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "ftp://x"} {
		if _, err := p.get(context.Background(), bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "192.168.0.1", "169.254.169.254", "::1", "fd00::1", "100.64.1.1", "0.0.0.0"} {
		if publicIP(net.ParseIP(ip)) {
			t.Errorf("%s treated as public", ip)
		}
	}
	if !publicIP(net.ParseIP("1.1.1.1")) {
		t.Error("1.1.1.1 should be public")
	}
}
