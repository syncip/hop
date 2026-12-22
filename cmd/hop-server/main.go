// Command hop-server runs the hop clipboard server and manages its users.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/syncip/hop/internal/server"
	"github.com/syncip/hop/internal/store"
	"github.com/syncip/hop/internal/version"
)

const usage = `hop-server – geteilte Zwischenablage für alle deine Geräte

Verwendung:
  hop-server [serve] [Optionen]        Server starten
  hop-server user add NAME [--admin]   Nutzer anlegen (gibt den Schlüssel aus)
  hop-server user list                 Nutzer anzeigen
  hop-server user reset NAME|ID        Neuen Schlüssel erzeugen (alter wird ungültig)
  hop-server user admin NAME|ID on|off Admin-Recht setzen
  hop-server user remove NAME|ID       Nutzer samt Inhalten löschen
  hop-server health                   Prüft, ob der lokale Server antwortet
  hop-server version

Optionen (alternativ als Umgebungsvariable):
`

// env reads HOP_<name>, falling back to WURMLOCH_<name> (the name before the rename).
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	if strings.HasPrefix(key, "HOP_") {
		if v := os.Getenv("WURMLOCH_" + strings.TrimPrefix(key, "HOP_")); v != "" {
			return v
		}
	}
	return def
}

// defaultEnvFile prefers /etc/hop/server.env and falls back to the pre-rename location.
func defaultEnvFile() string {
	if _, err := os.Stat("/etc/hop/server.env"); err != nil {
		if _, err := os.Stat("/etc/wurmloch/server.env"); err == nil {
			return "/etc/wurmloch/server.env"
		}
	}
	return "/etc/hop/server.env"
}

// loadEnvFile reads KEY=VALUE lines (as written by the install script) into the
// environment, without overriding variables that are already set.
func loadEnvFile(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

func main() {
	log.SetFlags(log.LstdFlags)
	loadEnvFile(env("HOP_ENV_FILE", defaultEnvFile()))
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	fs := flag.NewFlagSet("hop-server", flag.ExitOnError)
	listen := fs.String("listen", env("HOP_LISTEN", ":7420"), "Adresse:Port (HOP_LISTEN)")
	data := fs.String("data", env("HOP_DATA", "./hop-data"), "Datenverzeichnis (HOP_DATA)")
	public := fs.String("public-url", env("HOP_PUBLIC_URL", ""), "Öffentliche URL, z.B. https://clip.example.com (HOP_PUBLIC_URL)")
	ttl := fs.Duration("ttl", mustDur(env("HOP_TTL", "24h")), "Standard-Lebensdauer eines Inhalts (HOP_TTL)")
	maxTTL := fs.Duration("max-ttl", mustDur(env("HOP_MAX_TTL", "0")), "Maximale Lebensdauer, 0 = unbegrenzt/„nie löschen“ erlaubt (HOP_MAX_TTL)")
	maxFile := fs.Int64("max-file-mb", mustInt(env("HOP_MAX_FILE_MB", "500")), "Maximale Dateigröße in MB (HOP_MAX_FILE_MB)")
	maxItems := fs.Int("max-items", int(mustInt(env("HOP_MAX_ITEMS", "300"))), "Maximale Anzahl Inhalte pro Nutzer (HOP_MAX_ITEMS)")
	maxUser := fs.Int64("max-user-mb", mustInt(env("HOP_MAX_USER_MB", "-1")), "Speicherplatz pro Nutzer in MB, 0 = unbegrenzt, -1 = das Zehnfache der maximalen Dateigröße (HOP_MAX_USER_MB)")
	minFree := fs.Int64("min-free-mb", mustInt(env("HOP_MIN_FREE_MB", "1024")), "So viel MB müssen auf der Platte frei bleiben, 0 = nicht prüfen (HOP_MIN_FREE_MB)")
	proxies := fs.String("trusted-proxies", env("HOP_TRUSTED_PROXIES", ""), "Weitere vertrauenswürdige Reverse-Proxys (Adressen/Netze, mit Komma getrennt); private Adressen und Cloudflare sind schon enthalten (HOP_TRUSTED_PROXIES)")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, usage)
		fs.PrintDefaults()
	}

	switch cmd {
	case "serve":
		_ = fs.Parse(args)
		trusted, err := server.ParseProxies(*proxies)
		if err != nil {
			log.Fatalf("HOP_TRUSTED_PROXIES: %v", err)
		}
		if *maxUser < 0 {
			*maxUser = 10 * *maxFile
		}
		serve(server.Config{Listen: *listen, DataDir: *data, PublicURL: *public, TTL: *ttl, MaxTTL: *maxTTL,
			MaxFile: *maxFile << 20, MaxText: 1 << 20, MaxItems: *maxItems,
			MaxUser: *maxUser << 20, MinFree: *minFree << 20, TrustedProxies: trusted})
	case "user", "users":
		if len(args) == 0 {
			fs.Usage()
			os.Exit(2)
		}
		sub := args[0]
		rest := args[1:]
		// allow flags anywhere: collect --admin and --data manually
		var pos []string
		admin := false
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case a == "--admin" || a == "-admin":
				admin = true
			case a == "--data" || a == "-data":
				if i+1 < len(rest) {
					*data = rest[i+1]
					i++
				}
			case strings.HasPrefix(a, "--data="):
				*data = strings.TrimPrefix(a, "--data=")
			default:
				pos = append(pos, a)
			}
		}
		userCmd(*data, sub, pos, admin)
	case "health", "healthcheck":
		// Used as container health check (the image has no shell or curl).
		_ = fs.Parse(args)
		port := (*listen)[strings.LastIndex(*listen, ":")+1:]
		c := http.Client{Timeout: 3 * time.Second}
		resp, err := c.Get("http://127.0.0.1:" + port + "/api/v1/info")
		if err != nil || resp.StatusCode != 200 {
			fmt.Fprintln(os.Stderr, "ungesund:", err)
			os.Exit(1)
		}
		fmt.Println("ok")
	case "version", "--version", "-v":
		fmt.Println("hop-server", version.Version)
	case "help", "-h", "--help":
		fs.Usage()
	default:
		fmt.Fprintf(os.Stderr, "Unbekannter Befehl %q\n\n", cmd)
		fs.Usage()
		os.Exit(2)
	}
}

