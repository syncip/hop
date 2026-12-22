// Package tray implements the hop system tray app for Windows and Linux.
package tray

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"

	"github.com/syncip/hop/internal/client"
	"github.com/syncip/hop/internal/flyout"
	"github.com/syncip/hop/internal/hotkey"
	"github.com/syncip/hop/internal/popup"
	"github.com/syncip/hop/internal/update"
	"github.com/syncip/hop/internal/version"
)

var (
	//go:embed icon.png
	iconPNG []byte
	//go:embed icon_off.png
	iconOffPNG []byte
	//go:embed icon.ico
	iconICO []byte
	//go:embed icon_off.ico
	iconOffICO []byte
)

func icon(online bool) []byte {
	if runtime.GOOS == "windows" {
		if online {
			return iconICO
		}
		return iconOffICO
	}
	if online {
		return iconPNG
	}
	return iconOffPNG
}

const slots = 10
const lockAddr = "127.0.0.1:47420"

type app struct {
	cfg      *client.Config
	settings *client.SettingsUI

	mu     sync.Mutex
	agent  *client.Agent
	cancel context.CancelFunc

	mStatus   *systray.MenuItem
	mOpen     *systray.MenuItem
	mOpenFull *systray.MenuItem
	mSendClip *systray.MenuItem
	mSendFile *systray.MenuItem
	mRecent   *systray.MenuItem
	mSlots    [slots]*systray.MenuItem
	slotItems [slots]client.Item
	mAutoSend *systray.MenuItem
	mAutoRecv *systray.MenuItem
	mPopup    *systray.MenuItem
	mRecvClip *systray.MenuItem
	hotkeys   hotkey.Manager
	mMask     *systray.MenuItem
	mAutostrt *systray.MenuItem
	mSettings *systray.MenuItem
	mQuit     *systray.MenuItem

	mKey       *systray.MenuItem
	mKeyShow   *systray.MenuItem
	mKeyCopy   *systray.MenuItem
	mLinkCopy  *systray.MenuItem
	keyVisible bool

	mUpdate      *systray.MenuItem
	mUpdateAuto  *systray.MenuItem
	mUpdateCheck *systray.MenuItem
	pending      *update.Release
	notified     string
	checkNow     chan bool // true = manual check (report "up to date")
}

// Run starts the tray app and blocks until it quits. afterUpdate waits for the
// previous instance (which just installed an update) to release the lock.
func Run(cfg *client.Config, afterUpdate bool) {
	update.Cleanup()
	client.MigrateLegacy()
	ln, err := net.Listen("tcp", lockAddr)
	for i := 0; err != nil && afterUpdate && i < 40; i++ {
		time.Sleep(250 * time.Millisecond)
		ln, err = net.Listen("tcp", lockAddr)
	}
	if err != nil {
		// Another instance runs: ask it to show the web UI and leave.
		if c, err := net.DialTimeout("tcp", lockAddr, time.Second); err == nil {
			_, _ = c.Write([]byte("open\n"))
			_ = c.Close()
		}
		return
	}
	a := &app{cfg: cfg, checkNow: make(chan bool, 1)}
	a.settings = &client.SettingsUI{Cfg: cfg, OnSaved: a.restart}
	go a.acceptSignals(ln)
	systray.Run(a.onReady, a.onExit)
}

func (a *app) acceptSignals(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 16)
		n, _ := c.Read(buf)
		_ = c.Close()
		if strings.TrimSpace(string(buf[:n])) == "open" {
			a.openUI(true)
		}
	}
}

