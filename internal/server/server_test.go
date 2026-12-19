package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/syncip/wurmloch/internal/store"
)

func setup(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, adminKey, _ := st.CreateUser("Admin", true)
	_, userKey, _ := st.CreateUser("Anna", false)
	s := New(Config{DataDir: t.TempDir(), TTL: time.Hour, MaxTTL: 24 * time.Hour, MaxFile: 1 << 20, MaxText: 1 << 16, MaxItems: 3}, st)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, adminKey, userKey
}

func do(t *testing.T, method, url, key, body string, hdr ...string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, b
}

func TestAuthAndIsolation(t *testing.T) {
	ts, admin, anna := setup(t)
	if r, _ := do(t, "GET", ts.URL+"/api/v1/items", "", ""); r.StatusCode != 401 {
		t.Fatalf("no key: got %d", r.StatusCode)
	}
	if r, _ := do(t, "GET", ts.URL+"/api/v1/items", "00000000-0000-4000-8000-000000000000", ""); r.StatusCode != 401 {
		t.Fatalf("wrong key: got %d", r.StatusCode)
	}
	if r, _ := do(t, "POST", ts.URL+"/api/v1/items/text", anna, `{"text":"geheim"}`); r.StatusCode != 201 {
		t.Fatalf("send: got %d", r.StatusCode)
	}
	_, b := do(t, "GET", ts.URL+"/api/v1/items", admin, "")
	if strings.Contains(string(b), "geheim") {
		t.Fatal("items leaked between users")
	}
	if r, _ := do(t, "GET", ts.URL+"/api/v1/admin/users", anna, ""); r.StatusCode != 403 {
		t.Fatalf("non-admin admin access: got %d", r.StatusCode)
	}
	if r, _ := do(t, "GET", ts.URL+"/api/v1/admin/users", strings.ToUpper(admin), ""); r.StatusCode != 200 {
		t.Fatalf("admin (upper-case key): got %d", r.StatusCode)
	}
}

func TestFileUploadDownloadAndLimit(t *testing.T) {
	ts, _, key := setup(t)
	r, b := do(t, "POST", ts.URL+"/api/v1/items/file?name=..%2F..%2Fetc%2Fpasswd", key, "hallo welt", "Content-Type", "text/plain")
	if r.StatusCode != 201 {
		t.Fatalf("upload: %d %s", r.StatusCode, b)
	}
	var it itemJSON
	_ = json.Unmarshal(b, &it)
	if it.FileName != "passwd" || it.Size != 10 {
		t.Fatalf("unexpected item %+v", it)
	}
	r, b = do(t, "GET", ts.URL+it.DownloadURL, "", "")
	if r.StatusCode != 200 || string(b) != "hallo welt" {
		t.Fatalf("signed download: %d %q", r.StatusCode, b)
	}
	if r, _ := do(t, "GET", ts.URL+"/dl/"+it.ID+"/00000000000000000000000000000000/x", "", ""); r.StatusCode != 404 {
		t.Fatalf("bad signature accepted: %d", r.StatusCode)
	}
	big := strings.Repeat("x", 2<<20)
	if r, _ := do(t, "POST", ts.URL+"/api/v1/items/file?name=big", key, big); r.StatusCode != 413 {
		t.Fatalf("oversized upload: got %d", r.StatusCode)
	}
	// MaxItems = 3: oldest items are dropped
	for i := 0; i < 4; i++ {
		do(t, "POST", ts.URL+"/api/v1/items/text", key, `{"text":"t"}`)
	}
	_, b = do(t, "GET", ts.URL+"/api/v1/items", key, "")
	var list struct{ Items []itemJSON }
	_ = json.Unmarshal(b, &list)
	if len(list.Items) != 3 {
		t.Fatalf("want 3 items, got %d", len(list.Items))
	}
}

func TestLiveEvents(t *testing.T) {
	ts, _, key := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/ws?key=" + key + "&device=dev-a&name=A"
	c, _, err := websocket.Dial(ctx, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	do(t, "POST", ts.URL+"/api/v1/items/text", key, `{"text":"live!"}`, "X-Device-Id", "dev-b", "X-Device-Name", "B")
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ev struct {
			Type string
			Item *itemJSON
		}
		_ = json.Unmarshal(data, &ev)
		if ev.Type == "item.added" {
			if ev.Item.Text != "live!" || ev.Item.DeviceName != "B" {
				t.Fatalf("unexpected event %s", data)
			}
			return
		}
	}
}
