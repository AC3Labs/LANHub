# LANHub: self-hosted web file manager for your home network

**LANHub is a free, self-hosted file explorer and SMB alternative.** Browse,
copy, move, rename, sync and search files across all your Windows and Linux
computers from one browser tab, with drag-and-drop between machines. Run it
with Docker or install it with one command on a Linux server.

![LANHub web file manager with three computers open side by side, tabs, multi-select and the right-click menu](docs/images/explorer.png)

A small "hub" web app (`gohub/`) talks to a lightweight "agent" (`agent/`) on
each computer you want to browse. There are no network shares to set up, no
cloud account, and your files stay on your own machines.

**Use it to** move files between PCs without USB sticks, reach a home server or
NAS from any browser, keep a folder mirrored to a second machine, or find which
computer a file is on.

[Install](#setup) · [Features](#features) · [Security](#security-notes) · [Latest release](https://github.com/AC3Labs/LANHub/releases/latest) · [Website](https://ac3labs.com/lanhub.html)

## Features

**File management**

- Multi-pane web file browser: any number of computers side by side, with tabs,
  saved layouts, list and grid views, and per-machine colors.
- Drag-and-drop copy and move, between folders or between computers.
- A recycle bin on every machine, with Undo.
- Multi-select, copy, cut and paste, bulk rename, and keyboard shortcuts.
- ZIP files open like folders; compress and extract without downloading.
- Folder compare: see what's missing or different between two machines.
- Disk usage: see which folders and files are filling a drive.
- Duplicate file finder, across one computer or several.
- Pinned folders, photo thumbnails, and a keep both, replace or skip choice when
  a name is taken.

**Find and preview**

- Search every computer at once, with a file-name index, or search one folder.
- Preview images, PDFs and text, and play video and audio in the browser
  (LANHub Media converts formats the browser can't play).

**Transfer and sync**

- Direct machine-to-machine transfers, checksum-verified and resumable, with a
  progress queue you can cancel from. Needs agent 1.3.0 or later on both; otherwise the hub relays.
- Scheduled one-way or mirror sync, with conflict detection; a file that changed
  since the last scan is never silently overwritten.

**Users and monitoring**

- Invite-only accounts with per-machine read-only or full access, and
  two-factor login (authenticator app or emailed code).
- Built-in notifications: a bell in the hub and push alerts to phones and
  desktops (over https), for offline computers, low disk space, sync rules and
  transfers. No extra app or service account; optional email copies.
- Connect your own [Monita](https://github.com/gigabytegrove/monita) server
  (by Gigabyte Grove) or an ntfy topic to receive the same alerts there.
- Activity log, per-machine agent health and throughput, and dark mode.
- Optional HTTPS between the hub and each agent.

![LANHub recycle bin with restore and delete forever](docs/images/recycle-bin.png)

![LANHub duplicate file finder showing matching files across three computers](docs/images/duplicates.png)

See `docs/AGENT_API.md` for the full hub↔agent wire contract.

## Architecture

- **`gohub/`** — the hub: a single Go program (about 15 MB image) that
  serves the web app you open in a browser. Runs in Docker, or directly on
  a Linux server with the one-line installer (`gohub/install/install-hub.sh`).
- **`gohub/cmd/lanhub-media`** — LANHub Media, an optional second container
  (ffmpeg) that lets the Explorer preview nearly any video.
- **`hub/`** — the previous hub (Laravel + Livewire), kept for reference
  and for upgrading old installs. The Go hub reads its database unchanged.
- **`agent/`** — a small Go service, one per machine you want to browse.
  Compiles to a single static binary (no runtime to install) and runs
  natively (not in Docker) so it has direct access to that machine's
  real filesystem — see `agent/README.md`.

## Requirements

- An x86-64 (Intel/AMD) Linux server for the hub, with either Docker or
  systemd (most Linux distributions; see [the easy way](#the-easy-way-one-command-no-docker)).
- Nothing extra on the machines you want to browse — the agent is a
  single static binary (Windows and Linux, `agent/dist/`).
- Optional: an SMTP account for outgoing mail (inviting other people,
  password resets, emailed login codes). Any provider works. You can use
  LANHub on your own without it by logging in with an authenticator app.

## Setup

### 1. Install the hub

#### The easy way: one command (no Docker)

You need a computer running Linux that stays on (a spare PC, a mini PC or a
server; Ubuntu, Debian, Fedora and most others work, 64-bit Intel/AMD).
Nothing else needs to be installed first.

1. Open a terminal on that computer (or connect to it with SSH).
2. Copy this line, paste it into the terminal, and press **Enter**:

   ```
   curl -fsSL https://github.com/AC3Labs/LANHub/releases/latest/download/install-hub.sh | sudo bash
   ```

   If it asks for a password, type your own login password (nothing shows
   while you type; that's normal) and press **Enter**.
3. Answer its questions. Each one already has a good answer filled in, so
   you can just press **Enter**: the port, whether to turn on video
   previews, and (if your firewall is on) whether to let the other
   computers on your network in.
4. When it says **LANHub is installed and running**, open the address it
   shows (like `http://192.168.1.20:8949`) in a web browser on any computer
   on your network. Enter the **setup code** the installer shows, create your
   admin account, and LANHub walks you
   through setting up an authenticator app on your phone.

That's all. LANHub starts by itself whenever the computer starts. Then go
on to step 2 below to add your computers.

Prefer to download first? Get `install-hub.sh` from the
[latest release](https://github.com/AC3Labs/LANHub/releases/latest) and run
`sudo bash install-hub.sh`.

**Updating:** in LANHub, open **Settings → Updates**, or run the same
command again. Your data and settings are kept, and the database is backed
up first. **Removing:** run it with `--uninstall` on the end
(`... | sudo bash -s -- --uninstall`); it asks whether to keep your data.

<details>
<summary>Details for people who want them</summary>

- **What it does:** downloads the hub and LANHub Media from the latest
  release, checks them against the release's checksums, installs ffmpeg for
  video previews, and starts both as system services. Neither runs as root:
  the hub runs as a `lanhub` user, and LANHub Media (which reads videos with
  ffmpeg) as a separate `lanhub-media` user that can't see the hub's data.
  Both run with systemd's sandboxing turned on.
- **Data:** `/var/lib/lanhub` (database, encryption key). Back this up.
- **Optional settings:** `/etc/lanhub/hub.env` (`APP_URL`, …),
  then `sudo systemctl restart lanhub`.
- **Logs:** `journalctl -u lanhub -f`
- **Admin commands:** `sudo lanhub reset-authenticator EMAIL`,
  `sudo lanhub create-admin -name NAME -email EMAIL -password PASSWORD`
- **Options** (after `sudo bash -s --`): `--yes` (no questions, use the
  defaults), `--port N`, `--no-media`, `--version v0.15.1.0`, `--uninstall`,
  `--uninstall --purge` (also delete the data, without asking).
- If ffmpeg can't be installed from your distribution's packages, the
  installer turns video previews off; install ffmpeg yourself and run it
  again to turn them on.

</details>

#### With Docker

You only need one file, `docker-compose.yml`, and you don't have to edit it.
You don't need to clone this repo, create a `.env` file, or generate any
keys. It starts two containers: the hub, and LANHub Media for video
previews.

**Plain Docker** (any Linux server, x86-64):

```
curl -O https://raw.githubusercontent.com/AC3Labs/LANHub/main/docker-compose.yml
docker compose up -d
```

Then open `http://<your-server's-IP>:8949` in a browser.

**Dokploy, Coolify, Portainer and similar:** create a new Docker Compose
app and paste in the contents of
[`docker-compose.yml`](docker-compose.yml) unchanged. Deploy it, then open
`http://<your-server's-IP>:8949`. To use a domain instead, add it in
your platform's domain settings, pointing at service `hub`, port `8000`.

The first time you open it you'll see a setup screen. It asks for a setup
code, which `docker compose logs hub` shows. Create your account
there and you're logged in as the admin. Every login after that asks for a
one-time code, so it takes you straight to setting up an **authenticator
app**: scan a QR code with Google Authenticator, Microsoft Authenticator,
Authy, 1Password or similar, and type in the code it shows. Save the
recovery codes it gives you in case you lose your phone. Later, set up
outgoing email under **Settings** so you can invite other people.

Everything else is automatic. The database and encryption key are
created on first start and kept in the `hub_data` volume, so they survive
restarts and updates. LANHub works out its own address from however you
reach it: an IP, a hostname, a different port, or a domain with HTTPS
through a reverse proxy. You don't have to configure it anywhere.

(The setup screen only appears on a brand-new install. To add more people
later, use the **Users** page; people can't sign themselves up. To script
this step instead, run `docker compose exec hub /lanhub-hub create-admin -name NAME -email
EMAIL -password PASSWORD`.)

**If it doesn't start:**

- *"port is already allocated"* means another program on your server is
  already using port 8949. In `docker-compose.yml`, change the left-hand
  number under `ports:`, e.g. `"8950:8000"`. Deploy again and browse to
  that port instead.
- *"no matching manifest"* means your server isn't x86-64 (for example a
  Raspberry Pi or other ARM device). Only x86-64 is published right now.
- Anything else: run `docker compose logs hub`. The hub explains what's
  wrong in plain language, either in that log or on the page itself.

### 2. Install an agent on each machine you want to browse

**Windows 10 and 11, nothing to type:** on the computer you want to add, open
LANHub, click **Add a computer**, then **Download for Windows**. Open the file
and click **Yes**. The computer appears in LANHub by itself. Removing it on the
Dashboard uninstalls the agent again. The installer isn't code-signed, so
Windows may warn you (**More info**, then **Run anyway**).

**By hand (Windows or Linux):** choose **Add by hand** on the hub's Dashboard (pick or
generate a token). The form then shows a one-line command that installs
the agent with that token; run it on the machine:

- **Linux (systemd)**, from your normal account (the agent runs as you,
  not root):
  `curl -fsSL http://<hub>:8000/agent/install.sh | sudo bash -s -- --token TOKEN`
- **Windows**, in **Terminal (Admin)** (right-click Start):
  `& ([scriptblock]::Create((irm 'http://<hub>:8000/agent/install.ps1'))) -Token 'TOKEN'`

Add `--port N`/`-Port N` for a port other than 8765, and `--tls`/`-Tls` for
HTTPS with a self-signed certificate. The installer downloads the agent from
your hub, checks it against its SHA-256, and makes sure it runs on the
machine before replacing anything. The **Agents** page shows the same
commands under **Install an agent**.

No hub to download from yet? `agent/install/` has the older installers,
which work from a copy of this repo's `agent/` folder (see
`agent/README.md`).

On Windows 11 with **Smart App Control** turned on, Windows may refuse to
start the agent because it isn't code-signed yet ("An Application Control
policy has blocked this file"). There's no way to allow a single program
while Smart App Control is on; the installer stops and leaves the agent
that's already there as it is.

### Keeping LANHub up to date

Open **Settings → Updates**. **Check for updates** asks GitHub's registry
what's published, and **Update to …** installs it: LANHub downloads the new
hub and LANHub Media from the same images `docker compose pull` uses,
checks every download against its checksum, and restarts. It's back in
about ten seconds; LANHub Media switches over the next time no video is
playing. If a new version doesn't start, LANHub goes back to the version in
its image by itself.

By default LANHub also checks every 6 hours. When there's a new version,
admins see a banner with an **Update now** button, and get an email with an
**Update LANHub** button (once email is set up). Both can be turned off on
the same page.

Pulling new images still works too, and also refreshes the images' system
files (certificates, ffmpeg): `docker compose pull && docker compose up -d`.

#### Updating the agents

Each hub carries the agents that match it, so updating the hub brings new
agents along. The **Agents** page shows each agent's version, and when one
is behind, admins get an **Update agent** button (and **Update all
agents**). The hub sends the agent its new version; the agent checks it,
runs it once to make sure it starts on that machine, swaps it in and
restarts, keeping the old one beside it as `lanhub-agent.old`. It's back in
a few seconds.

Agents only install an update signed with LANHub's release key, which only
exists in this project's build system: the hub passes on a signature it
can't make itself. So someone with an agent's token, or a hub of their own,
can't make your agents run a program of their choosing. Agents also refuse
to go back to an older version.

Agents older than 1.4.0 can't update themselves yet: run the install
command once more on each (no token needed; it keeps its settings). After
that, updates come from the Agents page. Direct transfers need agent 1.3.0
or later on both machines.

### Upgrading from 0.9

0.9 was a different hub (PHP), and its compose file keeps the database in a
volume called `hub_db`. 0.11 reads that database and encryption key
unchanged, so nobody has to set anything up again; they just need copying
into the new volume once. In the folder with your old `docker-compose.yml`:

```
docker compose down                      # stops the old hub; your data stays in its volume
curl -O https://raw.githubusercontent.com/AC3Labs/LANHub/main/docker-compose.yml
docker compose create                    # makes the new containers and volumes, starts nothing
docker run --rm -v "${PWD##*/}_hub_db:/old:ro" -v "${PWD##*/}_hub_data:/new" alpine sh -c \
  'cp /old/database.sqlite /new/ && { [ ! -f /old/.app_key ] || cp /old/.app_key /new/app.key; } && chown -R 65532:65532 /new'
docker compose up -d
```

If your old compose file set `APP_KEY` itself, set the same `APP_KEY` in the
new one. (`docker volume ls` shows the volume names if your project isn't
named after its folder.) Log in as before. The old volume is left alone,
so going back is just restoring the old compose file. Agents from 0.9 keep
working; updating them to 1.2.0 makes seeking in big videos faster.

## Security notes

- This is built for a trusted LAN, not the public internet. Don't expose
  the hub or any agent directly to the internet without putting real
  authentication/network controls in front of them.
- The hub talks to agents over plain HTTP, with a token, unless you
  install the agent with `--tls`/`-Tls` (a self-signed certificate; there's
  no public CA involved). Fine on a home network you trust; turn it on if
  you don't. See `agent/README.md`.
- The browser talks to the hub over plain HTTP too, unless you put it
  behind a reverse proxy with HTTPS.
- The old `ghcr.io/ac3labs/lanhub:latest` image (the previous PHP hub) is no
  longer updated and has known flaws. Move to the `:hub` and `:media` images.
- Agent updates pushed from the hub must be signed with LANHub's release
  key (Ed25519; the public half is built into the agent). Builds of your own
  bundle their agents unsigned, so they can install agents but not push
  updates, unless you make your own key (see Development).
- `/agent/install.sh`, `/agent/install.ps1` and `/agent/download/...` need
  no login, like the public repo they come from; they never contain a
  token.
- Two-factor login is required for every user on every login; there is no
  "remember this device" bypass. Each user picks an authenticator app or
  emailed codes. If someone loses their phone and their recovery codes, an
  admin can run `docker compose exec hub /lanhub-hub reset-authenticator
  their@email` to switch them back to emailed
  codes.

## Development

```
cd gohub
go test ./...
LANHUB_DB=./dev.sqlite go run .   # first start creates the database and app.key beside it
```

Styles are Tailwind, built from the `hub/` config into
`gohub/web/static/app.css`.

The hub image is built from the repo root, since it carries the agents:
`docker build -f gohub/Dockerfile .`. `go run ./cmd/agentbundle` (in
`gohub/`) builds the agents into `gohub/agentbuilds` for a hub you run with
`go run`. To sign them, set `LANHUB_AGENT_SIGNING_KEY` to a base64 Ed25519
seed (the image build takes it as the `agent_signing_key` build secret).
A fork that publishes its own agents puts its own public key in
`updatePublicKey` in `agent/selfupdate.go`.

## License

Free to use, modify, and redistribute (including commercially), as long as
original-author credit and the license notice are kept — see `LICENSE`.