func (a *app) onReady() {
	systray.SetIcon(icon(false))
	systray.SetTitle("")
	systray.SetTooltip("hop")

	a.mStatus = systray.AddMenuItem("hop – verbinde …", "")
	a.mStatus.Disable()
	a.mUpdate = systray.AddMenuItem("Update installieren", "Neue Version herunterladen, installieren und neu starten")
	a.mUpdate.Hide()
	systray.AddSeparator()
	a.mOpen = systray.AddMenuItem("hop öffnen", "Mini-Fenster mit allen Inhalten (auch: Linksklick aufs Symbol)")
	a.mOpenFull = systray.AddMenuItem("Menü öffnen", "Großes Fenster: Senden, Suche, Geräte, Verbinden, Einstellungen")
	// left click on the tray icon opens the compact window, right click the menu
	systray.SetOnTapped(func() { a.openUI(true) })
	popup.OnClick(func() { a.openUI(true) }) // clicking the clipboard popup opens hop
	flyout.OnMessage(a.onFlyout)
	a.mSendClip = systray.AddMenuItem("Zwischenablage jetzt senden", "")
	a.mRecvClip = systray.AddMenuItem("Neuesten Text in die Zwischenablage", "Den zuletzt an hop gesendeten Text hier einfügbar machen")
	a.mSendFile = systray.AddMenuItem("Datei senden …", "")
	a.mRecent = systray.AddMenuItem("Letzte Inhalte", "Klick: Text kopieren bzw. Datei herunterladen")
	for i := range a.mSlots {
		a.mSlots[i] = a.mRecent.AddSubMenuItem("", "")
		a.mSlots[i].Hide()
	}
	systray.AddSeparator()
	a.mAutoSend = systray.AddMenuItemCheckbox("Kopierten Text automatisch senden", "", a.cfg.AutoSend)
	a.mAutoRecv = systray.AddMenuItemCheckbox("Empfangenen Text automatisch einfügen", "", a.cfg.AutoReceive)
	a.mMask = systray.AddMenuItemCheckbox("Mögliche Passwörter verdecken", "Texte, die wie Passwörter/Schlüssel aussehen, nur als •••• anzeigen", !a.cfg.ShowSecrets)
	a.mPopup = systray.AddMenuItemCheckbox("Popup bei Zwischenablage-Sync", "Kurzer Hinweis, wenn Text gesendet oder empfangen wurde", !a.cfg.NoClipPopup)
	startLabel := "Beim Anmelden starten"
	a.mAutostrt = systray.AddMenuItemCheckbox(startLabel, "", client.AutostartEnabled())
	a.mKey = systray.AddMenuItem("", "Dein Schlüssel (UUID) – wie ein Passwort behandeln")
	a.mKeyShow = a.mKey.AddSubMenuItem("Schlüssel anzeigen", "")
	a.mKeyCopy = a.mKey.AddSubMenuItem("Schlüssel kopieren", "")
	a.mLinkCopy = a.mKey.AddSubMenuItem("Kopplungs-Link kopieren", "Zum Einrichten weiterer Geräte (hop pair LINK)")
	a.renderKey()
	a.mSettings = systray.AddMenuItem("Einstellungen …", "")
	systray.AddSeparator()
	about := systray.AddMenuItem("hop "+version.Version+portableNote(), "")
	a.mUpdateCheck = about.AddSubMenuItem("Jetzt nach Updates suchen", "")
	a.mUpdateAuto = about.AddSubMenuItemCheckbox("Automatisch nach Updates suchen", "", !a.cfg.NoUpdateCheck)
	a.mQuit = systray.AddMenuItem("Beenden", "")

	for i := range a.mSlots {
		go func(i int) {
			for range a.mSlots[i].ClickedCh {
				a.useSlot(i)
			}
		}(i)
	}
	go a.loop()
	go a.updateLoop()
	a.applyHotkeys()

	if a.cfg.Configured() {
		a.start()
	} else {
		a.mStatus.SetTitle("Nicht eingerichtet")
		a.openSettings()
	}
}

func portableNote() string {
	if client.Portable() {
		return " (portabel)"
	}
	return ""
}

func (a *app) onExit() {
	a.hotkeys.Stop()
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
}

