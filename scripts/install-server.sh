#!/usr/bin/env bash
# Wurmloch-Server installieren oder aktualisieren (Debian / Ubuntu, systemd).
#
#   curl -fsSL https://raw.githubusercontent.com/syncip/wurmloch/main/scripts/install-server.sh | sudo bash
#   curl -fsSL .../install-server.sh | sudo bash -s -- --domain clip.example.com
#
# Optionen:
#   --domain NAME     HTTPS mit automatischem Let's-Encrypt-Zertifikat über Caddy einrichten
#   --port PORT       Port des Servers (Standard 7420)
#   --public-url URL  Öffentliche Adresse, falls ein eigener Reverse-Proxy genutzt wird
#   --version vX.Y.Z  Bestimmte Version statt der neuesten installieren
#   --uninstall       Server entfernen (Daten in /var/lib/wurmloch bleiben erhalten)
set -euo pipefail

REPO="syncip/wurmloch"
PORT="7420"
DOMAIN=""
PUBLIC_URL=""
VERSION="${WURMLOCH_VERSION:-latest}"
UNINSTALL=0

BIN=/usr/local/bin/wurmloch-server
ETC=/etc/wurmloch
DATA=/var/lib/wurmloch
UNIT=/etc/systemd/system/wurmloch.service

c_ok=$'\e[32m'; c_warn=$'\e[33m'; c_err=$'\e[31m'; c_b=$'\e[1m'; c_0=$'\e[0m'
info() { echo "${c_b}==>${c_0} $*"; }
warn() { echo "${c_warn}Warnung:${c_0} $*" >&2; }
die()  { echo "${c_err}Fehler:${c_0} $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --domain) DOMAIN="${2:-}"; shift 2 ;;
    --port) PORT="${2:-}"; shift 2 ;;
    --public-url) PUBLIC_URL="${2:-}"; shift 2 ;;
    --version) VERSION="${2:-}"; shift 2 ;;
    --uninstall) UNINSTALL=1; shift ;;
    -h|--help) sed -n '2,15p' "$0" 2>/dev/null || true; exit 0 ;;
    *) die "Unbekannte Option: $1" ;;
  esac
done

[ "$(id -u)" -eq 0 ] || die "Bitte mit sudo ausführen."
command -v systemctl >/dev/null || die "systemd wird benötigt."

if [ "$UNINSTALL" = 1 ]; then
  info "Entferne Wurmloch-Server …"
  systemctl disable --now wurmloch 2>/dev/null || true
  rm -f "$UNIT" "$BIN" /usr/local/bin/wurmloch-admin
  systemctl daemon-reload
  if [ -f /etc/caddy/wurmloch.caddy ]; then
    rm -f /etc/caddy/wurmloch.caddy
    sed -i '\|import /etc/caddy/wurmloch.caddy|d' /etc/caddy/Caddyfile 2>/dev/null || true
    systemctl reload caddy 2>/dev/null || true
  fi
  echo "${c_ok}Entfernt.${c_0} Daten und Konfiguration liegen noch in $DATA und $ETC (bei Bedarf manuell löschen)."
  exit 0
fi

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  armv7l|armv7|armhf) ARCH=armv7 ;;
  *) die "Nicht unterstützte Architektur: $(uname -m)" ;;
esac

for t in curl tar; do
  command -v "$t" >/dev/null || { info "Installiere $t …"; apt-get update -qq && apt-get install -y -qq "$t"; }
done

if [ "$VERSION" = "latest" ]; then
  URL="https://github.com/$REPO/releases/latest/download/wurmloch-server_linux_${ARCH}.tar.gz"
else
  URL="https://github.com/$REPO/releases/download/${VERSION}/wurmloch-server_linux_${ARCH}.tar.gz"
fi

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
info "Lade $URL"
curl -fsSL "$URL" -o "$TMP/s.tgz" || die "Download fehlgeschlagen."
tar -xzf "$TMP/s.tgz" -C "$TMP"
install -m 0755 "$TMP/wurmloch-server" "$BIN"
info "Installiert: $($BIN version)"

# --- service user & directories ---
if ! id wurmloch >/dev/null 2>&1; then
  useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin wurmloch
fi
install -d -m 0750 -o wurmloch -g wurmloch "$DATA"
install -d -m 0755 "$ETC"

FRESH=0
if [ ! -f "$ETC/server.env" ]; then
  FRESH=1
  LISTEN=":$PORT"
  [ -n "$DOMAIN" ] && LISTEN="127.0.0.1:$PORT"
  [ -n "$DOMAIN" ] && PUBLIC_URL="https://$DOMAIN"
  cat > "$ETC/server.env" <<EOF
# Wurmloch-Server – nach Änderungen: sudo systemctl restart wurmloch
WURMLOCH_LISTEN=$LISTEN
WURMLOCH_DATA=$DATA
# Öffentliche Adresse (für QR-Codes/Kopplungs-Links). Leer = aus der Anfrage ableiten.
WURMLOCH_PUBLIC_URL=$PUBLIC_URL
# Wie lange Inhalte im Wurmloch bleiben (Standard) und maximal bleiben dürfen.
WURMLOCH_TTL=24h
# 0 = unbegrenzt („nie löschen“ wählbar), z.B. 168h = höchstens 7 Tage.
WURMLOCH_MAX_TTL=0
# Maximale Dateigröße in MB und maximale Anzahl Inhalte pro Nutzer.
WURMLOCH_MAX_FILE_MB=500
WURMLOCH_MAX_ITEMS=300
EOF
  chmod 0644 "$ETC/server.env"
