#!/usr/bin/env bash
# hop-Client für Linux installieren oder aktualisieren (Debian / Ubuntu und andere).
#
#   curl -fsSL https://raw.githubusercontent.com/syncip/hop/main/scripts/install-client.sh | bash
#   curl -fsSL .../install-client.sh | bash -s -- --pair "hop://pair?server=...&key=..."
#
# Optionen:
#   --pair LINK       Direkt mit einem Kopplungs-Link einrichten
#   --system          Nach /usr/local/bin statt ~/.local/bin installieren (braucht sudo)
#   --service         Zwischenablage per systemd-User-Dienst synchronisieren (ohne Tray, z.B. Server/Headless)
#   --no-autostart    Tray-App nicht automatisch beim Anmelden starten
#   --version vX.Y.Z  Bestimmte Version installieren
#   --uninstall       Client entfernen (Konfiguration bleibt in ~/.config/hop)
set -euo pipefail

REPO="syncip/hop"
VERSION="${HOP_VERSION:-${WURMLOCH_VERSION:-latest}}"
PAIR=""
SYSTEM=0
SERVICE=0
AUTOSTART=1
UNINSTALL=0

c_ok=$'\e[32m'; c_err=$'\e[31m'; c_b=$'\e[1m'; c_0=$'\e[0m'
info() { echo "${c_b}==>${c_0} $*"; }
die()  { echo "${c_err}Fehler:${c_0} $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --pair) PAIR="${2:-}"; shift 2 ;;
    --system) SYSTEM=1; shift ;;
    --service) SERVICE=1; shift ;;
    --no-autostart) AUTOSTART=0; shift ;;
    --version) VERSION="${2:-}"; shift 2 ;;
    --uninstall) UNINSTALL=1; shift ;;
    *) die "Unbekannte Option: $1" ;;
  esac
done

[ "$(id -u)" -eq 0 ] && [ "$SYSTEM" = 0 ] && die "Bitte als normaler Nutzer ausführen (nicht mit sudo) – oder --system verwenden."

SUDO=""
[ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null && SUDO="sudo"
if [ "$SYSTEM" = 1 ]; then BINDIR=/usr/local/bin; else BINDIR="$HOME/.local/bin"; fi
APPS="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
ICONS="${XDG_DATA_HOME:-$HOME/.local/share}/icons/hicolor/256x256/apps"
UNITDIR="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"

if [ "$UNINSTALL" = 1 ]; then
  for n in hop wurmloch; do
    systemctl --user disable --now $n.service 2>/dev/null || true
    pkill -x $n 2>/dev/null || true
    rm -f "$HOME/.local/bin/$n" "$APPS/$n.desktop" "$ICONS/$n.png" "$UNITDIR/$n.service" \
          "${XDG_CONFIG_HOME:-$HOME/.config}/autostart/$n.desktop"
    [ -e /usr/local/bin/$n ] && $SUDO rm -f /usr/local/bin/$n
  done
  echo "${c_ok}Entfernt.${c_0}"
  exit 0
fi

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  armv7l|armv7|armhf) ARCH=armv7 ;;
  *) die "Nicht unterstützte Architektur: $(uname -m)" ;;
esac

if [ "$VERSION" = "latest" ]; then
  BASE="https://github.com/$REPO/releases/latest/download"
else
  BASE="https://github.com/$REPO/releases/download/$VERSION"
fi

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
info "Lade hop ($ARCH) …"
curl -fsSL "$BASE/hop_linux_${ARCH}.tar.gz" -o "$TMP/c.tgz" || die "Download fehlgeschlagen."
tar -xzf "$TMP/c.tgz" -C "$TMP"

WAS_RUNNING=0
pkill -x hop 2>/dev/null && WAS_RUNNING=1
pkill -x wurmloch 2>/dev/null && WAS_RUNNING=1
if [ "$SYSTEM" = 1 ]; then
  $SUDO install -m 0755 "$TMP/hop" "$BINDIR/hop"
else
  mkdir -p "$BINDIR"
  install -m 0755 "$TMP/hop" "$BINDIR/hop"
fi
WL="$BINDIR/hop"

