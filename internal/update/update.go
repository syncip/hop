// Package update checks GitHub Releases for newer hop versions and installs them.
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/syncip/hop/internal/version"
)

const Repo = "syncip/hop"

// ReleasePage is shown to users when an update cannot be installed automatically.
const ReleasePage = "https://github.com/" + Repo + "/releases/latest"

type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type Release struct {
	Tag    string  `json:"tag_name"`
	Name   string  `json:"name"`
	Body   string  `json:"body"`
	URL    string  `json:"html_url"`
	Assets []Asset `json:"assets"`
}

func (r *Release) asset(name string) *Asset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// parse turns "v1.2.3" / "1.2.3-rc1" into comparable numbers; ok=false for dev builds.
func parse(v string) (n [3]int, pre bool, ok bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		pre = v[i] == '-'
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return n, pre, false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil {
			return n, pre, false
		}
		n[i] = x
	}
	return n, pre, true
}

// Newer reports whether version a is newer than b.
func Newer(a, b string) bool {
	na, pa, oka := parse(a)
	nb, pb, okb := parse(b)
	if !oka || !okb {
		return false
	}
	for i := 0; i < 3; i++ {
		if na[i] != nb[i] {
			return na[i] > nb[i]
		}
	}
	return pb && !pa // 1.0.0 is newer than 1.0.0-rc1
}

// IsDevBuild reports whether this binary was built without a release version.
func IsDevBuild() bool {
	_, _, ok := parse(version.Version)
	return !ok
}

var hc = &http.Client{Timeout: 30 * time.Second}

// Latest fetches the latest published release.
func Latest(ctx context.Context) (*Release, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/"+Repo+"/releases/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "hop-updater")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Update-Prüfung fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Update-Prüfung fehlgeschlagen: %s", resp.Status)
	}
	var r Release
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Check returns the latest release if it is newer than the running version, else nil.
func Check(ctx context.Context) (*Release, error) {
	if IsDevBuild() {
		return nil, nil
	}
	r, err := Latest(ctx)
	if err != nil {
		return nil, err
	}
	if Newer(r.Tag, version.Version) {
		return r, nil
	}
	return nil, nil
}

// ---------------- install ----------------

func exePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe, nil
}

// InstalledWithSetup reports whether the Windows client was installed by hop-setup.exe (or the former Wurmloch-Setup.exe).
func InstalledWithSetup() bool {
	exe, err := exePath()
	if err != nil || runtime.GOOS != "windows" {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "unins000.exe"))
	return err == nil
}

func archiveName() (string, error) {
	switch runtime.GOOS {
	case "windows":
		if runtime.GOARCH == "amd64" {
			return "hop_windows_amd64.zip", nil
		}
	case "linux":
		arch := runtime.GOARCH
		if arch == "arm" {
			arch = "armv7"
		}
		return "hop_linux_" + arch + ".tar.gz", nil
	}
	return "", fmt.Errorf("automatische Updates werden auf %s/%s nicht unterstützt", runtime.GOOS, runtime.GOARCH)
}