func (a *app) loop() {
	for {
		select {
		case <-a.mOpen.ClickedCh:
			a.openUI(true)
		case <-a.mOpenFull.ClickedCh:
			a.openUI(false)
		case <-a.mSendClip.ClickedCh:
			go a.sendClipboard()
		case <-a.mRecvClip.ClickedCh:
			go a.hotkeyReceive()
		case <-a.mSendFile.ClickedCh:
			go a.sendFiles()
		case <-a.mAutoSend.ClickedCh:
			a.cfg.AutoSend = !a.cfg.AutoSend
			setChecked(a.mAutoSend, a.cfg.AutoSend)
			_ = a.cfg.Save()
		case <-a.mMask.ClickedCh:
			a.cfg.ShowSecrets = !a.cfg.ShowSecrets
			setChecked(a.mMask, !a.cfg.ShowSecrets)
			_ = a.cfg.Save()
			if ag := a.currentAgent(); ag != nil {
				a.render(ag)
			}
		case <-a.mPopup.ClickedCh:
			a.cfg.NoClipPopup = !a.cfg.NoClipPopup
			setChecked(a.mPopup, !a.cfg.NoClipPopup)
			_ = a.cfg.Save()
		case <-a.mAutoRecv.ClickedCh:
			a.cfg.AutoReceive = !a.cfg.AutoReceive
			setChecked(a.mAutoRecv, a.cfg.AutoReceive)
			_ = a.cfg.Save()
		case <-a.mAutostrt.ClickedCh:
			on := !client.AutostartEnabled()
			if err := client.SetAutostart(on); err != nil {
				client.Notify("hop", "Autostart konnte nicht geändert werden: "+err.Error())
			}
			setChecked(a.mAutostrt, client.AutostartEnabled())
		case <-a.mSettings.ClickedCh:
			a.openSettings()
		case <-a.mKeyShow.ClickedCh:
			a.keyVisible = !a.keyVisible
			a.renderKey()
			if a.keyVisible {
				go func() { // hide again automatically
					time.Sleep(20 * time.Second)
					a.keyVisible = false
					a.renderKey()
				}()
			}
		case <-a.mKeyCopy.ClickedCh:
			a.copySecret(a.cfg.Key, "Schlüssel kopiert")
		case <-a.mLinkCopy.ClickedCh:
			a.copySecret(client.PairLink(a.cfg.Server, a.cfg.Key), "Kopplungs-Link kopiert")
		case <-a.mUpdate.ClickedCh:
			go a.installUpdate()
		case <-a.mUpdateCheck.ClickedCh:
			select {
			case a.checkNow <- true:
			default:
			}
		case <-a.mUpdateAuto.ClickedCh:
			a.cfg.NoUpdateCheck = !a.cfg.NoUpdateCheck
			setChecked(a.mUpdateAuto, !a.cfg.NoUpdateCheck)
			_ = a.cfg.Save()
		case <-a.mQuit.ClickedCh:
			systray.Quit()
			return
		}
	}
}

func setChecked(m *systray.MenuItem, on bool) {
	if on {
		m.Check()
	} else {
		m.Uncheck()
	}
}

func (a *app) start() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	ag := client.NewAgent(client.NewAPI(a.cfg))
	a.agent = ag
	ag.OnChange = func() { a.render(ag) }
	ag.OnSent = func(it client.Item) {
		if !a.cfg.NoClipPopup {
			client.NotifyClip("An hop gesendet", a.popupText(it))
		}
	}
	ag.OnIncoming = func(it client.Item) {
		if it.Kind == "text" && a.cfg.AutoReceive && !a.cfg.NoClipPopup {
			client.NotifyClip("In die Zwischenablage kopiert", a.popupText(it)+"\nvon "+it.DeviceName)
		}
		if it.Kind == "file" {
			client.Notify("Datei in hop: "+it.FileName, fmt.Sprintf("von %s · %s – über das Tray-Menü herunterladen", it.DeviceName, human(it.Size)))
		}
	}
	ag.OnAuthFail = func() {
		a.mStatus.SetTitle("Schlüssel ungültig – bitte Einstellungen prüfen")
	}
	go ag.Run(ctx)
	if a.useFlyout() {
		u := a.flyoutURL()
		go func() {
			if err := flyout.Preload(u); err != nil {
				log.Printf("Flyout: %v", err)
			}
		}()
	}
}

func (a *app) useFlyout() bool {
	return runtime.GOOS == "windows" && a.cfg.Configured() && flyout.Available()
}

func (a *app) flyoutURL() string {
	return client.ClientURL(a.cfg, url.Values{"dock": {"1"}, "flyout": {"1"}})
}

func (a *app) popupText(it client.Item) string {
	if !a.cfg.ShowSecrets && client.LooksLikeSecret(it.Text) {
		return "•••••••• (mögliches Passwort, verdeckt)"
	}
	return client.Snippet(it.Text, 90)
}

// renderKey shows the key masked (first and last 4 characters) or in full.
func (a *app) renderKey() {
	if !a.cfg.Configured() {
		a.mKey.Hide()
		return
	}
	a.mKey.Show()
	if a.keyVisible {
		a.mKey.SetTitle("Schlüssel: " + a.cfg.Key)
		a.mKeyShow.SetTitle("Schlüssel verbergen")
	} else {
		a.mKey.SetTitle("Schlüssel: " + client.MaskKey(a.cfg.Key))
		a.mKeyShow.SetTitle("Schlüssel anzeigen")
	}
}

