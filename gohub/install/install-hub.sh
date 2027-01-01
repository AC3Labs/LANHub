#!/usr/bin/env bash
# LANHub installer for Linux servers (no Docker needed).
#
# Copy this one line into your server's terminal and press Enter:
#
#   curl -fsSL https://github.com/AC3Labs/LANHub/releases/latest/download/install-hub.sh | sudo bash
#
# Or download install-hub.sh from https://github.com/AC3Labs/LANHub/releases
# and run:  sudo bash install-hub.sh
#
# It asks a few questions (each has a sensible answer already filled in, so
# you can just press Enter), then installs everything by itself. Run it again
# at any time to update LANHub; your data and settings are kept.
#
# Options, for people who want them (after `sudo bash -s --` when piping):
#   --yes            don't ask anything; use the defaults and the options given
#   --port N         port LANHub uses (default 8949; kept on updates)
#   --no-media       skip video previews (LANHub Media and ffmpeg)
#   --version vX     install a specific release, e.g. v0.15.1.0
#   --force          allow installing an older version than the one installed
#   --uninstall      remove LANHub; asks whether to delete your data too
#   --purge          with --uninstall, also delete the data (no question)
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
ONE_LINER="curl -fsSL $REPO_URL/releases/latest/download/install-hub.sh | sudo bash"
BIN_DIR=/usr/local/bin
DATA_DIR=/var/lib/lanhub
CONF_DIR=/etc/lanhub
UNIT_DIR=/etc/systemd/system
SERVICE_USER=lanhub
MEDIA_USER=lanhub-media   # ffmpeg reads untrusted videos: it gets none of the hub's data
MEDIA_DIR=/var/lib/lanhub-media
MEDIA_PORT=8960
DEFAULT_PORT=8949

PORT=""
MEDIA=""
VERSION=""
FORCE=false
UNINSTALL=false
PURGE=false
YES=false

# ---- output ----

if [ -t 1 ]; then
    B=$'\e[1m'; G=$'\e[32m'; Y=$'\e[33m'; R=$'\e[31m'; C=$'\e[36m'; N=$'\e[0m'
else
    B=""; G=""; Y=""; R=""; C=""; N=""
fi
say()  { printf '%s\n' "$*"; }
step() { printf '\n%s==> %s%s\n' "$B" "$*" "$N"; }
good() { printf '  %s✓%s %s\n' "$G" "$N" "$*"; }
warn() { printf '%sNote:%s %s\n' "$Y" "$N" "$*" >&2; }
die()  { printf '\n%sLANHub could not be installed:%s %s\n' "$R" "$N" "$*" >&2; exit 1; }

usage() {
    cat <<'USAGE'
LANHub installer for Linux servers (no Docker needed).

  curl -fsSL https://github.com/AC3Labs/LANHub/releases/latest/download/install-hub.sh | sudo bash

It asks a few questions, then installs everything by itself. Run it again
to update; your data is kept.

  --yes            don't ask anything; use the defaults and the options given
  --port N         port LANHub uses (default 8949; kept on updates)
  --no-media       skip video previews (LANHub Media and ffmpeg)
  --version vX     install a specific release, e.g. v0.15.1.0
  --force          allow installing an older version than the one installed
  --uninstall      remove LANHub; asks whether to delete your data too
  --purge          with --uninstall, also delete the data (no question)
USAGE
}

ORIG_ARGS=("$@")
while [ $# -gt 0 ]; do
    case "$1" in
        --port) [ $# -ge 2 ] || die "--port needs a number"; PORT="$2"; shift 2 ;;
        --port=*) PORT="${1#*=}"; shift ;;
        --no-media) MEDIA=no; shift ;;
        --media) MEDIA=yes; shift ;;
        --version) [ $# -ge 2 ] || die "--version needs a release, like v0.15.1.0"; VERSION="$2"; shift 2 ;;
        --version=*) VERSION="${1#*=}"; shift ;;
        --force) FORCE=true; shift ;;
        --uninstall) UNINSTALL=true; shift ;;
        --purge) PURGE=true; shift ;;
        -y|--yes) YES=true; shift ;;
        -h|--help) usage; exit 0 ;;
        *) die "it doesn't know the option \"$1\". Run it with --help to see the options." ;;
    esac
done

# ---- questions ----
# Questions are read from the keyboard even when this script arrives through
# a pipe (curl ... | sudo bash). Without a keyboard (automation, --yes) the
# defaults are used.