// download stores an asset in dir and verifies it against SHA256SUMS.txt of the release.
func download(ctx context.Context, r *Release, name, dir string, progress func(got, total int64)) (string, error) {
	a := r.asset(name)
	if a == nil {
		return "", fmt.Errorf("Release %s enthält %s nicht", r.Tag, name)
	}
	want, err := checksum(ctx, r, name)
	if err != nil {
		return "", err
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	req.Header.Set("User-Agent", "hop-updater")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("Download fehlgeschlagen: %s", resp.Status)
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var got int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return "", werr
			}
			h.Write(buf[:n])
			got += int64(n)
			if progress != nil {
				progress(got, a.Size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return "", rerr
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		os.Remove(path)
		return "", errors.New("Prüfsumme des Updates stimmt nicht – Update abgebrochen")
	}
	return path, nil
}

func checksum(ctx context.Context, r *Release, name string) (string, error) {
	a := r.asset("SHA256SUMS.txt")
	if a == nil {
		return "", errors.New("Release enthält keine Prüfsummen (SHA256SUMS.txt)")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	req.Header.Set("User-Agent", "hop-updater")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("keine Prüfsumme für %s gefunden", name)
}

// Result tells the caller what to do after Install returned without error.
type Result int

const (
	// Restart: new binaries are in place, restart the app (see Restart).
	Restart Result = iota
	// Quit: an installer was started that replaces and restarts the app; exit now.
	Quit
)

// Install downloads the release and installs it for the running binary.
func Install(ctx context.Context, r *Release, progress func(got, total int64)) (Result, error) {
	tmp, err := os.MkdirTemp("", "hop-update-")
	if err != nil {
		return 0, err
	}
	if InstalledWithSetup() {
		setup, err := download(ctx, r, "hop-setup.exe", tmp, progress)
		if err != nil {
			return 0, err
		}
		// The installer closes the running app, updates silently and starts it again.
		cmd := exec.Command(setup, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS")
		if err := cmd.Start(); err != nil {
			return 0, err
		}
		return Quit, nil
	}
	defer os.RemoveAll(tmp)
	name, err := archiveName()
	if err != nil {
		return 0, err
	}
	arc, err := download(ctx, r, name, tmp, progress)
	if err != nil {
		return 0, err
	}
	exe, err := exePath()
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(exe)
	if err := checkWritable(dir); err != nil {
		return 0, fmt.Errorf("kein Schreibrecht für %s – bitte das Install-Skript erneut ausführen (%s)", dir, ReleasePage)
	}
	files, err := extract(arc, tmp)
	if err != nil {
		return 0, err
	}
	// Windows: hop.exe + hop-cli.exe next to each other. Clients from before the rename
	// were called wurmloch.exe / wurmloch-cli.exe: install the new names and move the
	// old files aside (*.old, removed on the next start).
	if runtime.GOOS == "windows" {
		for base, src := range files {
			if err := replace(src, filepath.Join(dir, base)); err != nil {
				return 0, err
			}
		}
		for _, old := range []string{"wurmloch.exe", "wurmloch-cli.exe"} {
			p := filepath.Join(dir, old)
			if _, err := os.Stat(p); err == nil {
				_ = os.Remove(p + ".old")
				_ = os.Rename(p, p+".old")
			}
		}
		relaunchPath = filepath.Join(dir, "hop.exe")
		if strings.Contains(strings.ToLower(filepath.Base(exe)), "-cli") {
			relaunchPath = filepath.Join(dir, "hop-cli.exe")
		}
		return Restart, nil
	}
	// Linux: replace the running binary, whatever it is called. A binary still called
	// "wurmloch" becomes "hop", with a "wurmloch" symlink so old shortcuts keep working.
	for _, src := range files {
		if filepath.Base(exe) == "wurmloch" {
			dst := filepath.Join(dir, "hop")
			if err := replace(src, dst); err != nil {
				return 0, err
			}
			_ = os.Remove(exe + ".old")
			if err := os.Rename(exe, exe+".old"); err == nil {
				_ = os.Symlink("hop", exe)
			}
			relaunchPath = dst
		} else if err := replace(src, exe); err != nil {
			return 0, err
		}
		break
	}
	return Restart, nil
}

// relaunchPath is the executable to start after an update, if it changed its name.
var relaunchPath string

func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".hop-write-test-")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

func extract(arc, dir string) (map[string]string, error) {
	out := map[string]string{}
	want := map[string]bool{"hop": true, "hop.exe": true, "hop-cli.exe": true, "hop.com": true}
	write := func(name string, r io.Reader, mode os.FileMode) error {
		base := filepath.Base(name)
		if !want[base] {
			return nil
		}
		p := filepath.Join(dir, "new-"+base)
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o700)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, r); err != nil {
			f.Close()
			return err
		}
		out[base] = p
		return f.Close()
	}
	if strings.HasSuffix(arc, ".zip") {
		zr, err := zip.OpenReader(arc)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			err = write(f.Name, rc, 0o755)
			rc.Close()
			if err != nil {
				return nil, err
			}
		}
	} else {
		f, err := os.Open(arc)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if h.Typeflag == tar.TypeReg {
				if err := write(h.Name, tr, 0o755); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("Update-Archiv enthält kein Programm")
	}
	return out, nil
}

// replace swaps dst for src. A running executable cannot be overwritten on Windows,
// but it can be renamed – so the old file is moved aside first.
func replace(src, dst string) error {
	old := dst + ".old"
	_ = os.Remove(old)
	if _, err := os.Stat(dst); err == nil {
		if err := os.Rename(dst, old); err != nil {
			old = fmt.Sprintf("%s.%d.old", dst, time.Now().UnixNano())
			if err := os.Rename(dst, old); err != nil {
				return fmt.Errorf("%s kann nicht ersetzt werden: %w", dst, err)
			}
		}
	}
	if err := copyFile(src, dst); err != nil {
		_ = os.Rename(old, dst) // roll back
		return err
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Cleanup removes leftovers of a previous update (old binaries). Call at startup.
func Cleanup() {
	exe, err := exePath()
	if err != nil {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "*.old"))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

// Relaunch starts the (updated) executable with the given arguments.
func Relaunch(args ...string) error {
	exe, err := exePath()
	if err != nil {
		return err
	}
	if relaunchPath != "" {
		exe = relaunchPath
	}
	cmd := exec.Command(exe, args...)
	detach(cmd)
	return cmd.Start()
}
