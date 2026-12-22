// Package client contains everything the desktop client needs: configuration,
// the HTTP/websocket API client, clipboard access and the background sync agent.
package client

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Config struct {
	Server      string `json:"server"`
	Key         string `json:"key"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	AutoSend    bool   `json:"auto_send"`
	AutoReceive bool   `json:"auto_receive"`
	DownloadDir string `json:"download_dir,omitempty"`
	// NoUpdateCheck disables the automatic check for new versions.
	NoUpdateCheck bool `json:"no_update_check,omitempty"`
	// NoClipPopup disables the small popup shown when the clipboard was synced.
	NoClipPopup bool `json:"no_clip_popup,omitempty"`
	// NoTaskbar disables the display next to the system icons on the Windows 11 taskbar.
	NoTaskbar bool `json:"no_taskbar,omitempty"`
	// ShowSecrets shows texts that look like passwords in clear (default: masked).
	ShowSecrets bool `json:"show_secrets,omitempty"`
	// Global shortcuts (Windows): "" = default, "aus" = off.
	HotkeySend    string `json:"hotkey_send,omitempty"`
	HotkeyReceive string `json:"hotkey_receive,omitempty"`
	HotkeyHistory string `json:"hotkey_history,omitempty"`

	path string
}

// Portable reports whether the client runs in portable mode: a file named
// "portable", "portable.txt" or "hop.json" (formerly "wurmloch.json") next to
// the executable keeps all data there.
func Portable() bool {
	dir := exeDir()
	if dir == "" {
		return false
	}
	for _, n := range []string{"portable", "portable.txt", "hop.json", "wurmloch.json"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return true
		}
	}
	return false
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return filepath.Dir(exe)
}

// ConfigPath returns where the configuration lives: $HOP_CONFIG, hop.json next
// to the executable (portable) or the user config dir (%APPDATA%\hop, ~/.config/hop).
func ConfigPath() string {
	if p := os.Getenv("HOP_CONFIG"); p != "" {
		return p
	}
	if p := os.Getenv("WURMLOCH_CONFIG"); p != "" { // before the rename to hop
		return p
	}
	if Portable() {
		return filepath.Join(exeDir(), "hop.json")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "hop", "config.json")
}

// legacyConfigPath is where clients up to v0.3 (named "Wurmloch") kept their configuration.
func legacyConfigPath() string {
	if Portable() {
		return filepath.Join(exeDir(), "wurmloch.json")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	name := "wurmloch"
	if runtime.GOOS == "windows" {
		name = "Wurmloch"
	}
	return filepath.Join(dir, name, "config.json")
}

func defaultDeviceName() string {
	h, _ := os.Hostname()
	if h == "" {
		h = "Computer"
	}
	return h
}

func Load() (*Config, error) {
	p := ConfigPath()
	c := &Config{path: p, AutoSend: true, AutoReceive: true}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	migrated := false
	if len(b) == 0 && os.Getenv("HOP_CONFIG") == "" && os.Getenv("WURMLOCH_CONFIG") == "" {
		// Take over the configuration of the former "Wurmloch" client (key, device id, settings).
		if lp := legacyConfigPath(); lp != "" && lp != p {
			if lb, err := os.ReadFile(lp); err == nil && len(lb) > 0 {
				b, migrated = lb, true
			}
		}
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, c); err != nil {
			return nil, fmt.Errorf("Konfiguration %s fehlerhaft: %w", p, err)
		}
	}
	changed := false
	if c.DeviceID == "" {
		var r [9]byte
		_, _ = rand.Read(r[:])
		c.DeviceID = runtime.GOOS + "-" + hex.EncodeToString(r[:])
		changed = true
	}
	if c.DeviceName == "" {
		c.DeviceName = defaultDeviceName()
		changed = true
	}
	if (changed || migrated) && c.Configured() {
		_ = c.Save()
	}
	return c, nil
}

func (c *Config) Path() string { return c.path }

func (c *Config) Configured() bool { return c.Server != "" && c.Key != "" }

func (c *Config) Save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// NormalizeServer turns user input like "clip.example.com" into a base URL.
func NormalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("Server-Adresse fehlt")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("ungültige Server-Adresse %q", s)
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

// ParsePairLink reads hop://pair?server=...&key=... links (and the older wurmloch://pair links).
func ParsePairLink(link string) (server, key string, err error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "hop" && u.Scheme != "wurmloch") {
		return "", "", errors.New("kein gültiger Kopplungs-Link (hop://pair?...)")
	}
	q := u.Query()
	server, key = q.Get("server"), q.Get("key")
	if server == "" || key == "" {
		return "", "", errors.New("Link enthält keinen Server oder Schlüssel")
	}
	server, err = NormalizeServer(server)
	return server, strings.ToLower(key), err
}

func (c *Config) Downloads() string {
	if c.DownloadDir != "" {
		return c.DownloadDir
	}
	return defaultDownloads()
}

func defaultDownloads() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "linux" {
		// honour XDG user dirs if present
		if b, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(line, "XDG_DOWNLOAD_DIR=") {
					v := strings.Trim(strings.TrimPrefix(line, "XDG_DOWNLOAD_DIR="), `"`)
					return strings.ReplaceAll(v, "$HOME", home)
				}
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

// MaskKey shows only the first and last four characters of a key.
func MaskKey(k string) string {
	if len(k) < 12 {
		return strings.Repeat("•", len(k))
	}
	return k[:4] + strings.Repeat("•", 4) + "-••••-••••-••••-••••" + k[len(k)-4:]
}

// PairLink builds the hop://pair link other devices can be set up with.
func PairLink(server, key string) string {
	return "hop://pair?server=" + url.QueryEscape(server) + "&key=" + url.QueryEscape(key)
}

// Default global shortcuts. Strg+Alt is AltGr on German keyboards, but AltGr+C/V type nothing.
const (
	DefaultHotkeySend    = "Strg+Alt+C"
	DefaultHotkeyReceive = "Strg+Alt+V"
	DefaultHotkeyHistory = "Win+Alt+V"
	HotkeyOff            = "aus"
)

// SendHotkey returns the shortcut that copies the selection into hop ("" = off).
func (c *Config) SendHotkey() string { return hotkeyOr(c.HotkeySend, DefaultHotkeySend) }

// ReceiveHotkey returns the shortcut that puts the newest hop text into the clipboard ("" = off).
func (c *Config) ReceiveHotkey() string { return hotkeyOr(c.HotkeyReceive, DefaultHotkeyReceive) }

// HistoryHotkey opens the hop list (like Win+V); choosing an entry pastes it ("" = off).
func (c *Config) HistoryHotkey() string { return hotkeyOr(c.HotkeyHistory, DefaultHotkeyHistory) }

func hotkeyOr(v, def string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return def
	case HotkeyOff, "off", "-":
		return ""
	}
	return strings.TrimSpace(v)
}