ASK=false
if ! $YES && (exec </dev/tty) 2>/dev/null; then ASK=true; fi

# ask "Question" "default" -> $REPLY
ask() {
    local q="$1" def="${2:-}"
    if [ -n "$def" ]; then
        read -r -p "  ${C}?${N} $q [${B}$def${N}]: " REPLY </dev/tty
    else
        read -r -p "  ${C}?${N} $q: " REPLY </dev/tty
    fi
    REPLY="${REPLY:-$def}"
}
# ask_yn "Question" Y|N -> true/false
ask_yn() {
    local q="$1" def="$2" hint
    [ "$def" = Y ] && hint="Y/n" || hint="y/N"
    while true; do
        read -r -p "  ${C}?${N} $q [$hint]: " REPLY </dev/tty
        REPLY="${REPLY:-$def}"
        case "$REPLY" in
            [Yy]|[Yy][Ee][Ss]) return 0 ;;
            [Nn]|[Nn][Oo]) return 1 ;;
            *) say "    Please type y for yes or n for no." ;;
        esac
    done
}

# ---- checks ----

say ""
say "${B}LANHub installer${N}"
say "One web page for the files on all your computers."

if [ "$(id -u)" -ne 0 ]; then
    # Run from a downloaded file: ask for the administrator password and carry on.
    if [ -f "$0" ] && command -v sudo >/dev/null; then
        say ""
        say "Installing needs administrator rights. Type your password if it's asked for"
        say "(nothing shows on the screen while you type it; that's normal)."
        exec sudo bash "$0" "${ORIG_ARGS[@]}"
    fi
    die "it needs administrator rights. Copy this line instead (note the word sudo):

    $ONE_LINER"
fi
[ "$(uname -s)" = Linux ] || die "this installer is for Linux servers. On other systems, use Docker (see $REPO_URL)."
[ -d /run/systemd/system ] || die "this server doesn't use systemd, which LANHub needs to run in the background. Most Linux systems have it (Ubuntu, Debian, Fedora...). Otherwise, use Docker (see $REPO_URL)."
if $PURGE && ! $UNINSTALL; then die "--purge only goes with --uninstall"; fi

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

# ---- uninstall ----

if $UNINSTALL; then
    if $ASK; then
        say ""
        ask_yn "Remove LANHub from this server?" N || { say "Nothing was changed."; exit 0; }
        if ! $PURGE && [ -d "$DATA_DIR" ]; then
            say ""
            say "  Your LANHub data (accounts, machines, settings, history) can be kept, so a"
            say "  later install picks up where you left off, or deleted for good."
            if ask_yn "Delete all LANHub data too? This can't be undone." N; then PURGE=true; fi
        fi
    fi
    step "Removing LANHub"
    # Close the port the installer opened in the firewall.
    old_port="$(sed -n 's/^LANHUB_LISTEN=.*:\([0-9]*\)$/\1/p' "$CONF_DIR/lanhub.env" 2>/dev/null | tail -1 || true)"
    if [ -n "$old_port" ]; then
        if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q "^$old_port/tcp .*ALLOW"; then
            ufw delete allow "$old_port/tcp" >/dev/null 2>&1 && good "Closed port $old_port in the firewall"
        elif command -v firewall-cmd >/dev/null && firewall-cmd --quiet --query-port="$old_port/tcp" 2>/dev/null; then
            { firewall-cmd --quiet --permanent --remove-port="$old_port/tcp" && firewall-cmd --quiet --reload; } 2>/dev/null && good "Closed port $old_port in the firewall"
        fi
    fi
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
        good "LANHub is removed, including its data."
    else
        good "LANHub is removed. Your data is still in $DATA_DIR."
        say "  To delete it too, run the installer again with --uninstall --purge."
    fi
    exit 0
fi

case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    *) die "LANHub's ready-made programs are for 64-bit Intel/AMD (x86-64) computers; this one is $(uname -m). Use Docker on an x86-64 server instead." ;;
esac

if [ -n "$VERSION" ]; then
    VERSION="v${VERSION#v}"
    [[ "$VERSION" =~ ^v[0-9]+(\.[0-9]+){3}$ ]] || die "--version should look like v0.15.1.0"
fi
valid_port() { [[ "$1" =~ ^[0-9]+$ ]] && [ "$1" -ge 1 ] && [ "$1" -le 65535 ]; }
if [ -n "$PORT" ] && ! valid_port "$PORT"; then die "--port should be a number from 1 to 65535"; fi

