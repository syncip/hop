<p align="center"><img src="packaging/icons/wurmloch-256.png" width="96" alt=""></p>

<h1 align="center">Wurmloch</h1>

<p align="center"><b>Eine Zwischenablage für alle deine Geräte</b> – Windows, Linux, Android und Browser.<br>
Kopiere etwas am PC und füge es am Handy ein. Wirf Dateien ins Wurmloch und hol sie woanders wieder raus.<br>
Selbst gehostet auf deinem eigenen Server, ohne Nutzerkonten – ein Schlüssel genügt.</p>

---

## Was kann Wurmloch?

- **Geteilte Zwischenablage** – kopierter Text landet automatisch auf allen deinen Geräten (abschaltbar).
- **Dateien kurzzeitig ablegen** – Inhalte verschwinden nach 24 Stunden (einstellbar pro Nutzer und pro Inhalt: Minuten, Stunden, Tage oder nie).
- **Überblick** – welche Geräte verbunden sind (live online/offline) und was gerade im Wurmloch liegt.
- **Einfache Nutzerverwaltung** – jeder Nutzer hat einen eigenen Schlüssel (UUID) und ein eigenes Wurmloch. Kein Konto, kein Passwort.
- **Öffentliche Links** – einzelne Texte oder Dateien per Link an Leute ohne Wurmloch weitergeben (jederzeit widerrufbar, endet mit dem Inhalt).
- **Suchen & filtern** – nach Text, Dateiname oder Gerät; nur Texte, Dateien, Bilder oder geteilte Inhalte.
- **Koppeln per QR-Code** – Handy-App scannt den Code aus der Weboberfläche, fertig.
- **Passwort-Manager-sicher** – Inhalte, die KeePass, Bitwarden, KeePassXC & Co. als vertraulich markieren, werden nie automatisch gesendet.
- **magic-wormhole-Gefühl auf der Kommandozeile** – `wurmloch send datei.zip` hier, `wurmloch get` dort.

| Plattform | Was du bekommst |
|---|---|
| **Server** (Ubuntu/Debian) | Ein einziges Programm + Weboberfläche, systemd-Dienst, optional automatisches HTTPS (Caddy) |
| **Windows** | Tray-App mit Auto-Sync, „Senden an → Wurmloch“, Kommandozeile – als Installer **oder portabel** |
| **Linux** (Debian/Ubuntu) | Tray-App (X11/Wayland), Kommandozeile, Hintergrund-Dienst für Headless-Systeme |
| **Android** | App mit Teilen-Ziel, Schnelleinstellungs-Kachel, QR-Kopplung, optionaler Hintergrund-Sync |
| **Browser** | Vollständige Weboberfläche (Drag & Drop, Strg+V für Dateien/Bilder, Nutzerverwaltung) |

---

## Installation

### 1. Server (Ubuntu / Debian)

Mit eigener Domain und automatischem HTTPS (empfohlen, Port 80 und 443 müssen erreichbar sein):

```bash
curl -fsSL https://raw.githubusercontent.com/syncip/wurmloch/main/scripts/install-server.sh | sudo bash -s -- --domain clip.example.com
```

Nur im Heimnetz / hinter eigenem Reverse-Proxy (HTTP auf Port 7420):

```bash
curl -fsSL https://raw.githubusercontent.com/syncip/wurmloch/main/scripts/install-server.sh | sudo bash
```

Am Ende zeigt das Skript die Adresse der Weboberfläche und den **Admin-Schlüssel** an.
Dasselbe Kommando aktualisiert später auf die neueste Version (Konfiguration und Daten bleiben erhalten).

### 1b. Server per Docker Compose (Alternative)

Image: `ghcr.io/syncip/wurmloch` (amd64, arm64, armv7).

```bash
mkdir wurmloch && cd wurmloch
curl -fsSLO https://raw.githubusercontent.com/syncip/wurmloch/main/docker-compose.yml
docker compose up -d                                   # HTTP auf Port 7420
docker compose logs wurmloch | grep Schlüssel          # Admin-Schlüssel des ersten Starts
```

Mit automatischem HTTPS (Caddy, Ports 80/443 müssen erreichbar sein):

```bash
printf 'WURMLOCH_DOMAIN=clip.example.com\nWURMLOCH_PUBLIC_URL=https://clip.example.com\n' > .env
docker compose --profile https up -d
```

