package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/syncip/wurmloch/internal/store"
)

func TestShareLink(t *testing.T) {
	ts, other, key := setup(t)
	_, b := do(t, "POST", ts.URL+"/api/v1/items/text", key, `{"text":"<b>öffentlich</b>"}`)
	var it itemJSON
	_ = json.Unmarshal(b, &it)
	if r, _ := do(t, "POST", ts.URL+"/api/v1/items/"+it.ID+"/share", other, ""); r.StatusCode != 404 {
		t.Fatalf("foreign share: %d", r.StatusCode)
	}
	r, b := do(t, "POST", ts.URL+"/api/v1/items/"+it.ID+"/share", key, "")
	_ = json.Unmarshal(b, &it)
	if r.StatusCode != 200 || !strings.HasPrefix(it.ShareURL, "/s/") || len(it.ShareURL) < 20 {
		t.Fatalf("share: %d %s", r.StatusCode, b)
	}
	r, b = do(t, "GET", ts.URL+it.ShareURL, "", "")
	if r.StatusCode != 200 || !strings.Contains(string(b), "&lt;b&gt;öffentlich") || strings.Contains(string(b), "<b>öff") {
		t.Fatalf("page: %d %s", r.StatusCode, b)
	}
	if _, b = do(t, "GET", ts.URL+it.ShareURL+"/dl", "", ""); string(b) != "<b>öffentlich</b>" {
		t.Fatalf("dl: %s", b)
	}
	link := it.ShareURL
	do(t, "DELETE", ts.URL+"/api/v1/items/"+it.ID+"/share", key, "")
	if r, _ = do(t, "GET", ts.URL+link+"/dl", "", ""); r.StatusCode != 404 {
		t.Fatalf("after unshare: %d", r.StatusCode)
	}
}

func TestDefaultTTLAndNever(t *testing.T) {
	st, _ := store.Open(t.TempDir())
	_, key, _ := st.CreateUser("A", false)
	s := New(Config{DataDir: t.TempDir(), TTL: time.Hour, MaxTTL: 0, MaxFile: 1 << 20, MaxText: 1 << 16, MaxItems: 10}, st)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	if r, b := do(t, "PATCH", ts.URL+"/api/v1/me", key, `{"default_ttl":600}`); r.StatusCode != 200 || !strings.Contains(string(b), `"default_ttl":600`) {
		t.Fatalf("patch me: %d %s", r.StatusCode, b)
	}
	var it itemJSON
	_, b := do(t, "POST", ts.URL+"/api/v1/items/text", key, `{"text":"a"}`)
	_ = json.Unmarshal(b, &it)
	if d := time.Until(it.Expires); d < 9*time.Minute || d > 11*time.Minute {
		t.Fatalf("default ttl not applied: %v", d)
	}
	_, b = do(t, "PATCH", ts.URL+"/api/v1/items/"+it.ID, key, `{"ttl":-1}`)
	_ = json.Unmarshal(b, &it)
	if !it.Never {
		t.Fatalf("never: %s", b)
	}
	do(t, "PATCH", ts.URL+"/api/v1/me", key, `{"default_ttl":-1}`)
	_, b = do(t, "POST", ts.URL+"/api/v1/items/text", key, `{"text":"b"}`)
	if !strings.Contains(string(b), `"never":true`) {
		t.Fatalf("default never: %s", b)
	}
}

func TestNeverRejectedWhenLimited(t *testing.T) {
	ts, _, key := setup(t) // MaxTTL 24h
	if r, _ := do(t, "PATCH", ts.URL+"/api/v1/me", key, `{"default_ttl":-1}`); r.StatusCode != 400 {
		t.Fatalf("got %d", r.StatusCode)
	}
	var it itemJSON
	_, b := do(t, "POST", ts.URL+"/api/v1/items/text", key, `{"text":"a","ttl":-1}`)
	_ = json.Unmarshal(b, &it)
	if it.Never || time.Until(it.Expires) > 25*time.Hour {
		t.Fatalf("limit ignored: %s", b)
	}
}
