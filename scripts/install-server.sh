#!/usr/bin/env bash
# hop-server installieren oder aktualisieren (Debian / Ubuntu, systemd).
#
#   curl -fsSL https://raw.githubusercontent.com/syncip/hop/main/scripts/install-server.sh | sudo bash
#   curl -fsSL .../install-server.sh | sudo bash -s -- --domain clip.example.com
#
# Optionen:
#   --domain NAME     HTTPS mit automatischem Let's-Encrypt-Zertifikat über Caddy einrichten
#   --port PORT       Port des Servers (Standard 7420)
#   --public-url URL  Öffentliche Adresse, falls ein eigener Reverse-Proxy genutzt wird
#   --version vX.Y.Z  Bestimmte Version statt der neuesten installieren
#   --uninstall       Server entfernen (Daten in /var/lib/hop bleiben erhalten)
set -euo pipefail

REPO="syncip/hop"
PORT="7420"
DOMAIN=""
PUBLIC_URL=""
VERSION="${HOP_VERSION:-${WURMLOCH_VERSION:-latest}}"
UNINSTALL=0

BIN=/usr/local/bin/hop-server
ETC=/etc/hop
DATA=/var/lib/hop
UNIT=/etc/systemd/system/hop.service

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
  info "Entferne hop-server …"
  systemctl disable --now hop 2>/dev/null || true
  rm -f "$UNIT" "$BIN" /usr/local/bin/hop-admin
  systemctl daemon-reload
  if [ -f /etc/caddy/hop.caddy ]; then
    rm -f /etc/caddy/hop.caddy
    sed -i '\|import /etc/caddy/hop.caddy|d' /etc/caddy/Caddyfile 2>/dev/null || true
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
  URL="https://github.com/$REPO/releases/latest/download/hop-server_linux_${ARCH}.tar.gz"
else
  URL="https://github.com/$REPO/releases/download/${VERSION}/hop-server_linux_${ARCH}.tar.gz"
fi

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
info "Lade $URL"
curl -fsSL "$URL" -o "$TMP/s.tgz" || die "Download fehlgeschlagen."
tar -xzf "$TMP/s.tgz" -C "$TMP"
install -m 0755 "$TMP/hop-server" "$BIN"
info "Installiert: $($BIN version)"

# --- Umstieg vom früheren Namen „Wurmloch“: Dienst, Daten, Konfiguration übernehmen ---
if [ -f /etc/systemd/system/wurmloch.service ] || [ -d /var/lib/wurmloch ]; then
  info "Übernehme bestehende Wurmloch-Installation (Schlüssel und Inhalte bleiben erhalten) …"
  systemctl disable --now wurmloch 2>/dev/null || true
  if [ -d /var/lib/wurmloch ] && [ ! -e "$DATA/state.json" ]; then
    rmdir "$DATA" 2>/dev/null || true
    mv /var/lib/wurmloch "$DATA"
  fi
  if [ -f /etc/wurmloch/server.env ] && [ ! -f "$ETC/server.env" ]; then
    install -d -m 0755 "$ETC"
    sed -e 's/^WURMLOCH_/HOP_/' -e 's|/var/lib/wurmloch|/var/lib/hop|g' -e 's/Wurmloch/hop/g; s/restart wurmloch/restart hop/g' \
      /etc/wurmloch/server.env > "$ETC/server.env"
    chmod 0644 "$ETC/server.env"
    mv /etc/wurmloch "/etc/wurmloch.bak-$(date +%Y%m%d)"
  fi
  if [ -f /etc/caddy/wurmloch.caddy ]; then
    mv /etc/caddy/wurmloch.caddy /etc/caddy/hop.caddy
    sed -i 's|import /etc/caddy/wurmloch.caddy|import /etc/caddy/hop.caddy|' /etc/caddy/Caddyfile 2>/dev/null || true
    CADDY_MIGRATED=1
  fi
  rm -f /etc/systemd/system/wurmloch.service /usr/local/bin/wurmloch-server /usr/local/bin/wurmloch-admin
  MIGRATED=1
fi

# --- service user & directories ---
if ! id hop >/dev/null 2>&1; then
  useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin hop
fi
install -d -m 0750 -o hop -g hop "$DATA"
[ "${MIGRATED:-0}" = 1 ] && chown -R hop:hop "$DATA"
if [ "${MIGRATED:-0}" = 1 ] && id wurmloch >/dev/null 2>&1; then userdel wurmloch 2>/dev/null || true; fi
install -d -m 0755 "$ETC"

FRESH=0
if [ ! -f "$ETC/server.env" ]; then
  FRESH=1
  LISTEN=":$PORT"
  [ -n "$DOMAIN" ] && LISTEN="127.0.0.1:$PORT"
  [ -n "$DOMAIN" ] && PUBLIC_URL="https://$DOMAIN"
  cat > "$ETC/server.env" <<EOF
