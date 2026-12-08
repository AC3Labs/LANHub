#!/usr/bin/env bash
# Installs or updates the LANHub hub on a Linux server without Docker, as a
# systemd service. Run it again at any time to update; your data is kept.
#
#   curl -fsSL https://github.com/AC3Labs/LANHub/releases/latest/download/install-hub.sh | sudo bash
#
# Options (after `sudo bash -s --` when piping):
#   --port N         port the hub listens on (default 8949; kept on updates)
#   --no-media       skip LANHub Media (video previews that need converting)
#   --version vX     install a specific release, e.g. v0.15.0.1
#   --force          allow installing an older version than the one installed
#   --uninstall      remove the services and programs; keeps your data
#   --purge          with --uninstall, also delete the data and the lanhub user
#
# What goes where:
#   /usr/local/bin/lanhub-hub, lanhub-media   the programs
#   /usr/local/bin/lanhub                     admin commands (sudo lanhub ...)
#   /var/lib/lanhub                           database, encryption key, updates
#   /var/lib/lanhub-media                     LANHub Media's key and updates
#   /etc/lanhub/hub.env                       your optional settings (never overwritten)
#   /etc/lanhub/lanhub.env, media.env         written by this script
set -euo pipefail

REPO_URL="https://github.com/AC3Labs/LANHub"
BIN_DIR=/usr/local/bin
DATA_DIR=/var/lib/lanhub
CONF_DIR=/etc/lanhub
UNIT_DIR=/etc/systemd/system
SERVICE_USER=lanhub
MEDIA_USER=lanhub-media   # ffmpeg reads untrusted videos: it gets none of the hub's data
MEDIA_DIR=/var/lib/lanhub-media
MEDIA_PORT=8960

PORT=""
MEDIA=""
VERSION=""
FORCE=false
UNINSTALL=false
PURGE=false

say()  { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
warn() { printf 'Warning: %s\n' "$*" >&2; }
die()  { printf 'Error: %s\n' "$*" >&2; exit 1; }

# Runs a command as a service user. The service users own their folders, so
# root never works inside them itself: a link planted there can't make root
# change or copy something else.
as_user() {
    local u="$1"; shift
    if command -v setpriv >/dev/null 2>&1; then
        setpriv --reuid="$u" --regid="$u" --init-groups -- "$@"
    else
        systemd-run --quiet --pipe --wait --collect --uid="$u" --gid="$u" -- "$@"
    fi
}

usage() {
    cat <<'USAGE'
Installs or updates the LANHub hub without Docker, as a systemd service.
Run it again at any time to update; your data is kept.

  --port N         port the hub listens on (default 8949; kept on updates)
  --no-media       skip LANHub Media (video previews that need converting)
  --version vX     install a specific release, e.g. v0.15.0.1
  --force          allow installing an older version than the one installed
  --uninstall      remove the services and programs; keeps your data
  --purge          with --uninstall, also delete the data and the lanhub user
USAGE
}

while [ $# -gt 0 ]; do
    case "$1" in
        --port) [ $# -ge 2 ] || die "--port needs a number"; PORT="$2"; shift 2 ;;
        --port=*) PORT="${1#*=}"; shift ;;
        --no-media) MEDIA=no; shift ;;
        --media) MEDIA=yes; shift ;;
        --version) [ $# -ge 2 ] || die "--version needs a release, like v0.15.0.1"; VERSION="$2"; shift 2 ;;
        --version=*) VERSION="${1#*=}"; shift ;;
        --force) FORCE=true; shift ;;
        --uninstall) UNINSTALL=true; shift ;;
        --purge) PURGE=true; shift ;;
        -h|--help) usage; exit 0 ;;
        *) die "unknown option $1 (try --help)" ;;
    esac
done

# ---- checks ----

