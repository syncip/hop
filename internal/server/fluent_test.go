package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// The desktop client's windows get their look from this file.
func TestFluentCSS(t *testing.T) {
	ts, _, _ := setup(t)
	res, err := http.Get(ts.URL + "/fluent.css")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/css") || !strings.Contains(string(b), "html.win") {
		t.Fatalf("status %d, type %q, %d bytes", res.StatusCode, res.Header.Get("Content-Type"), len(b))
	}
}