# Umstieg vom früheren Namen „Wurmloch“: alter Befehl zeigt auf hop, alte Einträge weg.
# (Konfiguration aus ~/.config/wurmloch übernimmt hop beim ersten Start selbst.)
for d in "$HOME/.local/bin" /usr/local/bin; do
  if [ -f "$d/wurmloch" ] && [ ! -L "$d/wurmloch" ]; then
    if [ "$d" = /usr/local/bin ]; then $SUDO ln -sf hop "$d/wurmloch" 2>/dev/null || true; else ln -sf hop "$d/wurmloch"; fi
  fi
done
rm -f "$APPS/wurmloch.desktop" "$ICONS/wurmloch.png"
if [ -f "${XDG_CONFIG_HOME:-$HOME/.config}/autostart/wurmloch.desktop" ]; then
  rm -f "${XDG_CONFIG_HOME:-$HOME/.config}/autostart/wurmloch.desktop"
  AUTOSTART=1
fi
if [ -f "$UNITDIR/wurmloch.service" ]; then
  systemctl --user disable --now wurmloch.service 2>/dev/null || true
  rm -f "$UNITDIR/wurmloch.service"
  SERVICE=1
fi
info "Installiert: $("$WL" version) nach $WL"

# Clipboard backends (xclip for X11, wl-clipboard for Wayland) + notifications + file dialog
NEED=()
command -v xclip >/dev/null || NEED+=(xclip)
command -v wl-copy >/dev/null || NEED+=(wl-clipboard)
command -v notify-send >/dev/null || NEED+=(libnotify-bin)
if [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
  command -v zenity >/dev/null || command -v kdialog >/dev/null || NEED+=(zenity)
fi
if [ ${#NEED[@]} -gt 0 ] && command -v apt-get >/dev/null; then
  info "Installiere Hilfsprogramme: ${NEED[*]} (sudo) …"
  $SUDO apt-get install -y -qq "${NEED[@]}" >/dev/null || echo "Hinweis: Bitte manuell installieren: ${NEED[*]}"
fi

# Desktop integration
mkdir -p "$APPS" "$ICONS"
cp "$TMP/hop.png" "$ICONS/hop.png" 2>/dev/null || true
cat > "$APPS/hop.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=hop
GenericName=Geteilte Zwischenablage
Comment=Zwischenablage und Dateien mit all deinen Geräten teilen
Exec=$WL tray
Icon=hop
Terminal=false
Categories=Utility;Network;
Keywords=clipboard;zwischenablage;share;
EOF

case ":$PATH:" in
  *":$BINDIR:"*) ;;
  *) echo "Hinweis: $BINDIR ist nicht im PATH. Ergänze z.B. in ~/.bashrc:  export PATH=\"$BINDIR:\$PATH\"" ;;
esac

if [ -n "$PAIR" ]; then
  "$WL" pair "$PAIR"
fi

if [ "$SERVICE" = 1 ]; then
  mkdir -p "$UNITDIR"
  cat > "$UNITDIR/hop.service" <<EOF
[Unit]
Description=hop – Zwischenablage synchronisieren
After=graphical-session.target network-online.target

[Service]
ExecStart=$WL watch
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
EOF
  systemctl --user daemon-reload
  systemctl --user enable --now hop.service
  info "User-Dienst aktiv: systemctl --user status hop"
elif [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
  [ "$AUTOSTART" = 1 ] && "$WL" autostart on >/dev/null
  if [ "$WAS_RUNNING" = 1 ] || [ -n "$PAIR" ] || [ "$AUTOSTART" = 1 ]; then
    nohup "$WL" tray >/dev/null 2>&1 &
    info "Tray-App gestartet."
  fi
fi

echo
echo "${c_ok}${c_b}hop ist installiert.${c_0}"
if ! "$WL" status >/dev/null 2>&1; then
  echo "  Einrichten:  hop setup        (oder: hop pair \"hop://pair?...\")"
  echo "               Den Kopplungs-Link findest du in der Weboberfläche unter „Gerät verbinden“."
fi
echo "  Senden:      hop send datei.pdf   |   echo Text | hop   |   hop copy (Zwischenablage)"
echo "  Holen:       hop paste   |   hop list   |   hop paste NR"
echo "  Hinweis GNOME: Für das Tray-Symbol wird die Erweiterung „AppIndicator“ benötigt (unter Ubuntu vorinstalliert)."