[ "$(id -u)" -eq 0 ] || die "run this as root, for example: curl -fsSL $REPO_URL/releases/latest/download/install-hub.sh | sudo bash"
[ "$(uname -s)" = Linux ] || die "this installer is for Linux. On other systems, use Docker (see $REPO_URL)."
[ -d /run/systemd/system ] || die "this server doesn't use systemd, which the installer needs to run LANHub as a service. Use Docker instead (see $REPO_URL)."

if $PURGE && ! $UNINSTALL; then die "--purge only goes with --uninstall"; fi

# ---- uninstall ----

if $UNINSTALL; then
    step "Removing LANHub"
    for svc in lanhub-media lanhub; do
        if systemctl list-unit-files "$svc.service" >/dev/null 2>&1; then
            systemctl disable --now "$svc.service" >/dev/null 2>&1 || true
        fi
        rm -f "$UNIT_DIR/$svc.service"
    done
    systemctl daemon-reload
    rm -f "$BIN_DIR/lanhub-hub" "$BIN_DIR/lanhub-media" "$BIN_DIR/lanhub" "$CONF_DIR/lanhub.env" "$CONF_DIR/media.env"
    if $PURGE; then
        rm -rf "$DATA_DIR" "$MEDIA_DIR" "$CONF_DIR"
        for u in "$MEDIA_USER" "$SERVICE_USER"; do
            if id "$u" >/dev/null 2>&1; then userdel "$u" >/dev/null 2>&1 || warn "couldn't remove the $u user"; fi
        done
        say "LANHub is removed, including its data."
    else
        say "LANHub is removed. Your data is still in $DATA_DIR and your settings in $CONF_DIR/hub.env."
        say "To delete those too, run this again with --uninstall --purge."
    fi
    exit 0
fi

case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    *) die "LANHub's ready-made programs are for 64-bit Intel/AMD (x86-64) servers; this one is $(uname -m)." ;;
esac

command -v curl >/dev/null || die "curl is needed. Install it (for example: apt install curl) and run this again."
command -v sha256sum >/dev/null || die "sha256sum is needed (it's part of coreutils)."

if [ -n "$VERSION" ]; then
    VERSION="v${VERSION#v}"
    [[ "$VERSION" =~ ^v[0-9]+(\.[0-9]+){3}$ ]] || die "--version should look like v0.15.0.1"
fi
if [ -n "$PORT" ]; then
    [[ "$PORT" =~ ^[0-9]+$ ]] && [ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] || die "--port should be a number from 1 to 65535"
fi

# A previous install's choices, kept unless changed on the command line.
UPDATING=false
OLD_VERSION=""
HAD_DATA=false
[ -f "$DATA_DIR/database.sqlite" ] && HAD_DATA=true
if [ -x "$BIN_DIR/lanhub-hub" ]; then
    UPDATING=true
    OLD_VERSION="$("$BIN_DIR/lanhub-hub" --version 2>/dev/null || true)"
    # A newer hub installed from Settings → Updates runs from the data folder.
    staged="$DATA_DIR/update/hub/manifest.json"
    if [ -f "$staged" ] && ! grep -q '"failed": *true' "$staged"; then
        staged_version="$(sed -n 's/.*"version": *"\([0-9.]*\)".*/\1/p' "$staged" | head -1)"
        if [ -n "$staged_version" ] && [ "$(printf '%s\n%s\n' "$OLD_VERSION" "$staged_version" | sort -V | tail -1)" = "$staged_version" ]; then
            OLD_VERSION="$staged_version"
        fi
    fi
fi
if [ -f "$CONF_DIR/lanhub.env" ]; then
    old_listen="$(sed -n 's/^LANHUB_LISTEN=.*:\([0-9]*\)$/\1/p' "$CONF_DIR/lanhub.env" | tail -1)"
    [ -z "$PORT" ] && [ -n "$old_listen" ] && PORT="$old_listen"
    if [ -z "$MEDIA" ]; then
        if grep -q '^MEDIA_URL=' "$CONF_DIR/lanhub.env"; then MEDIA=yes; else MEDIA=no; fi
    fi