# Tools the installer itself needs, installed if they're missing.
pkg_install() {
    if command -v apt-get >/dev/null; then
        DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "$@" >/dev/null
    elif command -v dnf >/dev/null; then dnf install -y -q "$@" >/dev/null
    elif command -v yum >/dev/null; then yum install -y -q "$@" >/dev/null
    elif command -v zypper >/dev/null; then zypper --non-interactive --quiet install "$@" >/dev/null
    elif command -v pacman >/dev/null; then pacman -S --noconfirm --needed "$@" >/dev/null
    else return 1
    fi
}
if ! command -v curl >/dev/null; then
    say "Installing curl, which the installer uses to download LANHub..."
    pkg_install curl ca-certificates || die "curl is needed and couldn't be installed automatically. Install it with your system's package manager and run this again."
fi
command -v sha256sum >/dev/null || die "sha256sum is needed (it's part of coreutils, which almost every Linux has)."

# ---- what's there already ----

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
PORT_GIVEN=false; [ -n "$PORT" ] && PORT_GIVEN=true
MEDIA_GIVEN=false; [ -n "$MEDIA" ] && MEDIA_GIVEN=true

# Is something other than LANHub already using a port?
port_taken() {
    command -v ss >/dev/null || return 1
    local who
    who="$(ss -ltnpH "sport = :$1" 2>/dev/null || true)"
    [ -n "$who" ] || return 1
    case "$who" in *'"lanhub-hub"'*|*'"lanhub-media"'*) return 1 ;; esac
    return 0
}
free_port_from() {
    local p="$1"
    while port_taken "$p" && [ "$p" -lt 65535 ]; do p=$((p + 1)); done
    printf '%s' "$p"
}

firewall=""
if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q '^Status: active'; then firewall=ufw
elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then firewall=firewalld
fi

# ---- questions ----

OPEN_FIREWALL=false

if $ASK && $UPDATING; then
    say ""
    say "LANHub ${OLD_VERSION:-} is already installed on this server. This updates it to the"
    say "newest version and keeps all your data and settings (the database is backed up first)."
    say ""
    ask_yn "Update LANHub now?" Y || { say "Nothing was changed."; exit 0; }
elif $ASK; then
    say ""
    say "This sets LANHub up on this server and starts it. A few questions first;"
    say "the answer in [brackets] is used if you just press Enter."

    if ! $PORT_GIVEN; then
        say ""
        say "  ${B}1. Port${N}: the number at the end of LANHub's web address. Keep the"
        say "     suggested one unless you know another program needs it."
        def="$(free_port_from "$DEFAULT_PORT")"
        while true; do
            ask "Port" "$def"
            if ! valid_port "$REPLY"; then say "    That isn't a port number (1 to 65535)."; continue; fi
            if port_taken "$REPLY"; then say "    Another program already uses port $REPLY. Try $(free_port_from "$((REPLY + 1))")."; continue; fi
            PORT="$REPLY"; break
        done
    fi

    if ! $MEDIA_GIVEN; then
        say ""
        say "  ${B}2. Video previews${N}: lets any video play in your browser, by converting the"
        say "     ones browsers can't play on their own. Installs ffmpeg (a few hundred MB)."
        if ask_yn "Turn on video previews?" Y; then MEDIA=yes; else MEDIA=no; fi
    fi

    PORT="${PORT:-$DEFAULT_PORT}"
    if [ -n "$firewall" ]; then
        say ""
        say "  ${B}3. Firewall${N}: this server's firewall is on, so other computers can't reach"
        say "     LANHub until port $PORT is allowed."
        if ask_yn "Allow port $PORT so the computers on your network can open LANHub?" Y; then OPEN_FIREWALL=true; fi
    fi

    say ""
    say "  Ready to install:"
    say "    Address:        port $PORT"
    say "    Video previews: $([ "$MEDIA" = yes ] && echo on || echo off)"
    [ -n "$firewall" ] && say "    Firewall:       $($OPEN_FIREWALL && echo "allow port $PORT" || echo "leave as it is")"
    say ""
    ask_yn "Install LANHub now?" Y || { say "Nothing was changed."; exit 0; }
fi

