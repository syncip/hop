package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syncip/wurmloch/internal/store"
)

// The control socket lets the server's own CLI (`wurmloch-server user ...`) manage users
// while the server runs. Access is protected by the file permissions of the data directory.

func ControlSocketPath(dataDir string) string { return filepath.Join(dataDir, "control.sock") }

func (s *Server) serveControl(ctx context.Context) {
	path := ControlSocketPath(s.cfg.DataDir)
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		log.Printf("Steuer-Socket nicht verfügbar (%v) – Nutzerverwaltung per CLI nur bei gestopptem Server", err)
		return
	}
	_ = os.Chmod(path, 0o600)
	srv := &http.Server{Handler: s.LocalHandler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
		_ = os.Remove(path)
	}()
	_ = srv.Serve(ln)
}

// LocalHandler serves the user management API of the control socket.
func (s *Server) LocalHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /users", func(w http.ResponseWriter, r *http.Request) {
		out := []userJSON{}
		for _, u := range s.st.Users() {
			out = append(out, s.userOut(u))
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name  string `json:"name"`
			Admin bool   `json:"admin"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
			httpError(w, http.StatusBadRequest, "Name fehlt")
			return
		}
		u, token, err := s.st.CreateUser(cleanLabel(req.Name, 60), req.Admin)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := s.userOut(*u)
		out.Key = token
		writeJSON(w, http.StatusCreated, out)
	})
	withUser := func(h func(w http.ResponseWriter, r *http.Request, u *store.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			u, err := s.st.FindUser(r.PathValue("ref"))
			if err != nil {
				httpError(w, http.StatusNotFound, err.Error())
				return
			}
			h(w, r, u)
		}
	}
	mux.HandleFunc("POST /users/{ref}/reset", withUser(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		token, err := s.st.ResetToken(u.ID)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.hub.closeUser(u.ID)
		out := s.userOut(*u)
		out.Key = token
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("PATCH /users/{ref}", withUser(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		var req struct {
			Name  *string `json:"name"`
			Admin *bool   `json:"admin"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpError(w, http.StatusBadRequest, "ungültige Anfrage")
			return
		}
		nu, err := s.st.UpdateUser(u.ID, req.Name, req.Admin)
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.userOut(*nu))
	}))
	mux.HandleFunc("DELETE /users/{ref}", withUser(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		if _, err := s.st.DeleteUser(u.ID); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.hub.closeUser(u.ID)
		writeJSON(w, http.StatusOK, s.userOut(*u))
	}))
	return mux
}

// ControlClient talks to the control API: through the socket of a running server,
// or, if none is running, directly against the data directory.
type ControlClient struct {
	hc *http.Client
}

type inProcess struct{ h http.Handler }

func (t inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

func NewControlClient(dataDir string) (*ControlClient, func(), error) {
	path := ControlSocketPath(dataDir)
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		_ = c.Close()
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}}
		return &ControlClient{hc: &http.Client{Transport: tr, Timeout: 10 * time.Second}}, func() {}, nil
	}
	st, err := store.Open(dataDir)
	if err != nil {
		return nil, nil, err
	}
	s := New(Config{DataDir: dataDir}, st)
	return &ControlClient{hc: &http.Client{Transport: inProcess{s.LocalHandler()}}}, func() { _ = st.Flush() }, nil
}

func (c *ControlClient) do(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, "http://wurmloch"+path, rd)
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New(e.Error)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

type UserInfo = userJSON

func (c *ControlClient) List() ([]UserInfo, error) {
	var out []UserInfo
	return out, c.do("GET", "/users", nil, &out)
}

func (c *ControlClient) Create(name string, admin bool) (UserInfo, error) {
	var out UserInfo
	return out, c.do("POST", "/users", map[string]any{"name": name, "admin": admin}, &out)
}

func (c *ControlClient) Reset(ref string) (UserInfo, error) {
	var out UserInfo
	return out, c.do("POST", "/users/"+urlPath(ref)+"/reset", nil, &out)
}

func (c *ControlClient) SetAdmin(ref string, admin bool) (UserInfo, error) {
	var out UserInfo
	return out, c.do("PATCH", "/users/"+urlPath(ref), map[string]any{"admin": admin}, &out)
}

func (c *ControlClient) Delete(ref string) (UserInfo, error) {
	var out UserInfo
	return out, c.do("DELETE", "/users/"+urlPath(ref), nil, &out)
}

func urlPath(s string) string { return url.PathEscape(s) }