fi
PORT="${PORT:-8949}"
MEDIA="${MEDIA:-yes}"

# Is something else already using the port? (The hub itself is fine: it's
# stopped before it's replaced.)
port_taken() {
    command -v ss >/dev/null || return 1
    local who
    who="$(ss -ltnpH "sport = :$1" 2>/dev/null || true)"
    [ -n "$who" ] || return 1
    case "$who" in *'"lanhub-hub"'*|*'"lanhub-media"'*) return 1 ;; esac
    return 0
}
if port_taken "$PORT"; then
    die "port $PORT is already used by another program on this server. Pick another with --port, for example --port 8950."
fi

# ---- download ----

if [ -n "${LANHUB_DOWNLOAD_BASE:-}" ]; then
    BASE="${LANHUB_DOWNLOAD_BASE%/}"     # for testing a build before it's released
elif [ -n "$VERSION" ]; then
    BASE="$REPO_URL/releases/download/$VERSION"
else
    BASE="$REPO_URL/releases/latest/download"
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# HTTPS only (including GitHub's redirect to its download server), unless a
# test base was given on purpose.
CURL_PROTO=(--proto '=https' --proto-redir '=https' --tlsv1.2)
[ -n "${LANHUB_DOWNLOAD_BASE:-}" ] && CURL_PROTO=()
fetch() { curl -fsSL "${CURL_PROTO[@]}" --retry 3 --connect-timeout 15 -o "$TMP/$1" "$BASE/$1" || die "couldn't download $BASE/$1"; }

step "Downloading LANHub"
fetch SHA256SUMS
files=("lanhub-hub-linux-$ARCH")
[ "$MEDIA" = yes ] && files+=("lanhub-media-linux-$ARCH")
for f in "${files[@]}"; do
    fetch "$f"
    want="$(awk -v f="$f" '$2 == f || $2 == "*"f {print $1}' "$TMP/SHA256SUMS")"
    [ -n "$want" ] || die "$f isn't listed in SHA256SUMS"
    got="$(sha256sum "$TMP/$f" | cut -d' ' -f1)"
    [ "$want" = "$got" ] || die "$f doesn't match its checksum; nothing was changed. Try again."
    chmod 755 "$TMP/$f"
done
NEW_VERSION="$("$TMP/lanhub-hub-linux-$ARCH" --version 2>/dev/null)" || die "the downloaded hub won't run on this server"
say "Downloaded LANHub $NEW_VERSION (checksums verified)."
if [ "$MEDIA" = yes ]; then
    media_version="$("$TMP/lanhub-media-linux-$ARCH" --version 2>/dev/null || true)"
    [ "$media_version" = "$NEW_VERSION" ] || die "the downloaded LANHub Media says it's '$media_version', not $NEW_VERSION"
fi

if [ -n "$OLD_VERSION" ] && [ "$OLD_VERSION" != "$NEW_VERSION" ] && ! $FORCE &&
   [ "$(printf '%s\n%s\n' "$OLD_VERSION" "$NEW_VERSION" | sort -V | tail -1)" = "$OLD_VERSION" ]; then
    die "LANHub $OLD_VERSION is installed, which is newer than $NEW_VERSION. Add --force to install the older version anyway."
fi

# ---- ffmpeg for LANHub Media ----

install_ffmpeg() {
    if command -v apt-get >/dev/null; then
        DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq ffmpeg >/dev/null
    elif command -v dnf >/dev/null; then dnf install -y -q ffmpeg
    elif command -v yum >/dev/null; then yum install -y -q ffmpeg
    elif command -v zypper >/dev/null; then zypper --non-interactive install ffmpeg
    elif command -v pacman >/dev/null; then pacman -S --noconfirm --needed ffmpeg
    else return 1
    fi
}
if [ "$MEDIA" = yes ] && ! { command -v ffmpeg >/dev/null && command -v ffprobe >/dev/null; }; then
    step "Installing ffmpeg for LANHub Media"
    if ! install_ffmpeg || ! command -v ffprobe >/dev/null; then
        warn "couldn't install ffmpeg, so LANHub Media is skipped. Videos the browser plays by itself still preview."
        warn "To add it later, install ffmpeg and run this installer again."
        MEDIA=no
    fi