PORT="${PORT:-$DEFAULT_PORT}"
MEDIA="${MEDIA:-yes}"
if port_taken "$PORT"; then
    die "port $PORT is already used by another program on this server. Run the installer again and pick another port."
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
fetch() {
    curl -fsSL "${CURL_PROTO[@]}" --retry 3 --connect-timeout 15 -o "$TMP/$1" "$BASE/$1" ||
        die "couldn't download $BASE/$1. Check that this server is connected to the internet, then try again."
}

step "Downloading LANHub"
fetch SHA256SUMS
files=("lanhub-hub-linux-$ARCH")
[ "$MEDIA" = yes ] && files+=("lanhub-media-linux-$ARCH")
for f in "${files[@]}"; do
    fetch "$f"
    want="$(awk -v f="$f" '$2 == f || $2 == "*"f {print $1}' "$TMP/SHA256SUMS")"
    [ -n "$want" ] || die "$f isn't listed in the release's checksums."
    got="$(sha256sum "$TMP/$f" | cut -d' ' -f1)"
    [ "$want" = "$got" ] || die "the download of $f was damaged (its checksum doesn't match). Nothing was changed; please try again."
    chmod 755 "$TMP/$f"
done
NEW_VERSION="$("$TMP/lanhub-hub-linux-$ARCH" --version 2>/dev/null)" || die "the downloaded program won't run on this server."
if [ "$MEDIA" = yes ]; then
    media_version="$("$TMP/lanhub-media-linux-$ARCH" --version 2>/dev/null || true)"
    [ "$media_version" = "$NEW_VERSION" ] || die "the downloaded LANHub Media says it's '$media_version', not $NEW_VERSION."
fi
good "Downloaded LANHub $NEW_VERSION and checked it"

if [ -n "$OLD_VERSION" ] && [ "$OLD_VERSION" != "$NEW_VERSION" ] && ! $FORCE &&
   [ "$(printf '%s\n%s\n' "$OLD_VERSION" "$NEW_VERSION" | sort -V | tail -1)" = "$OLD_VERSION" ]; then
    die "LANHub $OLD_VERSION is installed, which is newer than $NEW_VERSION. Add --force to install the older version anyway."
fi

# ---- ffmpeg for video previews ----

if [ "$MEDIA" = yes ] && ! { command -v ffmpeg >/dev/null && command -v ffprobe >/dev/null; }; then
    step "Installing ffmpeg for video previews (this can take a few minutes)"
    if pkg_install ffmpeg && command -v ffprobe >/dev/null; then
        good "ffmpeg installed"
    else
        warn "ffmpeg couldn't be installed, so video previews are off. Videos your browser plays by itself still preview. To add them later, install ffmpeg and run this installer again."
        MEDIA=no
    fi
fi
if [ "$MEDIA" = yes ] && port_taken "$MEDIA_PORT"; then
    warn "port $MEDIA_PORT, which video previews use, is taken by another program, so video previews are off."
    MEDIA=no
fi

# ---- user and folders ----

step "Installing LANHub $NEW_VERSION"
nologin="$(command -v nologin || echo /bin/false)"
if ! id "$SERVICE_USER" >/dev/null 2>&1; then
    useradd --system --user-group --home-dir "$DATA_DIR" --no-create-home --shell "$nologin" "$SERVICE_USER" 2>/dev/null ||
        useradd --system --user-group --home-dir "$DATA_DIR" --no-create-home --shell "$nologin" "$SERVICE_USER"
fi

# Parents are root's own (/var/lib), so these are safe for root to create.
install -d -m 700 -o "$SERVICE_USER" -g "$SERVICE_USER" "$DATA_DIR"
as_user "$SERVICE_USER" "$(command -v mkdir)" -p -m 700 "$DATA_DIR/backups"
if [ "$MEDIA" = yes ]; then
    if ! id "$MEDIA_USER" >/dev/null 2>&1; then
        useradd --system --user-group --home-dir "$MEDIA_DIR" --no-create-home --shell "$nologin" "$MEDIA_USER" 2>/dev/null ||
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
    ' sh "$DATA_DIR/database.sqlite" "$backup" || die "couldn't back up the database, so nothing was changed."
    good "Backed up your database"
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
MEDIA_SOURCE_ORIGIN=http://127.0.0.1:$PORT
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
    # Video previews were turned off (or couldn't be set up): remove an old one.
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

ok=false
for _ in $(seq 1 30); do
    if curl -fs -o /dev/null --max-time 2 "http://127.0.0.1:$PORT/healthz"; then ok=true; break; fi
    sleep 1