// copySecret puts text into the clipboard without auto-sending it to the hop.
func (a *app) copySecret(text, msg string) {
	var err error
	if ag := a.currentAgent(); ag != nil {
		err = ag.CopyToClipboard(text)
	} else {
		err = client.WriteClipboard(text)
	}
	if err != nil {
		client.Notify("hop", "Kopieren fehlgeschlagen: "+err.Error())
		return
	}
	client.Notify("hop", msg)
}

func (a *app) restart() {
	a.renderKey()
	setChecked(a.mAutoSend, a.cfg.AutoSend)
	setChecked(a.mAutoRecv, a.cfg.AutoReceive)
	setChecked(a.mPopup, !a.cfg.NoClipPopup)
	setChecked(a.mMask, !a.cfg.ShowSecrets)
	a.applyHotkeys()
	a.start()
}

// applyHotkeys (re-)registers the global shortcuts from the configuration.
func (a *app) applyHotkeys() {
	if !hotkey.Supported() {
		return
	}
	var binds []hotkey.Binding
	sendLabel, recvLabel, histLabel := "Zwischenablage jetzt senden", "Neuesten Text in die Zwischenablage", "hop öffnen"
	add := func(spec string, fn func(), label *string) {
		if spec == "" {
			return
		}
		c, err := hotkey.Parse(spec)
		if err != nil {
			client.Notify("hop: Tastenkürzel ungültig", err.Error())
			return
		}
		binds = append(binds, hotkey.Binding{Combo: c, Fn: fn})
		*label += "  (" + c.Text + ")"
	}
	add(a.cfg.SendHotkey(), a.hotkeySend, &sendLabel)
	add(a.cfg.ReceiveHotkey(), a.hotkeyReceive, &recvLabel)
	add(a.cfg.HistoryHotkey(), func() { a.openUI(true) }, &histLabel)
	for combo, err := range a.hotkeys.Start(binds) {
		log.Printf("Tastenkürzel %s: %v", combo, err)
		client.Notify("hop: Tastenkürzel belegt", err.Error()+" – in den Einstellungen eine andere Kombination wählen.")
	}
	a.mSendClip.SetTitle(sendLabel)
	a.mRecvClip.SetTitle(recvLabel)
	a.mOpen.SetTitle(histLabel)
}

// hotkeySend copies the current selection (Strg+C in the active program) and sends it.
func (a *app) hotkeySend() {
	ag := a.currentAgent()
	if ag == nil {
		return
	}
	hotkey.CopySelection()
	it, err := ag.SendClipboard()
	if err != nil {
		client.Notify("hop", err.Error())
		return
	}
	if it == nil && !a.cfg.NoClipPopup { // already sent by automatic sync a moment ago
		if online, _ := ag.Status(); online {
			client.NotifyClip("An hop gesendet", "bereits übertragen")
		} else {
			client.NotifyClip("hop ist offline", "Wird gesendet, sobald der Server erreichbar ist")
		}
	}
}

// hotkeyReceive puts the newest text from the hop into the clipboard.
func (a *app) hotkeyReceive() {
	ag := a.currentAgent()
	if ag == nil {
		return
	}
	for _, it := range ag.Items() {
		if it.Kind != "text" {
			continue
		}
		if err := ag.CopyToClipboard(it.Text); err != nil {
			client.Notify("hop", "Kopieren fehlgeschlagen: "+err.Error())
			return
		}
		if !a.cfg.NoClipPopup {
			client.NotifyClip("Aus hop kopiert", a.popupText(it)+"\nvon "+it.DeviceName)
		}
		return
	}
	client.Notify("hop", "Kein Text in hop.")
}

func (a *app) currentAgent() *client.Agent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.agent
}

func (a *app) render(ag *client.Agent) {
	if ag != a.currentAgent() {
		return
	}
	online, errText := ag.Status()
	systray.SetIcon(icon(online))
	items := ag.Items()
	if online {
		a.mStatus.SetTitle(fmt.Sprintf("Verbunden · %d Inhalte", len(items)))
		systray.SetTooltip("hop – verbunden")
	} else {
		t := "Offline – verbinde erneut …"
		if errText != "" && len(errText) < 60 {
			t = "Offline: " + errText
		}
		a.mStatus.SetTitle(t)
		systray.SetTooltip("hop – offline")
	}
	for i := range a.mSlots {
		if i < len(items) {
			it := items[i]
			a.slotItems[i] = it
			prefix := "📋 "
			if it.Kind == "file" {
				prefix = "📄 "
			}
			a.mSlots[i].SetTitle(prefix + it.MaskedTitle(48, !a.cfg.ShowSecrets))
			a.mSlots[i].SetTooltip(fmt.Sprintf("von %s", it.DeviceName))
			a.mSlots[i].Show()
		} else {
			a.mSlots[i].Hide()
		}
	}
	if len(items) == 0 {
		a.mRecent.Disable()
	} else {
		a.mRecent.Enable()
	}
}