Nutzer verwalten: `docker compose exec wurmloch wurmloch-server user add Anna` (ebenso `list`, `reset`, `remove`).
Aktualisieren: `docker compose pull && docker compose up -d`. Alle Daten liegen im Volume `wurmloch-data`.

> **Warum überhaupt ein Server?** Deine Geräte stecken meist in verschiedenen Netzen hinter NAT und sind selten gleichzeitig online. Der Server ist der Treffpunkt, der Inhalte bis zu ihrem Ablauf bereithält – ein kleiner VPS oder ein Raspberry Pi reicht.

### 2. Windows

- **Installer:** [`Wurmloch-Setup.exe`](https://github.com/syncip/wurmloch/releases/latest/download/Wurmloch-Setup.exe) – ohne Admin-Rechte, mit Autostart und „Senden an“.
- **Portabel:** [`Wurmloch-portable_windows_amd64.zip`](https://github.com/syncip/wurmloch/releases/latest/download/Wurmloch-portable_windows_amd64.zip) entpacken, `wurmloch.exe` starten. Die Konfiguration liegt dann neben der exe (z. B. auf dem USB-Stick) – praktisch für den Arbeits-PC.
- **Per PowerShell:**

  ```powershell
  irm https://raw.githubusercontent.com/syncip/wurmloch/main/scripts/install-client.ps1 | iex
  ```

Beim ersten Start öffnet sich die Einrichtung: Server-Adresse und Schlüssel eintragen – oder den Kopplungs-Link aus der Weboberfläche einfügen.

### 3. Linux-Client (Debian / Ubuntu)

```bash
curl -fsSL https://raw.githubusercontent.com/syncip/wurmloch/main/scripts/install-client.sh | bash
```

Direkt koppeln: `… | bash -s -- --pair "wurmloch://pair?server=…&key=…"`
Ohne Desktop (Server, SSH): `… | bash -s -- --service` synchronisiert per systemd-User-Dienst.

> GNOME braucht für das Tray-Symbol die Erweiterung *AppIndicator* (unter Ubuntu vorinstalliert, unter Debian: `gnome-shell-extension-appindicator`).

### 4. Android

[`Wurmloch-android.apk`](https://github.com/syncip/wurmloch/releases/latest/download/Wurmloch-android.apk) auf dem Handy herunterladen und installieren (einmalig „Installation aus dieser Quelle zulassen“).
In der App **QR-Code scannen** und den Code aus der Weboberfläche (*Gerät verbinden*) scannen.

---

## Benutzung

### Weboberfläche
Einfach die Server-Adresse im Browser öffnen. Text eingeben oder einfügen, Dateien hineinziehen oder mit **Strg+V** einfügen (auch Screenshots). Unter *Geräte* siehst du, wer online ist, unter *Gerät verbinden* QR-Code und Kopplungs-Link.

### Windows / Linux (Tray)
Das Wurmloch-Symbol im Infobereich zeigt den Verbindungsstatus. Kopierter Text wird automatisch geteilt, empfangener Text landet automatisch in der Zwischenablage. Über das Menü: Weboberfläche öffnen, Zwischenablage/Dateien senden, die letzten 10 Inhalte kopieren bzw. herunterladen, Auto-Sync und Autostart umschalten.

### Kommandozeile

```text
wurmloch send bericht.pdf fotos.zip     Dateien ins Wurmloch legen
wurmloch send -t "Hallo"                 Text senden          (echo hi | wurmloch send -)
wurmloch send                            aktuelle Zwischenablage senden
wurmloch send big.iso --ttl 1h           mit eigener Lebensdauer
wurmloch list                            Inhalte anzeigen
wurmloch get                             neuesten Inhalt holen (Text -> Ausgabe, Datei -> aktueller Ordner)
wurmloch get 3 --clip                    Text Nr. 3 in die Zwischenablage legen
wurmloch rm 2  |  wurmloch rm --all      löschen
wurmloch devices                         verbundene Geräte
wurmloch watch                           Zwischenablage ohne Tray synchronisieren
wurmloch setup  |  wurmloch pair LINK    einrichten
wurmloch update                          auf neue Version aktualisieren
```

Unter Windows heißt das Kommandozeilen-Programm `wurmloch-cli`.

### Android
- **Teilen → „Ins Wurmloch“** aus jeder App (Fotos, Dateien, Links, Text).
- Text markieren → **„Ins Wurmloch“** im Auswahlmenü.
- **Schnelleinstellungs-Kachel** „Zwischenablage senden“ hinzufügen.
- *Einstellungen → Im Hintergrund verbunden bleiben*: empfangener Text landet sofort in der Zwischenablage des Handys; die Benachrichtigung hat einen Knopf „Zwischenablage senden“.

> Android erlaubt Apps seit Version 10 nicht, die Zwischenablage im Hintergrund **mitzulesen**. Deshalb sendet das Handy nicht automatisch, sondern per Kachel, Benachrichtigung, Teilen oder Knopf in der App. **Empfangen** klappt automatisch.

---

## Fenster, Einstellungen & Teilen

- **Wurmloch öffnen** (Tray-Menü oder `wurmloch open`) öffnet ein kompaktes Fenster (440 × 720) unten rechts über der Taskleiste. Es nutzt Edge/Chrome im App-Modus mit eigenem Profil und zählt als dasselbe Gerät wie der Tray-Client.
- **Bilder** werden direkt als Vorschau angezeigt; ein Klick (bzw. Tippen in der Android-App) öffnet sie groß – ohne Download. Herunterladen geht von dort aus.
- **Mögliche Passwörter verdecken:** Texte, die wie Passwörter, Schlüssel oder Tokens aussehen (z. B. `Tr0ub4dor&3`, `ghp_…`, UUIDs), erscheinen als `••••` mit *anzeigen*-Knopf – im Browser, in der Android-App, im Tray-Menü und in Popups. Abschaltbar in den jeweiligen Einstellungen.
- **Senden per Strg+C oder per Tastenkürzel (Windows):** In den Einstellungen wählst du, ob jeder kopierte Text automatisch ins Wurmloch geht oder nur auf Kommando. Globale Tastenkürzel (frei wählbar, Standard):
  - **Strg+Alt+C** – kopiert die aktuelle Markierung und legt sie ins Wurmloch.
  - **Strg+Alt+V** – holt den neuesten Text aus dem Wurmloch in die Zwischenablage (danach normal mit Strg+V einfügen).
  Zum Ändern ins Feld klicken und die Kombination drücken; ist sie schon von einem anderen Programm belegt, sagt Wurmloch das beim Speichern. Unter Linux die Befehle `wurmloch send` bzw. `wurmloch get --clip` in den Tastatur-Einstellungen des Desktops auf ein Kürzel legen.
- **Popup:** Wird Text gesendet oder empfangen und in die Zwischenablage übernommen, zeigt Windows (bzw. der Linux-Desktop) kurz einen lautlosen Hinweis. Abschaltbar im Tray-Menü unter *„Popup bei Zwischenablage-Sync“* oder in den Einstellungen.
- Oben rechts steht, **wie viele Geräte gerade online** sind – ein Klick zeigt die Geräteliste.
- **Einstellungen → Automatisch löschen:** Standard-Lebensdauer für neue Inhalte (Minuten, Stunden, Tage oder *nie*). Gilt für alle deine Geräte. Beim Senden lässt sich die Dauer einzeln wählen, bei vorhandenen Inhalten per Klick auf *„noch … Std.“*.
- **Teilen:** erzeugt einen öffentlichen Link `https://dein-server/s/…` mit einer schlichten Download-Seite für Personen ohne Wurmloch. *Nicht teilen* macht den Link sofort ungültig.

## Schlüssel anzeigen

Im Tray-Menü steht der eigene Schlüssel maskiert (`25dc••••-…-••••d623`). Darunter: *Schlüssel anzeigen* (blendet ihn für 20 Sekunden ein), *Schlüssel kopieren* und *Kopplungs-Link kopieren* (zum Einrichten weiterer Geräte). In den *Einstellungen* gibt es dieselben Knöpfe neben dem Schlüsselfeld. Kopierte Schlüssel werden nie automatisch in die geteilte Zwischenablage gesendet.

## Updates

Alle Clients prüfen automatisch (beim Start und alle 12 Stunden) auf neue Versionen in den GitHub Releases und bieten das Update an:

- **Windows / Linux:** Benachrichtigung und Menüpunkt *„Update installieren“* im Tray. Der Download wird per SHA-256 geprüft, danach startet Wurmloch neu. Die installierte Windows-Version aktualisiert sich über den Installer, die portable Version und Linux tauschen die Programmdatei aus. Auf der Kommandozeile: `wurmloch update` (bzw. `wurmloch-cli update`), nur prüfen mit `--check`. Abschalten im Tray unter *Wurmloch vX → Automatisch nach Updates suchen*.
- **Android:** Dialog *„Update auf vX“* beim Öffnen der App (bzw. Benachrichtigung bei aktivem Hintergrund-Sync); die App lädt die APK und startet die Installation. Beim ersten Mal fragt Android nach der Erlaubnis „Installation aus dieser Quelle zulassen“.
- **Server:** Install-Skript erneut ausführen bzw. `docker compose pull && docker compose up -d`.

## Nutzerverwaltung

Jeder Nutzer hat einen **Schlüssel** (eine zufällige UUID) – er ist Benutzername und Passwort zugleich. Alle Geräte mit demselben Schlüssel teilen sich ein Wurmloch. Der Server speichert nur einen Hash des Schlüssels.

Admins verwalten Nutzer in der Weboberfläche (Reiter *Nutzer*) oder auf dem Server:

```bash
sudo wurmloch-admin add Anna            # neuer Nutzer, zeigt den Schlüssel
sudo wurmloch-admin add Ben --admin     # neuer Admin
sudo wurmloch-admin list
sudo wurmloch-admin reset Anna          # neuer Schlüssel, alter wird sofort ungültig
sudo wurmloch-admin admin Anna on|off
sudo wurmloch-admin remove Anna         # löscht Nutzer samt Inhalten
```

Schlüssel verloren oder ein Gerät verloren? `reset` erzeugt einen neuen Schlüssel – alle Geräte dieses Nutzers werden sofort getrennt.

---

## Konfiguration des Servers

`/etc/wurmloch/server.env` (danach `sudo systemctl restart wurmloch`):

| Variable | Standard | Bedeutung |
|---|---|---|
| `WURMLOCH_LISTEN` | `:7420` | Adresse/Port (mit `--domain`: `127.0.0.1:7420` hinter Caddy) |
| `WURMLOCH_PUBLIC_URL` | – | Öffentliche Adresse für QR-Codes, z. B. `https://clip.example.com` |
| `WURMLOCH_TTL` | `24h` | Standard-Lebensdauer eines Inhalts |
| `WURMLOCH_MAX_TTL` | `0` | Längste wählbare Lebensdauer; `0` = unbegrenzt („nie löschen“ wählbar) |
| `WURMLOCH_MAX_FILE_MB` | `500` | Maximale Dateigröße |
| `WURMLOCH_MAX_ITEMS` | `300` | Maximale Anzahl Inhalte pro Nutzer (älteste fliegen raus) |
| `WURMLOCH_DATA` | `/var/lib/wurmloch` | Datenverzeichnis |

Logs: `journalctl -u wurmloch -f` · Deinstallieren: `curl -fsSL …/install-server.sh | sudo bash -s -- --uninstall`

Eigener Reverse-Proxy (nginx, Traefik …): auf `127.0.0.1:7420` weiterleiten, WebSockets für `/api/v1/ws` erlauben, Upload-Limit hochsetzen (nginx: `client_max_body_size 500m;`) und `WURMLOCH_PUBLIC_URL` setzen.

---

## Sicherheit

- Über das Internet **immer HTTPS** verwenden (`--domain`), sonst gehen Schlüssel und Inhalte im Klartext über die Leitung.
- Inhalte liegen unverschlüsselt auf dem Server (nur für den jeweiligen Nutzer abrufbar) und werden nach Ablauf gelöscht.
- Download-Links von Dateien sind signiert und nur bis zum Ablauf des Inhalts gültig; sie enthalten nicht den Schlüssel.
- Öffentliche Links (`/s/…`) bestehen aus 128 Bit Zufall, werden nicht von Suchmaschinen indexiert und funktionieren nur, solange der Inhalt geteilt ist und existiert.
- Nach 20 falschen Schlüsseln (bzw. ungültigen öffentlichen Links) pro Minute wird eine IP-Adresse vorübergehend gesperrt.

## Selbst bauen

```bash
go build ./cmd/wurmloch-server        # Server (Go 1.26+, keine C-Abhängigkeiten)
go build ./cmd/wurmloch               # Desktop-Client
cd android && ./gradlew assembleRelease
```

Ein Release entsteht automatisch, sobald ein Tag `v*` gepusht wird (`.github/workflows/release.yml`).

## Lizenz

MIT