fi
if [ "$MEDIA" = yes ] && port_taken "$MEDIA_PORT"; then
    warn "port $MEDIA_PORT, which LANHub Media uses, is taken by another program, so LANHub Media is skipped."
    MEDIA=no
fi

# ---- user and folders ----

step "Installing LANHub $NEW_VERSION"
nologin="$(command -v nologin || echo /bin/false)"
if ! id "$SERVICE_USER" >/dev/null 2>&1; then
    useradd --system --user-group --home-dir "$DATA_DIR" --no-create-home --shell "$nologin" "$SERVICE_USER"
fi

# Parents are root's own (/var/lib), so these are safe for root to create.
install -d -m 700 -o "$SERVICE_USER" -g "$SERVICE_USER" "$DATA_DIR"
as_user "$SERVICE_USER" "$(command -v mkdir)" -p -m 700 "$DATA_DIR/backups"
if [ "$MEDIA" = yes ]; then
    if ! id "$MEDIA_USER" >/dev/null 2>&1; then
        useradd --system --user-group --home-dir "$MEDIA_DIR" --no-create-home --shell "$nologin" "$MEDIA_USER"
    fi
    # Converting videos on an Intel/AMD graphics chip needs these groups.
    for g in render video; do
        getent group "$g" >/dev/null && usermod -aG "$g" "$MEDIA_USER" 2>/dev/null || true
    done
    # The hub writes Media's key and updates here; Media can only read them.
    install -d -m 2750 -o "$SERVICE_USER" -g "$MEDIA_USER" "$MEDIA_DIR"
fi
install -d -m 755 "$CONF_DIR"
if [ ! -f "$CONF_DIR/hub.env" ]; then
    cat > "$CONF_DIR/hub.env" <<'EOF'
# Optional LANHub settings, one KEY=value per line. Restart after a change:
#   sudo systemctl restart lanhub
#
# Push a notification to ntfy.sh when a machine goes offline:
# NTFY_TOPIC=lanhub-alerts-something-hard-to-guess
#
# Pin the address used in links inside emails (normally recorded at setup):
# APP_URL=https://lanhub.example.com
EOF
fi
chown root:"$SERVICE_USER" "$CONF_DIR/hub.env"
chmod 640 "$CONF_DIR/hub.env"

# ---- stop, back up, replace ----

systemctl stop lanhub-media.service 2>/dev/null || true
systemctl stop lanhub.service 2>/dev/null || true

if [ -f "$DATA_DIR/database.sqlite" ]; then
    stamp="$(date +%Y%m%d-%H%M%S)"
    backup="$DATA_DIR/backups/database-$stamp-pre-$NEW_VERSION.sqlite"
    # As the hub's user, keeping only the newest five.
    as_user "$SERVICE_USER" /bin/sh -c '
        db="$1"; backup="$2"
        for ext in "" -wal -shm; do
            if [ -f "$db$ext" ] && [ ! -L "$db$ext" ]; then cp -p "$db$ext" "$backup$ext" || exit 1; fi
        done
        ls -1t "${backup%/*}"/database-*.sqlite 2>/dev/null | tail -n +6 | while read -r old; do rm -f "$old" "$old-wal" "$old-shm"; done
    ' sh "$DATA_DIR/database.sqlite" "$backup" || die "couldn't back up the database; nothing was changed"
    say "Backed up the database to $backup"
fi

install -m 755 "$TMP/lanhub-hub-linux-$ARCH" "$BIN_DIR/lanhub-hub"
if [ "$MEDIA" = yes ]; then
    install -m 755 "$TMP/lanhub-media-linux-$ARCH" "$BIN_DIR/lanhub-media"
fi