func (a *app) useSlot(i int) {
	ag := a.currentAgent()
	if ag == nil {
		return
	}
	it := a.slotItems[i]
	if it.Kind == "text" {
		if err := ag.CopyToClipboard(it.Text); err != nil {
			client.Notify("hop", "Kopieren fehlgeschlagen: "+err.Error())
		}
		return
	}
	go func() {
		path, err := ag.API.Download(it, a.cfg.Downloads(), nil)
		if err != nil {
			client.Notify("Download fehlgeschlagen", err.Error())
			return
		}
		client.Notify("Heruntergeladen", path)
		_ = client.RevealFile(path)
	}()
}

func (a *app) sendClipboard() {
	ag := a.currentAgent()
	if ag == nil {
		a.openSettings()
		return
	}
	if _, err := ag.SendClipboard(); err != nil {
		client.Notify("hop", err.Error())
	}
}

func (a *app) sendFiles() {
	ag := a.currentAgent()
	if ag == nil {
		a.openSettings()
		return
	}
	files, err := pickFiles()
	if err != nil {
		client.Notify("hop", err.Error())
		return
	}
	for _, f := range files {
		it, err := ag.API.SendFile(f, 0, nil)
		if err != nil {
			client.Notify("Senden fehlgeschlagen", err.Error())
			continue
		}
		client.Notify("Gesendet", it.FileName)
	}
}

// openUI opens the small hop list (dock) or the big window with all features.
// On Windows the list is a frameless flyout like Win+V; elsewhere a small app window.
func (a *app) openUI(dock bool) {
	if !a.cfg.Configured() {
		a.openSettings()
		return
	}
	if !dock {
		if err := client.OpenMenuWindow(a.cfg, ""); err != nil {
			log.Print(err)
		}
		return
	}
	if a.useFlyout() {
		if err := flyout.Toggle(a.flyoutURL()); err == nil {
			return
		} else {
			log.Printf("Flyout: %v", err)
		}
	}
	if err := client.OpenClientWindow(a.cfg, true); err != nil {
		log.Print(err)
	}
}

// onFlyout handles clicks in the flyout list.
func (a *app) onFlyout(m flyout.Msg) {
	ag := a.currentAgent()
	switch m.Cmd {
	case "close":
		flyout.Hide()
	case "menu":
		flyout.Hide()
		if err := client.OpenMenuWindow(a.cfg, m.Tab); err != nil {
			log.Print(err)
		}
	case "open":
		if u, err := url.Parse(m.URL); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
			flyout.Hide()
			_ = client.OpenURL(u.String())
		}
	case "pasted": // the page has put an image into the clipboard itself
		a.pasteIntoPrevious()
	case "pick", "copy", "download":
		if ag == nil {
			return
		}
		it, ok := a.findItem(ag, m.ID)
		if !ok {
			return
		}
		if it.Kind == "text" && m.Cmd != "download" {
			if err := ag.CopyToClipboard(it.Text); err != nil {
				client.Notify("hop", "Kopieren fehlgeschlagen: "+err.Error())
				return
			}
			if m.Cmd == "pick" {
				a.pasteIntoPrevious()
			}
			return
		}
		flyout.Hide()
		go func() {
			path, err := ag.API.Download(it, a.cfg.Downloads(), nil)
			if err != nil {
				client.Notify("Download fehlgeschlagen", err.Error())
				return
			}
			_ = client.RevealFile(path)
		}()
	}
}

// pasteIntoPrevious closes the flyout and pastes into the program that was active
// before it opened – or just leaves the content in the clipboard.
func (a *app) pasteIntoPrevious() {
	target := flyout.PasteTarget()
	flyout.Hide()
	if target == 0 {
		return
	}
	time.Sleep(60 * time.Millisecond)
	if flyout.Activate(target) {
		time.Sleep(80 * time.Millisecond)
		hotkey.Paste()
	}
}