else
  info "Behalte bestehende Konfiguration $ETC/server.env"
  if [ -n "$DOMAIN" ]; then
    sed -i "s|^WURMLOCH_LISTEN=.*|WURMLOCH_LISTEN=127.0.0.1:$PORT|; s|^WURMLOCH_PUBLIC_URL=.*|WURMLOCH_PUBLIC_URL=https://$DOMAIN|" "$ETC/server.env"
  fi
fi

cat > "$UNIT" <<EOF
[Unit]
Description=Wurmloch – geteilte Zwischenablage
After=network-online.target
Wants=network-online.target

[Service]
User=wurmloch
Group=wurmloch
EnvironmentFile=$ETC/server.env
ExecStart=$BIN serve
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
ReadWritePaths=$DATA
UMask=0077

[Install]
WantedBy=multi-user.target
EOF

# Admin helper: runs user management as the service user.
cat > /usr/local/bin/wurmloch-admin <<'EOF'
#!/bin/sh
# Nutzerverwaltung des Wurmloch-Servers, z.B.: sudo wurmloch-admin add Anna
set -e
[ "$(id -u)" -eq 0 ] || exec sudo "$0" "$@"
[ $# -gt 0 ] || set -- list
exec runuser -u wurmloch -- env WURMLOCH_ENV_FILE=/etc/wurmloch/server.env /usr/local/bin/wurmloch-server user "$@"
EOF
chmod 0755 /usr/local/bin/wurmloch-admin

# --- optional HTTPS via Caddy ---
if [ -n "$DOMAIN" ]; then
  if ! command -v caddy >/dev/null; then
    info "Installiere Caddy (Reverse-Proxy mit automatischem HTTPS) …"
    apt-get update -qq
    if ! apt-get install -y -qq caddy; then
      apt-get install -y -qq debian-keyring debian-archive-keyring apt-transport-https gnupg
      curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
      curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' > /etc/apt/sources.list.d/caddy-stable.list
      apt-get update -qq && apt-get install -y -qq caddy
    fi
  fi
  cat > /etc/caddy/wurmloch.caddy <<EOF
$DOMAIN {
	encode zstd gzip
	reverse_proxy 127.0.0.1:$PORT
}
EOF
  CF=/etc/caddy/Caddyfile
  if [ ! -f "$CF" ] || grep -qE '^:80[[:space:]]*\{' "$CF"; then
    # stock Caddyfile (default page on :80) -> replace
    [ -f "$CF" ] && cp "$CF" "$CF.bak-wurmloch"
    echo "import /etc/caddy/wurmloch.caddy" > "$CF"
  elif ! grep -q "import /etc/caddy/wurmloch.caddy" "$CF"; then
    echo "import /etc/caddy/wurmloch.caddy" >> "$CF"
  fi
  systemctl enable --now caddy >/dev/null 2>&1 || true
  systemctl reload caddy || systemctl restart caddy
fi

# --- first admin user (created before the first start, so the key can be shown here) ---
KEY=""
if [ "$FRESH" = 1 ] && [ ! -s "$DATA/state.json" ]; then
  KEY=$(wurmloch-admin add Admin --admin | awk '/Schlüssel:/ {print $2}')
fi

systemctl daemon-reload
systemctl enable wurmloch >/dev/null 2>&1
systemctl restart wurmloch
sleep 1
systemctl is-active --quiet wurmloch || { journalctl -u wurmloch -n 20 --no-pager; die "Dienst startet nicht."; }

source "$ETC/server.env"
if [ -n "${WURMLOCH_PUBLIC_URL:-}" ]; then
  ADDR="$WURMLOCH_PUBLIC_URL"
else
  IP=$(hostname -I 2>/dev/null | awk '{print $1}')
  ADDR="http://${IP:-SERVER-IP}:${WURMLOCH_LISTEN##*:}"
fi

echo
echo "${c_ok}${c_b}Wurmloch läuft.${c_0}"
echo "  Weboberfläche:   $ADDR"
if [ -n "$KEY" ]; then
  echo "  Admin-Schlüssel: ${c_b}$KEY${c_0}   (gut aufbewahren – wird nicht erneut angezeigt)"
  echo "  Direkt-Link:     $ADDR/#key=$KEY"
fi
echo
echo "  Nutzer verwalten: sudo wurmloch-admin add NAME | list | reset NAME | remove NAME"
echo "  Konfiguration:    $ETC/server.env   (danach: sudo systemctl restart wurmloch)"
echo "  Logs:             journalctl -u wurmloch -f"
if [ -z "$DOMAIN" ] && [ -z "${WURMLOCH_PUBLIC_URL:-}" ]; then
  echo
  warn "Ohne --domain läuft Wurmloch unverschlüsselt (HTTP). Für den Zugriff über das Internet"
  warn "unbedingt HTTPS nutzen: Skript erneut mit --domain clip.example.com ausführen."
fi
if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q "Status: active"; then
  if [ -n "$DOMAIN" ]; then
    echo "  Firewall (ufw):   sudo ufw allow 80,443/tcp"
  else
    echo "  Firewall (ufw):   sudo ufw allow ${WURMLOCH_LISTEN##*:}/tcp"
  fi
fi