cat > "$CONF_DIR/lanhub.env" <<EOF
# Written by install-hub.sh; running it again rewrites this file.
# Put your own settings in $CONF_DIR/hub.env instead.
LANHUB_INSTALL=native
LANHUB_DB=$DATA_DIR/database.sqlite
LANHUB_ENV_FILE=$CONF_DIR/hub.env
LANHUB_SCHEDULER=true
LANHUB_LISTEN=:$PORT
EOF
if [ "$MEDIA" = yes ]; then
    cat >> "$CONF_DIR/lanhub.env" <<EOF
MEDIA_URL=http://127.0.0.1:$MEDIA_PORT
MEDIA_SOURCE_BASE=http://127.0.0.1:$PORT
MEDIA_SECRET_FILE=$MEDIA_DIR/secret
EOF
    cat > "$CONF_DIR/media.env" <<EOF
# Written by install-hub.sh; running it again rewrites this file.
MEDIA_LISTEN=127.0.0.1:$MEDIA_PORT
MEDIA_SECRET_FILE=$MEDIA_DIR/secret
EOF
fi
chmod 644 "$CONF_DIR/lanhub.env"
[ -f "$CONF_DIR/media.env" ] && chmod 644 "$CONF_DIR/media.env"

cat > "$BIN_DIR/lanhub" <<EOF
#!/bin/sh
# LANHub admin commands, run as the service's user with its settings:
#   sudo lanhub create-admin -name NAME -email EMAIL -password PASSWORD
#   sudo lanhub reset-authenticator EMAIL
#   sudo lanhub check-mail
[ "\$(id -u)" -eq 0 ] || { echo "Run it with sudo: sudo lanhub \$*" >&2; exit 1; }
[ \$# -gt 0 ] || { sed -n '3,5p' "\$0" | sed 's/^# *//'; exit 1; }
if command -v setpriv >/dev/null 2>&1; then
    set -a; . $CONF_DIR/lanhub.env; set +a
    exec setpriv --reuid=$SERVICE_USER --regid=$SERVICE_USER --init-groups $BIN_DIR/lanhub-hub "\$@"
fi
# Minimal systems without setpriv: systemd-run is always there.
exec systemd-run --quiet --pipe --wait --collect --uid=$SERVICE_USER --gid=$SERVICE_USER \\
    -p EnvironmentFile=$CONF_DIR/lanhub.env $BIN_DIR/lanhub-hub "\$@"
EOF
chmod 755 "$BIN_DIR/lanhub"

# ---- services ----

# Ports below 1024 need this one permission; nothing else is granted.
if [ "$PORT" -lt 1024 ]; then
    PORT_CAPS="AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE"
else
    PORT_CAPS="CapabilityBoundingSet="
fi
HUB_MEDIA_RW=""
[ "$MEDIA" = yes ] && HUB_MEDIA_RW=" $MEDIA_DIR"

cat > "$UNIT_DIR/lanhub.service" <<EOF
[Unit]
Description=LANHub hub
Documentation=$REPO_URL
After=network-online.target
Wants=network-online.target

[Service]
User=$SERVICE_USER
Group=$SERVICE_USER
EnvironmentFile=$CONF_DIR/lanhub.env
ExecStart=$BIN_DIR/lanhub-hub
# Also how an update from Settings → Updates finishes: if the new hub can't
# start, the hub exits and comes back on the installed version.
Restart=always
RestartSec=3
UMask=0027
$PORT_CAPS
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ReadWritePaths=$DATA_DIR$HUB_MEDIA_RW
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
ProtectClock=true
ProtectHostname=true
RestrictNamespaces=true
RestrictRealtime=true
RestrictSUIDSGID=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
LockPersonality=true
MemoryDenyWriteExecute=true
SystemCallArchitectures=native
SystemCallFilter=@system-service

[Install]
WantedBy=multi-user.target
EOF

if [ "$MEDIA" = yes ]; then
    cat > "$UNIT_DIR/lanhub-media.service" <<EOF
[Unit]
Description=LANHub Media (video previews)
Documentation=$REPO_URL
After=lanhub.service

[Service]
User=$MEDIA_USER
Group=$MEDIA_USER
EnvironmentFile=$CONF_DIR/media.env
ExecStart=$BIN_DIR/lanhub-media
Restart=always
RestartSec=3
UMask=0077
CapabilityBoundingSet=
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
InaccessiblePaths=-$DATA_DIR -$CONF_DIR/hub.env
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
ProtectClock=true
ProtectHostname=true
RestrictNamespaces=true
RestrictRealtime=true
RestrictSUIDSGID=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
LockPersonality=true
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
EOF
else
    # Media was turned off (or couldn't be set up): remove an old one.
    if [ -f "$UNIT_DIR/lanhub-media.service" ]; then
        systemctl disable lanhub-media.service >/dev/null 2>&1 || true
        rm -f "$UNIT_DIR/lanhub-media.service"
    fi
    rm -f "$BIN_DIR/lanhub-media" "$CONF_DIR/media.env"
    rm -rf "$MEDIA_DIR"
fi

systemctl daemon-reload
systemctl enable --quiet lanhub.service
systemctl start lanhub.service
if [ "$MEDIA" = yes ]; then
    systemctl enable --quiet lanhub-media.service
    systemctl start lanhub-media.service
fi

# ---- check ----

step "Checking that LANHub started"
ok=false
for _ in $(seq 1 30); do
    if curl -fs -o /dev/null --max-time 2 "http://127.0.0.1:$PORT/healthz"; then ok=true; break; fi
    sleep 1
done
if ! $ok; then
    say "LANHub didn't answer on port $PORT. The last lines of its log:"
    journalctl -u lanhub.service -n 20 --no-pager 2>/dev/null || true
    die "LANHub didn't start. Your data wasn't touched; the backup is in $DATA_DIR/backups."
fi
if [ "$MEDIA" = yes ]; then
    media_ok=false
    for _ in $(seq 1 30); do
        if curl -fs -o /dev/null --max-time 2 "http://127.0.0.1:$MEDIA_PORT/healthz"; then media_ok=true; break; fi
        sleep 1
    done
    $media_ok || warn "LANHub Media isn't answering yet. Check it with: journalctl -u lanhub-media -n 30"
fi

ip=""
if command -v hostname >/dev/null; then ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"; fi
if [ -z "$ip" ] && command -v ip >/dev/null; then
    ip="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1 || true)"
fi
ip="${ip:-this-server}"
say ""
if $UPDATING && [ -n "$OLD_VERSION" ] && [ "$OLD_VERSION" != "$NEW_VERSION" ]; then
    say "LANHub is updated from $OLD_VERSION to $NEW_VERSION."
elif $UPDATING; then
    say "LANHub $NEW_VERSION is reinstalled."
elif $HAD_DATA; then
    say "LANHub $NEW_VERSION is installed and running, with your existing data from $DATA_DIR."
else
    say "LANHub $NEW_VERSION is installed and running."
fi
say ""
say "  Open:      http://$ip:$PORT"
[ "$MEDIA" = yes ] && say "  Media:     on (video previews)" || say "  Media:     off"
say "  Data:      $DATA_DIR (back this folder up)"
say "  Settings:  $CONF_DIR/hub.env"
say "  Logs:      journalctl -u lanhub -f"
say "  Update:    Settings → Updates in LANHub, or run this installer again"
say "  Remove:    run this installer again with --uninstall"
if ! $HAD_DATA; then
    say ""
    say "Open the address above in a browser to create your admin account."
fi
if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q '^Status: active'; then
    say ""
    say "The ufw firewall is on. If the page doesn't open from another computer: sudo ufw allow $PORT/tcp"
elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
    say ""
    say "firewalld is on. If the page doesn't open from another computer:"
    say "  sudo firewall-cmd --permanent --add-port=$PORT/tcp && sudo firewall-cmd --reload"
fi
