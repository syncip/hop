<p align="center"><img src="packaging/icons/hop-256.png" width="96" alt=""></p>

<h1 align="center">hop</h1>

<p align="center"><b>Eine Zwischenablage für alle deine Geräte</b> – Windows, Linux, Android und Browser.<br>
Kopiere etwas am PC und füge es am Handy ein. Lass Dateien rüberhüpfen und hol sie woanders wieder ab.<br>
Selbst gehostet auf deinem eigenen Server, ohne Nutzerkonten – ein Schlüssel genügt.</p>

> **Früher „Wurmloch“.** Bestehende Installationen aktualisieren sich automatisch auf hop – Schlüssel, Daten und Einstellungen bleiben erhalten. Details unter [Umstieg von Wurmloch](#umstieg-von-wurmloch).

---

## Was kann hop?

- **Geteilte Zwischenablage** – kopierter Text landet automatisch auf allen deinen Geräten (abschaltbar).
- **Dateien kurzzeitig ablegen** – Inhalte verschwinden nach 24 Stunden (einstellbar pro Nutzer und pro Inhalt: Minuten, Stunden, Tage oder nie).
- **Vorschau für alles** – Bilder, Videos und Musik direkt ansehen bzw. abspielen (gestreamt, ohne kompletten Download). Links sind anklickbar und bekommen eine Mini-Vorschau (YouTube, Twitch, Vimeo, Artikel …).
- **Bearbeiten** – Texte nachträglich ändern, Dateien umbenennen. Kopieren, Teilen, Bearbeiten und Löschen per Symbol.
- **Überblick** – welche Geräte verbunden sind (live online/offline) und was gerade bereitliegt.
- **Einfache Nutzerverwaltung** – jeder Nutzer hat einen eigenen Schlüssel (UUID) und eine eigene Ablage. Kein Konto, kein Passwort.
- **Öffentliche Links** – einzelne Texte oder Dateien per Link an Leute ohne hop weitergeben (jederzeit widerrufbar, endet mit dem Inhalt). Videos und Musik lassen sich auch dort direkt abspielen.
- **Suchen & filtern** – nach Text, Dateiname oder Gerät; nur Texte, Dateien, Bilder, Audio & Video, Links oder geteilte Inhalte.
- **Koppeln per QR-Code** – Handy-App scannt den Code aus der Weboberfläche, fertig.
- **Passwort-Manager-sicher** – Inhalte, die KeePass, Bitwarden, KeePassXC & Co. als vertraulich markieren, werden nie automatisch gesendet; Passwort-ähnliche Texte werden verdeckt angezeigt.
- **Kurz auf der Kommandozeile** – `echo hallo | hop` hier, `hop paste` dort.

| Plattform | Was du bekommst |
|---|---|
| **Server** (Ubuntu/Debian) | Ein einziges Programm + Weboberfläche, systemd-Dienst oder Docker, optional automatisches HTTPS (Caddy) |
| **Windows** | Tray-App mit Auto-Sync, Verlauf wie Win+V, Hauptfenster im Windows-11-Design (hell/dunkel, Akzentfarbe des Systems), eigenem Popup, Tastenkürzeln, „Senden an → hop“, Kommandozeile – als Installer **oder portabel** |
| **Linux** (Debian/Ubuntu) | Tray-App (X11/Wayland), Kommandozeile, Hintergrund-Dienst für Headless-Systeme |
| **Android** | App mit Teilen-Ziel, Schnelleinstellungs-Kachel, QR-Kopplung, Player, optionaler Hintergrund-Sync |
| **Browser** | Vollständige Weboberfläche (Drag & Drop, Strg+V für Dateien/Bilder, Nutzerverwaltung) |

---

## Installation

### 1. Server (Ubuntu / Debian)

Mit eigener Domain und automatischem HTTPS (empfohlen, Port 80 und 443 müssen erreichbar sein):

```bash
curl -fsSL https://raw.githubusercontent.com/syncip/hop/main/scripts/install-server.sh | sudo bash -s -- --domain clip.example.com
```

Nur im Heimnetz / hinter eigenem Reverse-Proxy (HTTP auf Port 7420):

```bash
curl -fsSL https://raw.githubusercontent.com/syncip/hop/main/scripts/install-server.sh | sudo bash
```

Am Ende zeigt das Skript die Adresse der Weboberfläche und den **Admin-Schlüssel** an.
Dasselbe Kommando aktualisiert später auf die neueste Version (Konfiguration und Daten bleiben erhalten) – und stellt eine alte Wurmloch-Installation automatisch auf hop um.

### 1b. Server per Docker Compose (Alternative)

Image: `ghcr.io/syncip/hop` (amd64, arm64, armv7).

```bash
mkdir hop && cd hop
curl -fsSLO https://raw.githubusercontent.com/syncip/hop/main/docker-compose.yml
docker compose up -d                              # HTTP auf Port 7420
docker compose logs hop | grep Schlüssel          # Admin-Schlüssel des ersten Starts
```

Mit automatischem HTTPS (Caddy, Ports 80/443 müssen erreichbar sein):

```bash
printf 'HOP_DOMAIN=clip.example.com\nHOP_PUBLIC_URL=https://clip.example.com\n' > .env
docker compose --profile https up -d
```

Nutzer verwalten: `docker compose exec hop hop-server user add Anna` (ebenso `list`, `reset`, `remove`).
Aktualisieren: `docker compose pull && docker compose up -d`.

> **Warum überhaupt ein Server?** Deine Geräte stecken meist in verschiedenen Netzen hinter NAT und sind selten gleichzeitig online. Der Server ist der Treffpunkt, der Inhalte bis zu ihrem Ablauf bereithält – ein kleiner VPS oder ein Raspberry Pi reicht.

### 2. Windows

- **Installer:** [`hop-setup.exe`](https://github.com/syncip/hop/releases/latest/download/hop-setup.exe) – ohne Admin-Rechte, mit Autostart und „Senden an“.
- **Portabel:** [`hop-portable_windows_amd64.zip`](https://github.com/syncip/hop/releases/latest/download/hop-portable_windows_amd64.zip) entpacken, `hop.exe` starten. Die Konfiguration liegt dann neben der exe (z. B. auf dem USB-Stick) – praktisch für den Arbeits-PC.
- **Per PowerShell:**

  ```powershell
  irm https://raw.githubusercontent.com/syncip/hop/main/scripts/install-client.ps1 | iex
  ```

Beim ersten Start öffnet sich die Einrichtung: Server-Adresse und Schlüssel eintragen – oder den Kopplungs-Link aus der Weboberfläche einfügen.

### 3. Linux-Client (Debian / Ubuntu)

```bash
curl -fsSL https://raw.githubusercontent.com/syncip/hop/main/scripts/install-client.sh | bash
```

Direkt koppeln: `… | bash -s -- --pair "hop://pair?server=…&key=…"`
Ohne Desktop (Server, SSH): `… | bash -s -- --service` synchronisiert per systemd-User-Dienst.

> GNOME braucht für das Tray-Symbol die Erweiterung *AppIndicator* (unter Ubuntu vorinstalliert, unter Debian: `gnome-shell-extension-appindicator`).

### 4. Android

[`hop-android.apk`](https://github.com/syncip/hop/releases/latest/download/hop-android.apk) auf dem Handy herunterladen und installieren (einmalig „Installation aus dieser Quelle zulassen“).
In der App **QR-Code scannen** und den Code aus der Weboberfläche (*Gerät verbinden*) scannen.

---

## Benutzung

### Weboberfläche
Einfach die Server-Adresse im Browser öffnen. Text eingeben oder einfügen, Dateien hineinziehen oder mit **Strg+V** einfügen (auch Screenshots). Unter *Geräte* siehst du, wer online ist, unter *Gerät verbinden* QR-Code und Kopplungs-Link.

Jeder Inhalt hat eine Symbolleiste: **Kopieren** (bzw. Herunterladen), **Teilen** (öffentlicher Link), **Bearbeiten** (Text ändern mit Strg+Enter speichern, Esc bricht ab – bzw. Datei umbenennen) und **Löschen**.

### Windows / Linux (Tray)
Das hop-Symbol im Infobereich zeigt den Verbindungsstatus. Kopierter Text wird automatisch geteilt, empfangener Text landet automatisch in der Zwischenablage. Ist der Server gerade nicht erreichbar, sendet hop kopierte Texte nach, sobald die Verbindung wieder steht (solange hop läuft), und übernimmt den neuesten verpassten Text.

- **Linksklick** auf das Symbol (oder **Win+Alt+V**) öffnet die **hop-Liste** – unter Windows als schlankes Panel unten rechts, aufgebaut wie der Windows-Zwischenablageverlauf (Win+V): Karten mit Text, Bildern, Videos und Link-Vorschau, oben die Suche und die Zahl der Geräte online. **Klick auf eine Karte fügt sie in das Programm ein, aus dem du gekommen bist** (per Tastenkürzel geöffnet) bzw. kopiert sie. **⋯** an jeder Karte: nur kopieren, teilen, bearbeiten, löschen. Ein Klick daneben oder Esc schließt die Liste. Dateien hineinziehen, mit Strg+V einfügen oder über **+** wählen. Mit den Pfeiltasten wechselst du die Karte, Enter fügt ein, Entf löscht. Der Knopf oben rechts öffnet das Hauptfenster mit Senden, Suche, Geräten, Verbinden und Einstellungen. (Unter Linux erscheint die Liste als kleines App-Fenster.)
- **Rechtsklick** öffnet das Menü: Liste oder Hauptfenster öffnen, Zwischenablage/Dateien senden, die letzten 10 Inhalte kopieren bzw. herunterladen, automatisches Senden/Empfangen umschalten. Alles Weitere steht in den *Einstellungen*; Änderungen dort gelten sofort.
- **Anzeige in der Taskleiste (Windows 11):** Links neben den Systemsymbolen steht der neueste Inhalt, von welchem Gerät er kommt und ob gerade gesendet oder empfangen wurde. Klick öffnet die hop-Liste, Mittelklick kopiert den Text erneut (bzw. lädt die Datei), Rechtsklick öffnet das Menü, daraufgezogene Dateien werden gesendet. Bei Vollbild, ausgeblendeter Taskleiste oder zu wenig Platz verschwindet sie von selbst. Nur auf dem Hauptmonitor; abschaltbar in den Einstellungen unter *Anzeige*.
- **Popup:** Wird etwas in die Zwischenablage übernommen, erscheint unter Windows ein kleines, lautloses hop-Popup unten rechts (eigenes Fenster, keine PowerShell, stiehlt keinen Fokus). Ein Klick öffnet die hop-Liste. Solange die Anzeige in der Taskleiste zu sehen ist, entfällt es. Abschaltbar in den Einstellungen. Linux nutzt die Desktop-Benachrichtigungen.

### Kommandozeile

```text
echo hallo | hop                    Text aus einer Pipe senden
hop copy                            aktuelle Zwischenablage senden      (kurz: hop c)
hop paste                           neuesten Inhalt holen               (Text -> Ausgabe, Datei -> aktueller Ordner)
hop send bericht.pdf fotos.zip      Dateien senden
hop send -t "Hallo"                 Text senden
hop send big.iso --ttl 1h           mit eigener Lebensdauer
hop list                            Inhalte anzeigen
hop get 3 --clip                    Text Nr. 3 in die Zwischenablage legen
hop rm 2  |  hop rm --all           löschen
hop devices                         verbundene Geräte
hop open [--dock]                   Hauptfenster (bzw. hop-Liste) öffnen
hop watch                           Zwischenablage ohne Tray synchronisieren
hop setup  |  hop pair LINK         einrichten
hop update                          auf neue Version aktualisieren
```

Unter Windows funktioniert `hop` im Terminal direkt als Kommandozeile (über `hop.com`); `hop.exe` ist die Tray-App.

### Android
- **Teilen → „An hop senden“** aus jeder App (Fotos, Dateien, Links, Text).
- Text markieren → **„An hop senden“** im Auswahlmenü.
- **Schnelleinstellungs-Kachel** „Zwischenablage senden“ hinzufügen.
- In der Liste: Bilder und Videos mit Vorschau, Antippen öffnet Bild bzw. Player (Audio und Video werden gestreamt). Links sind anklickbar und haben eine Mini-Vorschau. Symbole für Kopieren/Herunterladen, Teilen (mit App oder öffentlicher Link), Bearbeiten und Löschen.
- *Einstellungen → Im Hintergrund verbunden bleiben*: empfangener Text landet sofort in der Zwischenablage des Handys; die Benachrichtigung hat einen Knopf „Zwischenablage senden“.

> Android erlaubt Apps seit Version 10 nicht, die Zwischenablage im Hintergrund **mitzulesen**. Deshalb sendet das Handy nicht automatisch, sondern per Kachel, Benachrichtigung, Teilen oder Knopf in der App. **Empfangen** klappt automatisch.

---

## Fenster, Einstellungen & Teilen

- Unter Windows sind Liste, Hauptfenster und Einstellungen eigene Fenster im Windows-11-Design (über WebView2). Fehlt WebView2, und unter Linux, öffnet hop Edge/Chrome im App-Modus. Das Fenster zählt als dasselbe Gerät wie der Tray-Client. Für das neue Aussehen müssen **Server und Windows-App** aktuell sein.
- **Bilder** werden direkt als Vorschau angezeigt; ein Klick (bzw. Tippen in der Android-App) öffnet sie groß – ohne Download. **Videos und Musik** spielen direkt im Fenster bzw. in der App.
- **Link-Vorschau:** Der Server holt für Links Titel und Vorschaubild (YouTube, Twitch, Vimeo und alle Seiten mit OpenGraph-Angaben). Dabei ruft nur der Server die Seite auf, und nur öffentliche Adressen – nie Adressen im eigenen Netz.
- **Mögliche Passwörter verdecken:** Texte, die wie Passwörter, Schlüssel oder Tokens aussehen (z. B. `Tr0ub4dor&3`, `ghp_…`, UUIDs), erscheinen als `••••` mit *anzeigen*-Knopf – im Browser, in der Android-App, im Tray-Menü und in Popups. Abschaltbar in den jeweiligen Einstellungen.
- **Senden per Strg+C oder per Tastenkürzel (Windows):** In den Einstellungen wählst du, ob jeder kopierte Text automatisch an hop geht oder nur auf Kommando. Globale Tastenkürzel (frei wählbar, Standard):
  - **Strg+Alt+C** – kopiert die aktuelle Markierung und sendet sie.
  - **Strg+Alt+V** – holt den neuesten Text in die Zwischenablage (danach normal mit Strg+V einfügen).
  - **Win+Alt+V** – öffnet die hop-Liste; ein Klick auf einen Eintrag fügt ihn direkt ein.
  Zum Ändern ins Feld klicken und die Kombination drücken; ist sie schon von einem anderen Programm belegt, sagt hop das sofort. Unter Linux die Befehle `hop copy` bzw. `hop get --clip` in den Tastatur-Einstellungen des Desktops auf ein Kürzel legen.
- **Einstellungen → Automatisch löschen:** Standard-Lebensdauer für neue Inhalte (Minuten, Stunden, Tage oder *nie*). Gilt für alle deine Geräte. Beim Senden lässt sich die Dauer einzeln wählen, bei vorhandenen Inhalten per Klick auf *„noch … Std.“*.
- **Teilen:** erzeugt einen öffentlichen Link `https://dein-server/s/…` mit einer schlichten Seite für Personen ohne hop (Bilder, Videos und Musik mit Vorschau bzw. Player). *Link deaktivieren* macht ihn sofort ungültig.

## Schlüssel anzeigen

In den *Einstellungen* der Tray-App steht unter *Verbindung* der eigene Schlüssel, verdeckt. Daneben: anzeigen (für 20 Sekunden) und kopieren, darunter *Kopplungs-Link kopieren* (zum Einrichten weiterer Geräte). Kopierte Schlüssel werden nie automatisch in die geteilte Zwischenablage gesendet.

## Updates

Alle Clients prüfen automatisch (beim Start und alle 12 Stunden) auf neue Versionen in den GitHub Releases und bieten das Update an:

- **Windows / Linux:** Benachrichtigung und Menüpunkt *„Update installieren“* im Tray. Der Download wird per SHA-256 geprüft, danach startet hop neu. Die installierte Windows-Version aktualisiert sich über den Installer, die portable Version und Linux tauschen die Programmdatei aus. Auf der Kommandozeile: `hop update`, nur prüfen mit `--check`. Abschalten in den Einstellungen unter *Start und Updates*.
- **Android:** Dialog *„Update auf vX“* beim Öffnen der App (bzw. Benachrichtigung bei aktivem Hintergrund-Sync); die App lädt die APK und startet die Installation. Beim ersten Mal fragt Android nach der Erlaubnis „Installation aus dieser Quelle zulassen“.
- **Server:** Install-Skript erneut ausführen bzw. `docker compose pull && docker compose up -d`.

## Nutzerverwaltung

Jeder Nutzer hat einen **Schlüssel** (eine zufällige UUID) – er ist Benutzername und Passwort zugleich. Alle Geräte mit demselben Schlüssel teilen sich eine Ablage. Der Server speichert nur einen Hash des Schlüssels.

Admins verwalten Nutzer in der Weboberfläche (Reiter *Nutzer*) oder auf dem Server:

```bash
sudo hop-admin add Anna            # neuer Nutzer, zeigt den Schlüssel
sudo hop-admin add Ben --admin     # neuer Admin
sudo hop-admin list
sudo hop-admin reset Anna          # neuer Schlüssel, alter wird sofort ungültig
sudo hop-admin admin Anna on|off
sudo hop-admin remove Anna         # löscht Nutzer samt Inhalten
```

Schlüssel verloren oder ein Gerät verloren? `reset` erzeugt einen neuen Schlüssel – alle Geräte dieses Nutzers werden sofort getrennt.

---

## Konfiguration des Servers

`/etc/hop/server.env` (danach `sudo systemctl restart hop`):

| Variable | Standard | Bedeutung |
|---|---|---|
| `HOP_LISTEN` | `:7420` | Adresse/Port (mit `--domain`: `127.0.0.1:7420` hinter Caddy) |
| `HOP_PUBLIC_URL` | – | Öffentliche Adresse für QR-Codes, z. B. `https://clip.example.com` |
| `HOP_TTL` | `24h` | Standard-Lebensdauer eines Inhalts |
| `HOP_MAX_TTL` | `0` | Längste wählbare Lebensdauer; `0` = unbegrenzt („nie löschen“ wählbar) |
| `HOP_MAX_FILE_MB` | `500` | Maximale Dateigröße |
| `HOP_MAX_ITEMS` | `300` | Maximale Anzahl Inhalte pro Nutzer (älteste fliegen raus) |
| `HOP_MAX_USER_MB` | 10 × `HOP_MAX_FILE_MB` | Speicherplatz pro Nutzer; `0` = unbegrenzt. Ist er voll, werden neue Dateien abgelehnt (Texte gehen immer) |
| `HOP_MIN_FREE_MB` | `1024` | So viel bleibt auf der Platte frei – vorher werden Dateien abgelehnt; `0` = nicht prüfen |
| `HOP_TRUSTED_PROXIES` | – | Weitere Reverse-Proxys mit öffentlicher Adresse (Adressen/Netze, mit Komma getrennt) |
| `HOP_DATA` | `/var/lib/hop` | Datenverzeichnis |

Alte `WURMLOCH_*`-Variablen werden weiterhin gelesen. Logs: `journalctl -u hop -f` · Deinstallieren: `curl -fsSL …/install-server.sh | sudo bash -s -- --uninstall`

Eigener Reverse-Proxy (nginx, Traefik …): auf `127.0.0.1:7420` weiterleiten, WebSockets für `/api/v1/ws` erlauben, Upload-Limit hochsetzen (nginx: `client_max_body_size 500m;`) und `HOP_PUBLIC_URL` setzen. Der Proxy muss `X-Forwarded-For` mitschicken (nginx: `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`), damit die Sperre nach Fehlversuchen nur den Verursacher trifft. Proxys mit privater Adresse und Cloudflare (Proxy oder Tunnel) werden automatisch erkannt.

> **Cloudflare:** In den Tarifen Free und Pro nimmt Cloudflare höchstens 100 MB pro Upload an, unabhängig von `HOP_MAX_FILE_MB`.

---

## Umstieg von Wurmloch

hop ist Wurmloch unter neuem Namen. Alle Schlüssel bleiben gültig, Inhalte bleiben erhalten.

- **Clients (Windows, Linux, Android):** Wurmloch-Versionen bis v0.3 finden das Update auf hop nur bis einschließlich [v0.4.0](https://github.com/syncip/hop/releases/tag/v0.4.0). Wer später umsteigt, installiert hop einmal von Hand (Installer, Skript oder APK von oben) – Einstellungen und Schlüssel werden übernommen. Windows übernimmt Konfiguration, Autostart, Startmenü und „Senden an“; der Befehl `wurmloch` bleibt unter Linux als Verweis auf `hop` erhalten. Die Android-App wird einfach aktualisiert (gleiche App, neuer Name).
- **Server mit Install-Skript:** das neue Install-Skript (siehe oben) einmal ausführen. Es verschiebt `/var/lib/wurmloch` nach `/var/lib/hop`, übernimmt `/etc/wurmloch/server.env` (als `HOP_*`), die Caddy-Konfiguration und richtet den Dienst `hop` ein.
- **Server mit Docker:** die neue `docker-compose.yml` herunterladen und `docker compose up -d --remove-orphans` ausführen. Das Daten-Volume heißt weiterhin `wurmloch-data`, Einträge mit `WURMLOCH_*` in der `.env` gelten weiter.

## Sicherheit

- Über das Internet **immer HTTPS** verwenden (`--domain`), sonst gehen Schlüssel und Inhalte im Klartext über die Leitung.
- Inhalte liegen unverschlüsselt auf dem Server (nur für den jeweiligen Nutzer abrufbar) und werden nach Ablauf gelöscht.
- Download-Links von Dateien sind signiert und nur bis zum Ablauf des Inhalts gültig; sie enthalten nicht den Schlüssel.
- Öffentliche Links (`/s/…`) bestehen aus 128 Bit Zufall, werden nicht von Suchmaschinen indexiert und funktionieren nur, solange der Inhalt geteilt ist und existiert.
- Link-Vorschauen ruft der Server nur für angemeldete Nutzer und nur für öffentliche Adressen ab (keine Anfragen ins lokale Netz).
- Nach 20 falschen Schlüsseln (bzw. ungültigen öffentlichen Links) pro Minute wird eine IP-Adresse vorübergehend gesperrt.

## Selbst bauen

```bash
go build ./cmd/hop-server        # Server (Go 1.26+, keine C-Abhängigkeiten)
go build ./cmd/hop               # Desktop-Client
cd android && ./gradlew assembleRelease
```

Ein Release entsteht automatisch, sobald ein Tag `v*` gepusht wird (`.github/workflows/release.yml`).

## Lizenz

MIT