# hop-server – nach Änderungen: sudo systemctl restart hop
HOP_LISTEN=$LISTEN
HOP_DATA=$DATA
# Öffentliche Adresse (für QR-Codes/Kopplungs-Links). Leer = aus der Anfrage ableiten.
HOP_PUBLIC_URL=$PUBLIC_URL
# Wie lange Inhalte in hop bleiben (Standard) und maximal bleiben dürfen.
HOP_TTL=24h
# 0 = unbegrenzt („nie löschen“ wählbar), z.B. 168h = höchstens 7 Tage.
HOP_MAX_TTL=0
# Maximale Dateigröße in MB und maximale Anzahl Inhalte pro Nutzer.
HOP_MAX_FILE_MB=500
HOP_MAX_ITEMS=300
EOF
  chmod 0644 "$ETC/server.env"
else
  info "Behalte bestehende Konfiguration $ETC/server.env"
  if [ -n "$DOMAIN" ]; then
    sed -i "s|^HOP_LISTEN=.*|HOP_LISTEN=127.0.0.1:$PORT|; s|^HOP_PUBLIC_URL=.*|HOP_PUBLIC_URL=https://$DOMAIN|" "$ETC/server.env"
  fi
fi

cat > "$UNIT" <<EOF
[Unit]
Description=hop – geteilte Zwischenablage
After=network-online.target
Wants=network-online.target

[Service]
User=hop
Group=hop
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
cat > /usr/local/bin/hop-admin <<'EOF'
#!/bin/sh
# Nutzerverwaltung des hop-servers, z.B.: sudo hop-admin add Anna
set -e
[ "$(id -u)" -eq 0 ] || exec sudo "$0" "$@"
[ $# -gt 0 ] || set -- list
exec runuser -u hop -- env HOP_ENV_FILE=/etc/hop/server.env /usr/local/bin/hop-server user "$@"
EOF
chmod 0755 /usr/local/bin/hop-admin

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
  cat > /etc/caddy/hop.caddy <<EOF
$DOMAIN {
	encode zstd gzip
	reverse_proxy 127.0.0.1:$PORT
}
EOF
  CF=/etc/caddy/Caddyfile
  if [ ! -f "$CF" ] || grep -qE '^:80[[:space:]]*\{' "$CF"; then
    # stock Caddyfile (default page on :80) -> replace
    [ -f "$CF" ] && cp "$CF" "$CF.bak-hop"
    echo "import /etc/caddy/hop.caddy" > "$CF"
  elif ! grep -q "import /etc/caddy/hop.caddy" "$CF"; then
    echo "import /etc/caddy/hop.caddy" >> "$CF"
  fi
  systemctl enable --now caddy >/dev/null 2>&1 || true
  systemctl reload caddy || systemctl restart caddy
fi

# --- first admin user (created before the first start, so the key can be shown here) ---
KEY=""
if [ "$FRESH" = 1 ] && [ ! -s "$DATA/state.json" ]; then
  KEY=$(hop-admin add Admin --admin | awk '/Schlüssel:/ {print $2}')
fi

systemctl daemon-reload
systemctl enable hop >/dev/null 2>&1
systemctl restart hop
[ "${CADDY_MIGRATED:-0}" = 1 ] && { systemctl reload caddy 2>/dev/null || systemctl restart caddy || true; }
sleep 1
systemctl is-active --quiet hop || { journalctl -u hop -n 20 --no-pager; die "Dienst startet nicht."; }

source "$ETC/server.env"
if [ -n "${HOP_PUBLIC_URL:-}" ]; then
  ADDR="$HOP_PUBLIC_URL"
else
  IP=$(hostname -I 2>/dev/null | awk '{print $1}')
  ADDR="http://${IP:-SERVER-IP}:${HOP_LISTEN##*:}"
fi

echo
echo "${c_ok}${c_b}hop läuft.${c_0}"
echo "  Weboberfläche:   $ADDR"
if [ -n "$KEY" ]; then
  echo "  Admin-Schlüssel: ${c_b}$KEY${c_0}   (gut aufbewahren – wird nicht erneut angezeigt)"
  echo "  Direkt-Link:     $ADDR/#key=$KEY"
fi
echo
echo "  Nutzer verwalten: sudo hop-admin add NAME | list | reset NAME | remove NAME"
echo "  Konfiguration:    $ETC/server.env   (danach: sudo systemctl restart hop)"
echo "  Logs:             journalctl -u hop -f"
if [ -z "$DOMAIN" ] && [ -z "${HOP_PUBLIC_URL:-}" ]; then
  echo
  warn "Ohne --domain läuft hop unverschlüsselt (HTTP). Für den Zugriff über das Internet"
  warn "unbedingt HTTPS nutzen: Skript erneut mit --domain clip.example.com ausführen."
fi
if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q "Status: active"; then
  if [ -n "$DOMAIN" ]; then
    echo "  Firewall (ufw):   sudo ufw allow 80,443/tcp"
  else
    echo "  Firewall (ufw):   sudo ufw allow ${HOP_LISTEN##*:}/tcp"
  fi
fi
