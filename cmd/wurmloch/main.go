// Command wurmloch is the Wurmloch desktop client: tray app, background sync and CLI.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/syncip/wurmloch/internal/client"
	"github.com/syncip/wurmloch/internal/tray"
	"github.com/syncip/wurmloch/internal/update"
	"github.com/syncip/wurmloch/internal/version"
)

// guiBuild is set to "1" for the Windows GUI executable (no console window).
var guiBuild = ""

const usage = `Wurmloch – geteilte Zwischenablage für alle deine Geräte

Verwendung:
  wurmloch                      Tray-App starten (bzw. Hilfe ohne Desktop)
  wurmloch setup                Server, Schlüssel und Gerätename einrichten
  wurmloch pair LINK            Mit Kopplungs-Link einrichten (wurmloch://pair?...)
  wurmloch send DATEI...        Dateien ins Wurmloch legen
  wurmloch send -t "TEXT"       Text senden   (echo hi | wurmloch send -)
  wurmloch send                 Aktuelle Zwischenablage senden
  wurmloch list                 Inhalte anzeigen
  wurmloch get [NR|ID]          Inhalt holen (Text -> Ausgabe, Datei -> aktueller Ordner)
  wurmloch get --clip [NR|ID]   Text in die lokale Zwischenablage legen
  wurmloch rm NR|ID|--all       Inhalt(e) löschen
  wurmloch devices              Verbundene Geräte anzeigen
  wurmloch watch                Zwischenablage ohne Tray im Hintergrund synchronisieren
  wurmloch open                 Web-Oberfläche öffnen
  wurmloch autostart on|off     Beim Anmelden starten
  wurmloch status               Konfiguration und Verbindung prüfen
  wurmloch update [--check]     Auf neue Version prüfen und installieren
  wurmloch version

Optionen für send: --ttl 1h (Lebensdauer, Standard vom Server)
NR bezieht sich auf die Nummer aus "wurmloch list" (1 = neuester Inhalt).
`

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	cfg, err := client.Load()
	if err != nil {
		fail(err)
	}
	if len(args) == 0 {
		if guiBuild == "1" || hasDesktop() {
			tray.Run(cfg, false)
			return
		}
		fmt.Print(usage)
		return
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "tray", "gui":
		tray.Run(cfg, len(rest) > 0 && rest[0] == "--after-update")
	case "setup", "config":
		setup(cfg)
	case "pair":
		pair(cfg, rest)
	case "send", "s":
		send(cfg, rest)
	case "list", "ls", "l":
		list(cfg)
	case "get", "g", "paste", "p":
		get(cfg, rest)
	case "rm", "del", "delete":
		remove(cfg, rest)
	case "devices", "dev":
		devices(cfg)
	case "watch", "sync":
		watch(cfg)
	case "open", "ui":
		need(cfg)
		check(client.OpenAppWindow(cfg.Server + "/#key=" + cfg.Key))
	case "autostart":
		on := len(rest) == 0 || rest[0] == "on" || rest[0] == "an"
		check(client.SetAutostart(on))
		fmt.Println("Autostart:", map[bool]string{true: "an", false: "aus"}[client.AutostartEnabled()])
	case "status":
		status(cfg)
	case "update", "upgrade":
		selfUpdate(len(rest) > 0 && (rest[0] == "--check" || rest[0] == "-c"))
	case "version", "--version", "-v":
		fmt.Println("wurmloch", version.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		// Allow "wurmloch DATEI" (e.g. from "Senden an" / drag onto the exe).
		if _, err := os.Stat(cmd); err == nil {
			send(cfg, args)
			return
		}
		fmt.Fprintf(os.Stderr, "Unbekannter Befehl %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
}

func hasDesktop() bool {
	switch runtime.GOOS {
	case "windows", "darwin":
		return true
	}
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func fail(err error) {
	if guiBuild == "1" {
		client.Notify("Wurmloch", err.Error())
	}
	fmt.Fprintln(os.Stderr, "Fehler:", err)
	os.Exit(1)
}

func check(err error) {
	if err != nil {
		fail(err)
	}
}

func need(cfg *client.Config) *client.API {
	if !cfg.Configured() {
		fail(errors.New("noch nicht eingerichtet – zuerst \"wurmloch setup\" oder \"wurmloch pair LINK\" ausführen"))
	}
	return client.NewAPI(cfg)
}

func prompt(r *bufio.Reader, label, def string) string {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	s, _ := r.ReadString('\n')
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	return s
}

func setup(cfg *client.Config) {
	if guiBuild == "1" {
		tray.Run(cfg, false)
		return
	}
	r := bufio.NewReader(os.Stdin)
	fmt.Println("Wurmloch einrichten. Tipp: einen Kopplungs-Link (wurmloch://pair?...) kannst du direkt als Server einfügen.")
	srv := prompt(r, "Server (z.B. https://clip.example.com)", cfg.Server)
	if strings.HasPrefix(srv, "wurmloch://") {
		s, k, err := client.ParsePairLink(srv)
		check(err)
		cfg.Server, cfg.Key = s, k
	} else {
		s, err := client.NormalizeServer(srv)
		check(err)
		cfg.Server = s
		cfg.Key = strings.ToLower(prompt(r, "Schlüssel", cfg.Key))
	}
	cfg.DeviceName = prompt(r, "Name dieses Geräts", cfg.DeviceName)
	finishSetup(cfg)
}

func pair(cfg *client.Config, args []string) {
	if len(args) == 0 {
		fail(errors.New("Link fehlt: wurmloch pair \"wurmloch://pair?server=...&key=...\""))
	}
	s, k, err := client.ParsePairLink(args[0])
	check(err)
	cfg.Server, cfg.Key = s, k
	if len(args) > 1 {
		cfg.DeviceName = strings.Join(args[1:], " ")
	}
	finishSetup(cfg)
}

func finishSetup(cfg *client.Config) {
	me, err := client.NewAPI(cfg).Me()
	check(err)
	check(cfg.Save())
	fmt.Printf("Verbunden mit %s als %s (Gerät „%s“).\nKonfiguration: %s\n", cfg.Server, me.User.Name, cfg.DeviceName, cfg.Path())
}

func send(cfg *client.Config, args []string) {
	api := need(cfg)
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	text := fs.String("t", "", "Text senden")
	ttl := fs.Duration("ttl", 0, "Lebensdauer, z.B. 1h oder 72h")
	_ = fs.Parse(reorder(args, map[string]bool{"t": true, "ttl": true}))
	files := fs.Args()

	switch {
	case *text != "":
		_, err := api.SendText(*text, *ttl)
		check(err)
		done("Text gesendet.")
	case len(files) == 1 && files[0] == "-":
		b, err := io.ReadAll(os.Stdin)
		check(err)
		_, err = api.SendText(string(b), *ttl)
		check(err)
		done("Text gesendet.")
	case len(files) == 0:
		t, err := client.ReadClipboard()
		check(err)
		if strings.TrimSpace(t) == "" {
			fail(errors.New("die Zwischenablage enthält keinen Text"))
		}
		_, err = api.SendText(t, *ttl)
		check(err)
		done("Zwischenablage gesendet.")
	default:
		var names []string
		for _, f := range files {
			var prog func(int64, int64)
			if guiBuild != "1" {
				prog = progressPrinter(filepath.Base(f))
			}
			it, err := api.SendFile(f, *ttl, prog)
			if prog != nil {
				fmt.Fprintln(os.Stderr)
			}
			check(err)
			names = append(names, it.FileName)
		}
		done("Gesendet: " + strings.Join(names, ", "))
	}
}

func done(msg string) {
	if guiBuild == "1" {
		client.Notify("Wurmloch", msg)
	}
	fmt.Println(msg)
}

// reorder moves flags before positional args so "send a.txt --ttl 1h" works.
func reorder(args []string, withValue map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if withValue[name] && !strings.Contains(a, "=") && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func progressPrinter(name string) func(int64, int64) {
	last, lastSent := time.Time{}, int64(-1)
	return func(sent, total int64) {
		if sent == lastSent || (time.Since(last) < 150*time.Millisecond && sent != total) {
			return
		}
		last, lastSent = time.Now(), sent
		pct := 100.0
		if total > 0 {
			pct = float64(sent) * 100 / float64(total)
		}
		fmt.Fprintf(os.Stderr, "\r%s: %5.1f %% (%s)", name, pct, human(sent))
	}
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "gerade eben"
	case d < time.Hour:
		return fmt.Sprintf("vor %d Min.", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("vor %d Std.", int(d.Hours()))
	}
	return fmt.Sprintf("vor %d Tagen", int(d.Hours()/24))
}

func left(t time.Time) string {
	d := time.Until(t)
	if d < time.Hour {
		return fmt.Sprintf("%d Min.", int(d.Minutes())+1)
	}
	return fmt.Sprintf("%d Std.", int(d.Hours()))
}

func list(cfg *client.Config) {
	api := need(cfg)
	items, err := api.Items()
	check(err)
	if len(items) == 0 {
		fmt.Println("Das Wurmloch ist leer.")
		return
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NR\tTYP\tINHALT\tGRÖSSE\tVON\tERSTELLT\tLÄUFT AB IN")
	for i, it := range items {
		typ := "Text"
		if it.Kind == "file" {
			typ = "Datei"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", i+1, typ, it.Title(50), human(it.Size), it.DeviceName, ago(it.Created), left(it.Expires))
	}
	_ = tw.Flush()
}

func resolve(items []client.Item, ref string) (client.Item, error) {
	if ref == "" {
		ref = "1"
	}
	if n, err := strconv.Atoi(ref); err == nil && n >= 1 && n <= len(items) && len(ref) < 5 {
		return items[n-1], nil
	}
	for _, it := range items {
		if strings.HasPrefix(it.ID, ref) {
			return it, nil
		}
	}
	return client.Item{}, fmt.Errorf("Inhalt %q nicht gefunden", ref)
}

func get(cfg *client.Config, args []string) {
	api := need(cfg)
	fs := flag.NewFlagSet("get", flag.ExitOnError)
	toClip := fs.Bool("clip", false, "Text in die Zwischenablage legen")
	outDir := fs.String("o", ".", "Zielordner für Dateien")
	_ = fs.Parse(reorder(args, map[string]bool{"o": true}))
	items, err := api.Items()
	check(err)
	if len(items) == 0 {
		fail(errors.New("das Wurmloch ist leer"))
	}
	it, err := resolve(items, fs.Arg(0))
	check(err)
	if it.Kind == "text" {
		if *toClip {
			check(client.WriteClipboard(it.Text))
			fmt.Fprintln(os.Stderr, "Text in die Zwischenablage gelegt.")
			return
		}
		fmt.Print(it.Text)
		if !strings.HasSuffix(it.Text, "\n") {
			fmt.Println()
		}
		return
	}
	path, err := api.Download(it, *outDir, progressPrinter(it.FileName))
	fmt.Fprintln(os.Stderr)
	check(err)
	fmt.Println(path)
}

func remove(cfg *client.Config, args []string) {
	api := need(cfg)
	if len(args) == 0 {
		fail(errors.New("NR, ID oder --all angeben"))
	}
	if args[0] == "--all" || args[0] == "-a" {
		check(api.Clear())
		fmt.Println("Alle Inhalte gelöscht.")
		return
	}
	items, err := api.Items()
	check(err)
	for _, ref := range args {
		it, err := resolve(items, ref)
		check(err)
		check(api.Delete(it.ID))
		fmt.Println("Gelöscht:", it.Title(50))
	}
}

func devices(cfg *client.Config) {
	api := need(cfg)
	devs, err := api.Devices()
	check(err)
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "\tGERÄT\tPLATTFORM\tSTATUS")
	for _, d := range devs {
		st := "zuletzt " + ago(d.LastSeen)
		dot := "○"
		if d.Online {
			st, dot = "online", "●"
		}
		self := ""
		if d.ID == cfg.DeviceID {
			self = " (dieses Gerät)"
		}
		fmt.Fprintf(tw, "%s\t%s%s\t%s\t%s\n", dot, d.Name, self, d.Platform, st)
	}
	_ = tw.Flush()
}

func watch(cfg *client.Config) {
	api := need(cfg)
	if !client.ClipboardAvailable() {
		fail(errors.New("keine Zwischenablage gefunden – unter Linux xclip, xsel oder wl-clipboard installieren"))
	}
	ag := client.NewAgent(api)
	ag.OnIncoming = func(it client.Item) {
		log.Printf("← %s: %s", it.DeviceName, it.Title(60))
	}
	ag.OnSent = func(it client.Item) { log.Printf("→ gesendet: %s", it.Title(60)) }
	ag.OnAuthFail = func() { log.Print("Schlüssel ungültig") }
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log.Printf("Synchronisiere Zwischenablage mit %s (Strg+C beendet) …", cfg.Server)
	ag.Run(ctx)
}

func status(cfg *client.Config) {
	fmt.Println("Konfiguration:", cfg.Path())
	if client.Portable() {
		fmt.Println("Modus:         portabel")
	}
	if !cfg.Configured() {
		fmt.Println("Status:        nicht eingerichtet")
		return
	}
	fmt.Println("Server:       ", cfg.Server)
	fmt.Println("Gerät:        ", cfg.DeviceName, "("+cfg.DeviceID+")")
	fmt.Println("Auto senden:  ", cfg.AutoSend, " Auto empfangen:", cfg.AutoReceive)
	me, err := client.NewAPI(cfg).Me()
	if err != nil {
		fmt.Println("Verbindung:    FEHLER –", err)
		os.Exit(1)
	}
	fmt.Printf("Verbindung:    ok – Nutzer %s, Server-Version %s\n", me.User.Name, me.Server.Version)
}

func selfUpdate(checkOnly bool) {
	update.Cleanup()
	if update.IsDevBuild() {
		fail(errors.New("Entwicklerversion – Updates bitte über das Install-Skript oder " + update.ReleasePage))
	}
	ctx := context.Background()
	rel, err := update.Check(ctx)
	check(err)
	if rel == nil {
		done("Wurmloch " + version.Version + " ist aktuell.")
		return
	}
	fmt.Printf("Neue Version verfügbar: %s (installiert: %s)\n", rel.Tag, version.Version)
	if checkOnly {
		return
	}
	res, err := update.Install(ctx, rel, progressPrinter("Download"))
	fmt.Fprintln(os.Stderr)
	check(err)
	if res == update.Quit {
		done("Installer gestartet – Wurmloch wird aktualisiert und neu gestartet.")
		return
	}
	done("Aktualisiert auf " + rel.Tag + ". Eine laufende Tray-App bitte neu starten.")
}