func mustDur(s string) time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil {
		log.Fatalf("ungültige Dauer %q: %v", s, err)
	}
	return d
}

func mustInt(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		log.Fatalf("ungültige Zahl %q", s)
	}
	return n
}

func serve(cfg server.Config) {
	if cfg.MaxTTL > 0 && cfg.MaxTTL < cfg.TTL {
		cfg.MaxTTL = cfg.TTL
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatal(err)
	}
	if len(st.Users()) == 0 {
		_, token, err := st.CreateUser("Admin", true)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("Erster Start: Admin-Nutzer angelegt. Schlüssel: %s", token)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.New(cfg, st).Run(ctx); err != nil {
		log.Fatal(err)
	}
}

func userCmd(dataDir, sub string, pos []string, admin bool) {
	lastDataDir = dataDir
	cc, done, err := server.NewControlClient(dataDir)
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		done()
		fixOwnership(dataDir)
	}()
	need := func(n int, what string) {
		if len(pos) < n {
			fmt.Fprintf(os.Stderr, "Fehlt: %s\n", what)
			os.Exit(2)
		}
	}
	printKey := func(u server.UserInfo) {
		fmt.Printf("Nutzer:    %s (ID %s)\n", u.Name, u.ID)
		fmt.Printf("Schlüssel: %s\n", u.Key)
		fmt.Println("\nDen Schlüssel gut aufbewahren – er wird nicht erneut angezeigt.")
	}
	switch sub {
	case "add", "create", "new":
		need(1, "NAME")
		u, err := cc.Create(strings.Join(pos, " "), admin)
		check(err)
		printKey(u)
	case "list", "ls":
		users, err := cc.List()
		check(err)
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tADMIN\tGERÄTE\tINHALTE\tANGELEGT")
		for _, u := range users {
			a := ""
			if u.Admin {
				a = "ja"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\n", u.ID, u.Name, a, u.Devices, u.Items, u.Created.Local().Format("2006-01-02 15:04"))
		}
		_ = tw.Flush()
	case "reset":
		need(1, "NAME|ID")
		u, err := cc.Reset(strings.Join(pos, " "))
		check(err)
		printKey(u)
	case "admin":
		need(2, "NAME|ID on|off")
		on := pos[len(pos)-1] == "on" || pos[len(pos)-1] == "ja"
		u, err := cc.SetAdmin(strings.Join(pos[:len(pos)-1], " "), on)
		check(err)
		fmt.Printf("%s ist jetzt %s\n", u.Name, map[bool]string{true: "Admin", false: "kein Admin"}[u.Admin])
	case "remove", "rm", "delete":
		need(1, "NAME|ID")
		u, err := cc.Delete(strings.Join(pos, " "))
		check(err)
		fmt.Printf("Nutzer %s gelöscht.\n", u.Name)
	default:
		fmt.Fprintf(os.Stderr, "Unbekannter Unterbefehl %q (add, list, reset, admin, remove)\n", sub)
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		fixOwnership(lastDataDir)
		os.Exit(1)
	}
}

var lastDataDir string
