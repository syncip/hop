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
	"github.com/syncip/hop/internal/taskbar"
	"github.com/syncip/hop/internal/update"
	"github.com/syncip/hop/internal/version"
	"github.com/syncip/hop/internal/winui"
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
	mRecvClip *systray.MenuItem
	hotkeys   hotkey.Manager
	mSettings *systray.MenuItem
	mQuit     *systray.MenuItem

	mUpdate      *systray.MenuItem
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
		Signal(true)
		return
	}
	a := &app{cfg: cfg, checkNow: make(chan bool, 1)}
	a.settings = &client.SettingsUI{Cfg: cfg, OnSaved: a.restart, OnOption: a.optionChanged}
	go a.acceptSignals(ln)
	systray.Run(a.onReady, a.onExit)
}

// Signal asks a running tray app to open the list or the main window.
func Signal(list bool) bool {
	c, err := net.DialTimeout("tcp", lockAddr, time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	cmd := "menu\n"
	if list {
		cmd = "open\n"
	}
	_, err = c.Write([]byte(cmd))
	return err == nil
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
		switch strings.TrimSpace(string(buf[:n])) {
		case "open":
			a.openUI(true)
		case "menu":
			a.openUI(false)
		}
	}
}

func (a *app) onReady() {
	winui.Setup(iconICO)
	winui.OnMessage(a.onMain)
	client.RegisterToasts(iconPNG)
	systray.SetIcon(icon(false))
	systray.SetTitle("")
	systray.SetTooltip("hop")

	a.mStatus = systray.AddMenuItem("hop – verbinde …", "")
	a.mStatus.Disable()
	a.mUpdate = systray.AddMenuItem("Update installieren", "Neue Version herunterladen, installieren und neu starten")
	a.mUpdate.Hide()
	systray.AddSeparator()
	a.mOpen = systray.AddMenuItem("hop-Liste öffnen", "Alle Inhalte (auch: Linksklick aufs Symbol)")
	a.mOpenFull = systray.AddMenuItem("Hauptfenster öffnen", "Senden, Suche, Geräte, Verbinden, Einstellungen")
	// left click on the tray icon opens the list, right click the menu
	systray.SetOnTapped(func() { a.openUI(true) })
	popup.OnClick(func() { a.openUI(true) }) // clicking the clipboard popup opens hop
	flyout.OnMessage(a.onFlyout)
	a.mRecent = systray.AddMenuItem("Letzte Inhalte", "Klick: Text kopieren bzw. Datei herunterladen")
	for i := range a.mSlots {
		a.mSlots[i] = a.mRecent.AddSubMenuItem("", "")
		a.mSlots[i].Hide()
	}
	systray.AddSeparator()
	a.mSendClip = systray.AddMenuItem("Zwischenablage senden", "")
	a.mSendFile = systray.AddMenuItem("Datei senden …", "")
	a.mRecvClip = systray.AddMenuItem("Neuesten Text holen", "Den zuletzt an hop gesendeten Text hier einfügbar machen")
	systray.AddSeparator()
	a.mAutoSend = systray.AddMenuItemCheckbox("Automatisch senden", "Jeden kopierten Text an hop senden", a.cfg.AutoSend)
	a.mAutoRecv = systray.AddMenuItemCheckbox("Automatisch empfangen", "Neue Texte in die Zwischenablage übernehmen", a.cfg.AutoReceive)
	systray.AddSeparator()
	a.mSettings = systray.AddMenuItem("Einstellungen", "")
	a.mUpdateCheck = systray.AddMenuItem("Nach Updates suchen", "hop "+version.Version+portableNote())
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
	a.applyTaskbar()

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
		case <-a.mAutoRecv.ClickedCh:
			a.cfg.AutoReceive = !a.cfg.AutoReceive
			setChecked(a.mAutoRecv, a.cfg.AutoReceive)
			_ = a.cfg.Save()
		case <-a.mSettings.ClickedCh:
			a.openSettings()
		case <-a.mUpdate.ClickedCh:
			go a.installUpdate()
		case <-a.mUpdateCheck.ClickedCh:
			select {
			case a.checkNow <- true:
			default:
			}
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
		a.notice("Gesendet", "An hop gesendet", a.popupText(it))
	}
	ag.OnIncoming = func(it client.Item) {
		if it.Kind == "text" && a.cfg.AutoReceive {
			a.notice("Bereit zum Einfügen", "In die Zwischenablage kopiert", a.popupText(it)+"\nvon "+it.DeviceName)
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

// notice confirms a sync: on the taskbar display if it can be seen, else as a popup.
func (a *app) notice(short, title, body string) {
	if taskbar.Visible() {
		taskbar.Flash(short)
	} else if !a.cfg.NoClipPopup {
		client.NotifyClip(title, body)
	}
}

// applyTaskbar shows or hides the display on the taskbar.
func (a *app) applyTaskbar() {
	if a.cfg.NoTaskbar || !a.cfg.Configured() {
		taskbar.Stop()
		return
	}
	taskbar.Start(iconPNG, taskbar.Handlers{
		Open:  func() { a.openUI(true) },
		Copy:  a.copyNewest,
		Files: a.sendPaths,
	})
}

// copyNewest copies the newest text again or downloads the newest file.
func (a *app) copyNewest() {
	ag := a.currentAgent()
	if ag == nil {
		return
	}
	items := ag.Items()
	if len(items) == 0 {
		return
	}
	if items[0].Kind == "text" {
		a.hotkeyReceive()
	} else {
		a.useSlot(0)
	}
}

func (a *app) popupText(it client.Item) string {
	if !a.cfg.ShowSecrets && client.LooksLikeSecret(it.Text) {
		return "•••••••• (mögliches Passwort, verdeckt)"
	}
	return client.Snippet(it.Text, 90)
}

func (a *app) restart() {
	a.optionChanged()
	a.start()
}

// optionChanged brings the tray menu and the shortcuts in line with the settings.
func (a *app) optionChanged() {
	setChecked(a.mAutoSend, a.cfg.AutoSend)
	setChecked(a.mAutoRecv, a.cfg.AutoReceive)
	a.applyHotkeys()
	a.applyTaskbar()
	if ag := a.currentAgent(); ag != nil {
		a.render(ag)
	}
}

// applyHotkeys (re-)registers the global shortcuts from the configuration.
func (a *app) applyHotkeys() {
	if !hotkey.Supported() {
		return
	}
	var binds []hotkey.Binding
	sendLabel, recvLabel, histLabel := "Zwischenablage senden", "Neuesten Text holen", "hop-Liste öffnen"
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
		*label += "\t" + c.Text // shown right-aligned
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
	if it == nil { // already sent by automatic sync a moment ago
		if online, _ := ag.Status(); online {
			a.notice("Gesendet", "An hop gesendet", "bereits übertragen")
		} else if !a.cfg.NoClipPopup {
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
		a.notice("Kopiert", "Aus hop kopiert", a.popupText(it)+"\nvon "+it.DeviceName)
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
	st := taskbar.State{Online: online}
	if len(items) > 0 {
		it := items[0]
		st.Text, st.From, st.Time = it.MaskedTitle(80, !a.cfg.ShowSecrets), it.DeviceName, it.Created
		if it.DeviceID == a.cfg.DeviceID {
			st.From = "Dieser PC"
		}
	}
	taskbar.Set(st)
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
	if a.currentAgent() == nil {
		a.openSettings()
		return
	}
	files, err := pickFiles()
	if err != nil {
		client.Notify("hop", err.Error())
		return
	}
	a.sendPaths(files)
}

func (a *app) sendPaths(files []string) {
	ag := a.currentAgent()
	if ag == nil {
		return
	}
	for _, f := range files {
		it, err := ag.API.SendFile(f, 0, nil)
		if err != nil {
			client.Notify("Senden fehlgeschlagen", err.Error())
			continue
		}
		if taskbar.Visible() {
			taskbar.Flash("Gesendet")
		} else {
			client.Notify("Gesendet", it.FileName)
		}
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
		a.openMain("")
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

// openMain opens the big window, optionally on a tab.
func (a *app) openMain(tab string) {
	if a.useFlyout() {
		x := url.Values{"dock": {"0"}}
		if tab != "" {
			x.Set("tab", tab)
		}
		err := winui.OpenMain(client.ClientURL(a.cfg, x), true)
		if err == nil {
			return
		}
		log.Printf("Hauptfenster: %v", err)
	}
	if err := client.OpenMenuWindow(a.cfg, tab); err != nil {
		log.Print(err)
	}
}

// onMain handles messages of the main window.
func (a *app) onMain(m winui.Msg) {
	switch m.Cmd {
	case "menu":
		a.openMain(m.Tab)
	case "settings":
		a.openSettings()
	case "open", "download", "copy":
		a.onFlyout(m)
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
		a.openMain(m.Tab)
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
	if runtime.GOOS == "windows" && flyout.Available() {
		if err := winui.OpenMain(u, true); err == nil {
			return
		}
	}
	_ = client.OpenAppWindow(u, 760, 760)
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
