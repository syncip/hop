package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syncip/hop/internal/store"
)

func quotaServer(t *testing.T, cfg Config) (url, key, dir string) {
	t.Helper()
	dir = t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, key, _ = st.CreateUser("Anna", true)
	cfg.DataDir, cfg.TTL, cfg.MaxFile, cfg.MaxText, cfg.MaxItems = dir, time.Hour, 1<<20, 1<<16, 100
	ts := httptest.NewServer(New(cfg, st).Handler())
	t.Cleanup(ts.Close)
	return ts.URL, key, dir
}

func TestUserQuota(t *testing.T) {
	url, key, dir := quotaServer(t, Config{MaxUser: 1000})
	up := func(n int) int {
		r, _ := do(t, "POST", url+"/api/v1/items/file?name=a.bin", key, strings.Repeat("x", n))
		return r.StatusCode
	}
	if c := up(700); c != 201 {
		t.Fatalf("first file: got %d", c)
	}
	if c := up(400); c != 507 {
		t.Fatalf("over quota: got %d, want 507", c)
	}
	if c := up(300); c != 201 {
		t.Fatalf("exactly full: got %d", c)
	}
	if r, _ := do(t, "POST", url+"/api/v1/items/text", key, `{"text":"geht immer"}`); r.StatusCode != 201 {
		t.Fatalf("text with full quota: got %d", r.StatusCode)
	}
	if e, _ := os.ReadDir(filepath.Join(dir, "files")); len(e) != 2 {
		t.Fatalf("%d files on disk, want 2", len(e))
	}
}

func TestMinFree(t *testing.T) {
	url, key, dir := quotaServer(t, Config{MinFree: 1 << 60})
	if r, _ := do(t, "POST", url+"/api/v1/items/file?name=a.bin", key, "x"); r.StatusCode != 507 {
		t.Fatalf("disk full: got %d, want 507", r.StatusCode)
	}
	if free, err := freeDisk(dir); err != nil || free <= 0 {
		t.Fatalf("freeDisk = %d, %v", free, err)
	}
}