func (a *app) findItem(ag *client.Agent, id string) (client.Item, bool) {
	for _, it := range ag.Items() {
		if it.ID == id {
			return it, true
		}
	}
	ag.Refresh()
	for _, it := range ag.Items() {
		if it.ID == id {
			return it, true
		}
	}
	return client.Item{}, false
}

func (a *app) openSettings() {
	u, err := a.settings.URL()
	if err != nil {
		client.Notify("hop", err.Error())
		return
	}
	_ = client.OpenAppWindow(u, 440, 720)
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

// pickFiles shows a native file dialog.
func pickFiles() ([]string, error) {
	var out []byte
	var err error
	switch runtime.GOOS {
	case "windows":
		ps := `Add-Type -AssemblyName System.Windows.Forms; $d = New-Object System.Windows.Forms.OpenFileDialog; $d.Multiselect = $true; $d.Title = 'hop – Dateien senden'; if ($d.ShowDialog() -eq 'OK') { [Console]::OutputEncoding = [Text.Encoding]::UTF8; $d.FileNames -join "` + "`n" + `" }`
		cmd := exec.Command("powershell", "-NoProfile", "-STA", "-Command", ps)
		hideCmd(cmd)
		out, err = cmd.Output()
	default:
		if p, e := exec.LookPath("zenity"); e == nil {
			out, err = exec.Command(p, "--file-selection", "--multiple", "--separator=\n", "--title=hop – Dateien senden").Output()
		} else if p, e := exec.LookPath("kdialog"); e == nil {
			out, err = exec.Command(p, "--getopenfilename", os.Getenv("HOME"), "--multiple", "--separate-output").Output()
		} else {
			return nil, fmt.Errorf("kein Dateidialog gefunden (zenity oder kdialog installieren) – alternativ: hop send DATEI")
		}
	}
	if err != nil {
		return nil, nil // cancelled
	}
	var files []string
	for _, l := range strings.Split(strings.ReplaceAll(string(out), "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			files = append(files, l)
		}
	}
	return files, nil
}

// ---------------- updates ----------------

func (a *app) updateLoop() {
	timer := time.NewTimer(15 * time.Second)
	for {
		manual := false
		select {
		case <-timer.C:
			timer.Reset(12 * time.Hour)
			if a.cfg.NoUpdateCheck {
				continue
			}
		case manual = <-a.checkNow:
		}
		a.checkUpdate(manual)
	}
}

func (a *app) checkUpdate(manual bool) {
	if update.IsDevBuild() {
		if manual {
			client.Notify("hop", "Entwicklerversion – keine automatischen Updates.")
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rel, err := update.Check(ctx)
	if err != nil {
		if manual {
			client.Notify("hop", err.Error())
		}
		return
	}
	if rel == nil {
		if manual {
			client.Notify("hop ist aktuell", "Version "+version.Version)
		}
		return
	}
	a.mu.Lock()
	a.pending = rel
	a.mu.Unlock()
	a.mUpdate.SetTitle("⬆ Update auf " + rel.Tag + " installieren")
	a.mUpdate.Enable()
	a.mUpdate.Show()
	if manual || a.notified != rel.Tag {
		a.notified = rel.Tag
		client.Notify("hop "+rel.Tag+" ist verfügbar", "Im Tray-Menü auf „Update installieren“ klicken.")
	}
}

func (a *app) installUpdate() {
	a.mu.Lock()
	rel := a.pending
	a.mu.Unlock()
	if rel == nil {
		return
	}
	a.mUpdate.Disable()
	a.mUpdate.SetTitle("Update wird geladen …")
	last := time.Time{}
	res, err := update.Install(context.Background(), rel, func(got, total int64) {
		if total > 0 && time.Since(last) > 300*time.Millisecond {
			last = time.Now()
			a.mUpdate.SetTitle(fmt.Sprintf("Update wird geladen … %d %%", got*100/total))
		}
	})
	if err != nil {
		client.Notify("Update fehlgeschlagen", err.Error())
		a.mUpdate.SetTitle("⬆ Update auf " + rel.Tag + " installieren")
		a.mUpdate.Enable()
		return
	}
	if res == update.Restart {
		if err := update.Relaunch("tray", "--after-update"); err != nil {
			client.Notify("hop", "Update installiert – bitte hop neu starten.")
		}
	}
	systray.Quit()
}