done
if ! $ok; then
    say "LANHub didn't answer on port $PORT. The last lines of its log:"
    journalctl -u lanhub.service -n 20 --no-pager 2>/dev/null || true
    die "LANHub didn't start. Your data wasn't touched (a copy of the database is in $DATA_DIR/backups)."
fi
good "LANHub is running"
if [ "$MEDIA" = yes ]; then
    media_ok=false
    for _ in $(seq 1 30); do
        if curl -fs -o /dev/null --max-time 2 "http://127.0.0.1:$MEDIA_PORT/healthz"; then media_ok=true; break; fi
        sleep 1
    done
    if $media_ok; then good "Video previews are running"
    else warn "video previews aren't answering yet. Check them with: journalctl -u lanhub-media -n 30"; fi
fi

if $OPEN_FIREWALL; then
    case "$firewall" in
        ufw) ufw allow "$PORT/tcp" >/dev/null && good "Allowed port $PORT in the firewall" || warn "couldn't change the firewall; run: sudo ufw allow $PORT/tcp" ;;
        firewalld) { firewall-cmd --quiet --permanent --add-port="$PORT/tcp" && firewall-cmd --quiet --reload; } && good "Allowed port $PORT in the firewall" ||
            warn "couldn't change the firewall; run: sudo firewall-cmd --permanent --add-port=$PORT/tcp && sudo firewall-cmd --reload" ;;
    esac
fi

# ---- done ----

ip=""
if command -v hostname >/dev/null; then ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"; fi
if [ -z "$ip" ] && command -v ip >/dev/null; then
    ip="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1 || true)"
fi
ip="${ip:-this-server}"
url="http://$ip:$PORT"

line="  ------------------------------------------------------------------"
say ""
say "$line"
if $UPDATING && [ -n "$OLD_VERSION" ] && [ "$OLD_VERSION" != "$NEW_VERSION" ] &&
   [ "$(printf '%s\n%s\n' "$OLD_VERSION" "$NEW_VERSION" | sort -V | tail -1)" = "$OLD_VERSION" ]; then
    say "  ${G}${B}LANHub is back on $NEW_VERSION (it was $OLD_VERSION).${N}"
elif $UPDATING && [ -n "$OLD_VERSION" ] && [ "$OLD_VERSION" != "$NEW_VERSION" ]; then
    say "  ${G}${B}LANHub is updated from $OLD_VERSION to $NEW_VERSION.${N}"
elif $UPDATING; then
    say "  ${G}${B}LANHub $NEW_VERSION is reinstalled.${N}"
elif $HAD_DATA; then
    say "  ${G}${B}LANHub $NEW_VERSION is installed and running again, with your existing data.${N}"
else
    say "  ${G}${B}LANHub $NEW_VERSION is installed and running!${N}"
fi
say ""
say "  Open this address in a web browser on any computer on your network:"
say ""
say "      ${B}$url${N}"
say ""
if [ -f "$DATA_DIR/setup-code" ]; then
    say "  Setup code (the page asks for it):  ${B}$(as_user "$SERVICE_USER" "$(command -v head)" -c 20 "$DATA_DIR/setup-code" | tr -cd A-Z0-9)${N}"
    say ""
fi
if ! $HAD_DATA; then
    say "  The page asks you to create your admin account (your name, email and a"
    say "  password), then helps you set up an authenticator app on your phone"
    say "  (Google Authenticator, Microsoft Authenticator, Authy...) for signing in."
fi
if ! $UPDATING; then
    say ""
    say "  Next: add the computers you want to browse. In LANHub, click"
    say "  ${B}Add Machine${N} and follow the steps on the screen."
fi
say "$line"
say ""
say "  Good to know:"
say "    Update later:   Settings → Updates in LANHub, or run this installer again"
say "    Your data:      $DATA_DIR (back this folder up)"
say "    If it misbehaves: journalctl -u lanhub -n 50"
say "    Remove LANHub:  run this installer again with --uninstall"
if [ -n "$firewall" ] && ! $OPEN_FIREWALL && ! $UPDATING; then
    say ""
    if [ "$firewall" = ufw ]; then
        say "  The firewall is on. If other computers can't open LANHub: sudo ufw allow $PORT/tcp"
    else
        say "  The firewall is on. If other computers can't open LANHub:"
        say "    sudo firewall-cmd --permanent --add-port=$PORT/tcp && sudo firewall-cmd --reload"
    fi
fi
say ""
