# Changelog

All notable changes to LANHub are recorded here. Versioned as
`major.minor.patch.build`.

## [1.20.3.0] - 2027-01-01

Fixes from a QA and security review. **Update the hub, LANHub Media and the agents** (Agents page). If you use
Docker Compose, copy the new `MEDIA_SOURCE_ORIGIN` line from `docker-compose.yml` too.

### Your files
- **Mirror sync could delete good files** when a folder couldn't be read or held more than 5,000 files. A run now
  stops unless both sides were listed completely (up to 100,000 files).
- Sync copies each file beside the old one and swaps it in only once it is complete. Uploads and copies on a computer
  do the same, so an interrupted one leaves the existing file as it was.
- A changed file now updates when computers send directly to each other.
- A mirror to Windows no longer deletes a file whose name differs only in capital letters from one just copied.

### Security
- An agent limited with `allowed_roots` can no longer be led outside them through links.
- A sync rule pauses when the person who set it up loses access to either computer, and rules are shown only to
  people who can see both.
- Running the installer again no longer takes over another computer that has the same name, or turns HTTPS off.
- Direct transfers check the source computer's certificate.
- Cookies are marked Secure over HTTPS.
- People who aren't administrators can't point the hub at itself, or their Monita or ntfy connection at an address
  on your network (set `LANHUB_ALLOW_USER_PRIVATE=true` to allow the latter).
- **A new install asks for a setup code** before creating the first account. The installer shows it; with Docker it
  is in `docker compose logs hub`.
- Video preview links stop working when the person loses access, LANHub Media reads only from its hub, and the agent
  and converter limit request sizes and simultaneous work. Both containers now report their health.
- Agent 1.7.2.

## [1.20.2.0] - 2026-12-31

- **Security:** LANHub Media now ships on Alpine 3.24 with its updates applied and ffmpeg 8.1, fixing most of the
  published flaws in the video-preview image. Update both containers.
- Rebuilt the agent programs kept in `agent/dist` with Go 1.27.5, and updated the old PHP hub's packages.
- **Version numbers:** every version since the Go rewrite now starts with 1 (0.20.1.0 is 1.20.1.0).

## [1.20.1.0] - 2026-12-31

- **Security:** built with Go 1.27.5, which fixes published flaws in Go's standard library that the hub and agent
  used. Nothing else changes. Update the hub, then the agents from the Agents page. Agent 1.7.1.

## 1.20.0.0 — 2026-12-30

- **Add a computer without typing anything (Windows 10 and 11).** Download the
  installer from LANHub on that computer, double-click it and click Yes; it
  appears in your machines by itself. The download works for a week, so it can
  be carried to other computers. Agent 1.7.0.
- A computer added this way is followed if your router gives it a new address.
- Removing a computer now uninstalls its agent (Windows, agent 1.7.0 or later,
  while the computer is on). Otherwise LANHub says the agent is still there.

## [1.19.0.0] - 2026-12-29

### Added
- **Built-in notifications.** A bell in the top bar with 30 days of history, and push alerts to phones and
  desktop browsers, even with LANHub closed. No other app or account needed. Turn it on per device under
  Notifications; push needs LANHub to be opened over https (on iPhone and iPad, add it to the Home Screen first).
- Choose what you're told about: computers going offline or coming back, low disk space, sync rules failing or
  conflicting, your transfers failing or finishing after a long run, and new LANHub versions. Optional email copies.
- **Connect Monita:** a button on the Notifications page sends your alerts to your own
  [Monita](https://github.com/gigabytegrove/monita) server too. Sign in once (your password isn't kept) or paste a
  channel token.
- **ntfy is now optional and per person:** connect your own topic on ntfy.sh or your own server, with an access
  token if it needs one.
- Alerts follow machine access: people only hear about computers they can see.

### Changed
- The hub-wide `NTFY_TOPIC` setting is no longer used. If you had it, connect the same topic under Notifications.

## [1.18.0.1] - 2026-12-28

### Fixed
- PDF preview showed a "blocked" page in Edge and Chrome: the preview frame's sandbox stopped the browser's
  PDF viewer. PDFs now open; other files keep the sandboxed frame, so HTML and SVG still can't run scripts.

## [1.18.0.0] - 2026-12-28

### Added
- **Disk usage:** see which folders and files fill a drive, and delete from there.
- **Duplicate finder:** files with the same contents, on one computer or across several. One copy of each
  always stays, and the rest go to the recycle bin.
- **A choice when a name is taken:** Keep both, Replace (the old one goes to the recycle bin) or Skip.
- **Cancel** a transfer between computers from the Transfers box.
- **Pinned folders**, a **Modified** column, and real thumbnails in grid view.

### Fixed
- Uploading a file, or copying one through the hub, could silently write over a file of the same name.

### Changed
- Needs agent 1.6.0 for disk usage, duplicates and small thumbnails.

## [1.17.0.0] - 2026-12-28

### Added
- **Recycle bin and Undo.** Delete now moves items to a recycle bin on that machine; the notice has Undo
  (also Ctrl+Z) for deletes, renames, new folders, and copies and moves on one machine. Each pane has a
  recycle bin button to restore or delete for good. "Delete permanently" is still there, and asks first.
- **Selecting several items** (click, Ctrl, Shift), with copy, cut, paste, delete, drag, and **bulk rename**.
- **Keyboard shortcuts** (press `?`), and Space to preview, stepping through files with the arrows.
- **Tabs** in each pane, saved layouts, and the Explorer reopens as you left it.
- **ZIP files open like folders**; extract all or some, and compress to ZIP.
- **Compare** two panes' folders, with or without subfolders.
- "Search everywhere" uses the agents' new file-name index.

### Changed
- An agent limited to certain folders now lists those folders as its drives (before, it offered `/` or `C:\\`,
  refused to open it, and failed "search everywhere").
- Big folders show 500 rows at a time. A slow reply for a folder you've left no longer replaces the one shown.
- Needs agent 1.5.0 for the recycle bin, ZIP folders and the index. Older agents keep working; Delete asks
  before deleting permanently.

## [1.16.0.0] - 2026-12-28

### Added
- Agent 1.5.0: a recycle bin (`/api/trash`), ZIP files as folders (`/api/zip/...`) and a file-name index for
  "search everywhere". Deleted items are kept 30 days (`trash_days` in config.json); `search_index: false`
  turns the index off. **Agents need updating** for these.

## [1.15.1.3] - 2026-12-26

### Security
- Windows installers now lock `C:\LANHub-Agent` to SYSTEM and Administrators. Before, any signed-in user or
  program could read the agent token or replace the agent, which runs as SYSTEM. **Already installed? Run the
  install command again** (agent self-update doesn't change folder permissions).
- The manual Windows installer limits its firewall rule to the local network, like the one-line installer.

## [1.15.1.2] - 2026-12-10

### Fixed
- Pressing Enter on the login-code page sent a new code instead of
  checking the one you typed, and the new code replaced it, so it looked
  as if codes didn't work. Enter (or a phone's Go key) now always means
  Verify; "Resend code" only sends a new code when you click it.
- Emailed codes no longer have a dash (`KM7Q4XPR9B`), so a double-click
  selects the whole code for copy and paste. Spaces, a dash and lowercase
  are still accepted if typed.

## [1.15.1.1] - 2026-12-09

### Fixed
- Emailed login codes often didn't work when copied or typed. They had
  symbols in them (`! @ # $ % & * - _ + ?`): double-clicking the code in an
  email selected only part of it, phone keyboards hide symbols, and `-`/`_`
  and `*`/`+` are easy to mix up. Codes are now letters and digits only
  (no look-alikes such as 0/O or 1/I/L), shown as two groups like
  `KM7Q4-XPR9B`. Spaces, the dash and lowercase are all accepted. Same for
  Docker and non-Docker installs.

## [1.15.1.0] - 2026-12-08

### Changed
- The installer now walks you through the install, like setting up
  WordPress: it explains what it's about to do, asks a few plain questions
  (each with a good answer already filled in, so pressing Enter is enough),
  shows a summary, and then does everything by itself. It works the same
  when pasted as one line (`curl ... | sudo bash`) or run from a downloaded
  file (`sudo bash install-hub.sh`).
  - **Port:** suggests a free one; if the one you type is in use, it says
    so and suggests another.
  - **Video previews:** asks whether to turn them on, and installs ffmpeg
    itself.
  - **Firewall:** if the server's firewall (ufw or firewalld) is on, offers
    to let the computers on your network reach LANHub, and does it.
  - **Finish:** shows the exact address to open in a browser, where you
    create your admin account, and what to do next (add your computers).
- Run without `sudo` from a downloaded file, it asks for the administrator
  password and carries on, instead of stopping. Pasted without `sudo`, it
  shows the exact line to copy instead.
- If `curl` is missing, the installer installs it.
- Running it again on a server that already has LANHub asks one question,
  "Update LANHub now?", and keeps everything else as it was.
- `--uninstall` asks before removing anything, then asks separately whether
  to delete your data (the answer is no unless you say yes).
- Messages are in plain language, with a check mark for each step that
  worked and, when something goes wrong, what to do about it.
- `--yes` skips every question and uses the defaults, for scripts.
- README: installing is now step by step for someone new to Linux, with the
  one-line install first and Docker second.

## [1.15.0.1] - 2026-12-08

Security fixes from a review of 1.15.0.0 before its release. They only
affect installs without Docker; 1.15.0.0 was never published, so no
existing install is affected.

### Security
- The installer could be used to take over the server. It runs as root and
  created folders, copied the database backup and removed old backups
  inside `/var/lib/lanhub`, which the hub's own user owns. Someone who had
  broken into the hub could replace a folder there with a link to a system
  folder (for example `/etc`), and the next install or update would have
  handed that folder to the hub's user. Root now only creates the top-level
  folders; everything inside them runs as the service's own user, and links
  are never followed when backing up.
- LANHub Media ran as the same user as the hub. ffmpeg reads videos from
  every connected machine, so a booby-trapped video that broke ffmpeg could
  have read the hub's database and encryption key, and with them every
  agent's token. Media now runs as a separate `lanhub-media` user with its
  own folder (`/var/lib/lanhub-media`) and can't read the hub's data, the
  same separation the Docker containers have. The hub creates the shared
  Media secret readable by that user's group (0640); Docker installs are
  unaffected.
- Both services run with much tighter systemd sandboxing: no extra
  permissions, private devices for the hub, a limited set of system calls,
  restricted network types, protected kernel settings, and private files by
  default (`systemd-analyze security`: hub 1.7, Media 3.3, both "OK").
- Downloads are HTTPS only, including GitHub's redirect to its download
  server, so a redirect can't downgrade them to plain HTTP.
- The release workflow only builds real version tags that exist in the
  repository, and no longer forces each release to be marked Latest, so
  re-running an old tag can't send new installs an older version.

### Fixed
- Installing on a port below 1024 (such as 80) failed, because the hub had
  no permission to use it. It now gets that one permission, and only then.

## [1.15.0.0] - 2026-12-08

### Added
- Install the hub without Docker. On a Linux server with systemd (Ubuntu,
  Debian, Fedora and most others), one command installs it as a service:
  `curl -fsSL https://github.com/AC3Labs/LANHub/releases/latest/download/install-hub.sh | sudo bash`.
  It downloads the hub and LANHub Media from the latest release, checks
  them against the release's checksums, installs ffmpeg for video
  previews, creates a `lanhub` user, keeps data in `/var/lib/lanhub` and
  your settings in `/etc/lanhub/hub.env`, and starts both as services that
  come back after a reboot. Then open `http://<server>:8949` and create
  your account, the same as with Docker.
- Running the install command again updates LANHub. It backs up the
  database first (keeping the newest five in `/var/lib/lanhub/backups`),
  keeps your port and settings, and won't install an older version over a
  newer one unless you add `--force`.
- Installer options: `--port N`, `--no-media` (skip LANHub Media and
  ffmpeg), `--version vX` (a specific release), `--uninstall` (keeps your
  data) and `--uninstall --purge` (removes everything). It stops with a
  clear message if the port is taken, it isn't run as root, the server
  isn't x86-64 or doesn't use systemd, or a download doesn't match its
  checksum, and changes nothing in those cases.
- `sudo lanhub ...` runs the admin commands (`create-admin`,
  `reset-authenticator`, `check-mail`) as the hub's user with its settings.
- Settings → Updates works on these installs too: it downloads the new
  hub and LANHub Media, restarts into them, and goes back to the installed
  version by itself if the new one doesn't start. The page explains
  updating without mentioning Docker.
- Each new version now appears on LANHub's GitHub Releases page with the
  installer and the programs it downloads. This happens automatically when
  a version is published; there's nothing for you to set up or edit.
- README: a "Without Docker" section.

### Fixed
- Running an admin command (create-admin, reset-authenticator, check-mail)
  after an update from Settings → Updates counted as a failed start of the
  new version, so three of them made the hub go back to the old one.

## [1.14.1.1] - 2026-12-03

### Fixed
- The published hub image now carries agents signed with LANHub's release key,
  so hubs can push agent updates. The image build reuses cached steps, and a
  build secret doesn't count as a change, so the build after the key was added
  reused the old unsigned agents. The signing step now also gets a fingerprint
  of the key (a hash, not the key), so adding or changing the key re-signs them.
- "Publish hub images" can be started by hand (Run workflow).

## [1.14.1.0] - 2026-12-01

Security fixes from the 2026-12-01 audit.

### Fixed
- The hub pins each agent's TLS certificate. Agents use self-signed
  certificates, so the hub couldn't check them and a device on the LAN could
  pose as an agent and collect its token. Now the hub remembers the
  certificate the first time it connects (trust on first use, like SSH) and
  refuses a different one before sending the token. Re-entering the agent's
  token on the machine's settings (or changing its address, port or https
  setting) accepts a new certificate. Only matters for machines with TLS on.
  Tests: TestAgentCertificateIsPinned, TestSavingMachineWithTokenForgetsCertificate.
- Agent 1.4.1 checks the token in constant time (it compared with `!=`).

## [1.14.0.0] - 2026-10-21

### Added
- Agent updates from the Agents page. Each hub carries the agents that
  match it; when an agent is behind, admins get **Update agent** (and
  **Update all agents**). The agent checks the new version, runs it once to
  make sure it starts on that machine, swaps it in and restarts, keeping
  the old one as `lanhub-agent.old`. Agents only accept updates signed
  with LANHub's release key, and never an older version, so an agent's
  token or another hub can't make an agent run something else.
- One-line agent installs: Add Machine shows a command (Linux and Windows)
  that downloads the agent from the hub, checks it, sets the token and
  installs the service. The Agents page has them too, under **Install an
  agent**. Run again, they update an agent and keep its settings.
- Agent 1.4.0: `POST /api/self-update`, and `version`, `configure` and
  `has-token` commands for installers. Its health check also reports the
  machine's architecture. It reads a `config.json` saved with a byte-order
  mark (Windows PowerShell 5.1 does that).

### Changed
- The hub image is built from the repo root (`docker build -f
  gohub/Dockerfile .`), since it now includes the agents. Go 1.27.3 (security
  fixes in the standard library).
- Agents older than 1.4.0 need the install command once more; after that
  they update from the hub.

## [1.13.0.0] - 2026-10-19

### Added
- Direct transfers: copying or moving between two machines now goes
  straight from one agent to the other instead of through the hub, so it
  runs at the speed of the two machines' own network links and the hub
  stays idle. Each file is checked with a SHA-256 checksum on both ends
  before it gets its real name; until then it's a hidden partial file, and
  a dropped connection resumes where it stopped. Both agents need to be
  1.3.0 or later; with an older agent, or if one machine can't reach the
  other, LANHub relays through the hub as before.
- Agent 1.3.0: the endpoints for direct transfers (see
  `docs/AGENT_API.md`). It works with older hubs too.
- The Agents page shows each agent's version and whether it can do direct
  transfers.

### Changed
- The Agents page opens straight away and then checks each agent, with a
  "Checking…" badge on each card until its agent answers. Before, the page
  waited for every agent (up to 3 s for one that was asleep).

## [1.12.0.0] - 2026-10-19

### Added
- Updates from the web page. Settings has two tabs now: Email (the mail
  settings) and Updates. Updates shows the hub's and LANHub Media's
  versions and what's published, with Check for updates and Update to …
  buttons and the release notes for what's new.
- Installing an update downloads the new hub and LANHub Media from the
  published images (no Docker access needed), checks every download
  against its checksum and that the programs run and report the right
  version, then restarts in place in a few seconds. LANHub Media switches
  over when no video is playing. A new version that doesn't start three
  times in a row is set aside and LANHub goes back to the version in its
  image by itself.
- Update alerts: LANHub checks every 6 hours. Admins see a banner with an
  Update now button, and get one email per new version with an Update
  LANHub button (and an ntfy push, when that's set up). Both can be turned
  off.
- The published images carry their version and commit as labels.

### Fixed
- Logging in now returns you to the page you were trying to open (like
  the link in an update email) instead of always going to the dashboard.

## [1.11.0.1] - 2026-10-19

### Changed
- The hub and LANHub Media are published as ready-made images,
  `ghcr.io/ac3labs/lanhub:hub` and `ghcr.io/ac3labs/lanhub:media`, and
  `docker-compose.yml` uses them. `:latest` stays the last 0.9 image so
  existing 0.9 installs don't change under them.
- README: "Upgrading from 0.9" (copy the database and key into the new
  volume once; tested on a real 0.9 install), corrected agent install steps
  (the token goes in the installed config.json), notes on Windows Smart App
  Control and on plain-HTTP connections.

### Fixed
- The ntfy "update pushed" reminder looked at the old hub's folder, and
  missed pushes of more than one commit.

## [1.11.0.0] - 2026-10-18

### Added
- A brand-new install of the Go hub works from nothing: on first start it
  creates the database, an encryption key (kept beside the database) and
  the secret LANHub Media uses, then opens the setup screen. Nothing to
  generate or paste in.
- `docker-compose.yml` now runs the Go hub plus LANHub Media, which picks up
  that secret by itself. Graphics-chip video conversion is two lines to
  uncomment. `PORT` works as before.

### Fixed
- Windows agent installer: it failed to run at all in Windows PowerShell
  5.1 (the version built into Windows), because of non-ASCII dashes in the
  script. It's plain ASCII now.
- Windows agent installer: run without Administrator it half-installed and
  then failed with "Access is denied"; it now stops at once and says how
  to run it as Administrator.

## [1.10.0.1] - 2026-10-18

### Changed
- Dashboard: machine rows line up in fixed columns, whatever the machine
  name's length, with the most room given to the computer name. Long names
  show in full on hover.

## [1.10.0.0] - 2026-10-18

### Changed
- LANHub's hub is now a single Go program instead of the PHP (Laravel)
  app. Same database, same passwords, same login codes and authenticator
  apps, same agents: nothing to set up again. The image is 21 MB instead
  of 883 MB and uses about 10 MB of memory instead of about 90.
- Copies between machines stream straight from one agent to the other
  through the hub instead of being saved to the hub's disk first, and every
  file's size is checked on arrival. Measured: 1 GiB in 101 s instead of
  194 s on the same 100 Mb/s hub.
- Pages stay fast while big files are downloading (they used to wait for
  one of six PHP workers).
- "Search everywhere" searches all machines at the same time and no longer
  lists files twice when one drive is inside another.
- Activity opens instantly with a filter bar (machine, method, status) and
  only loads when asked; routine background checks are hidden unless
  wanted. Each row shows the file and the folder it was in, and who asked.

### Added
- LANHub Media, a separate container that lets the Explorer preview nearly
  any video: files the browser can play are streamed as they are; others
  are repackaged, or converted on the GPU when one is available, only as
  much as needed and stopped as soon as the preview closes. A LANHub player
  with seeking, volume and full screen.
- Image previews fit the window. Audio files play in the preview.
- `check-mail` command to test the mail settings without sending anything.
- Agent 1.2.0: downloads and previews can be read in parts (HTTP Range),
  so videos seek instantly and LANHub Media reads only what it needs;
  `/api/health` lists the agent's features. Older agents still work (the
  hub reads past the skipped part itself).

### Fixed
- Explorer breadcrumbs on Linux machines pointed at the wrong folders.
- Previews are sandboxed, so an SVG or HTML file can't run scripts as the
  hub even when opened directly.
- Dropping onto a machine that's only showing its drive list no longer
  aims at the top of the system drive; it asks for a folder instead.

## [0.9.3.0] - 2026-10-17

### Fixed
- Downloading a file from Explorer to your browser no longer fails on large
  files. The hub loaded the whole file into memory and packed it into the
  page's reply, so anything over about 30 MB ran out of PHP's 128 MB limit
  and failed (a 50 MB file did). Download is now an ordinary browser
  download that the hub streams straight through from the agent, so you
  get the browser's progress bar and cancel button, and memory stays flat
  (a 500 MB file used about 55 MB on the hub). Previews stream the same way.
- An interrupted download now shows as failed in the browser instead of
  being saved as a shorter file, and cancelling stops the transfer from
  the agent straight away.
- Downloads and previews no longer give up after 15 seconds; they only give
  up if no data arrives for a minute. An agent that can't be reached now
  shows a clear error page.

## [0.9.2.1] - 2026-10-11

### Fixed
- Large files can now be copied and moved between machines. The hub read
  each relayed file entirely into memory, and anything bigger than roughly
  50-60 MB exceeded PHP's 128 MB limit and crashed the background worker
  mid-transfer (a 98 MB zip did exactly that). Files now download straight
  to a temporary file on the hub's disk, then upload from there, so memory
  use stays flat whatever the size. Sync rules use the same relay and get
  the same fix.
- Cross-machine transfers no longer give up after 15 seconds. That limit
  is meant for quick API calls and applied to the whole file transfer too,
  which would cut off a large file on a slow link. File transfers now have
  no overall time limit and only give up if they stall (under 1 KB/s for a
  minute).
- A transfer whose background worker crashed or was restarted stayed
  "downloading" forever and showed "1 transfer in progress" on the Agents
  page. It is now marked as failed with a message saying nothing was
  deleted.

## [0.9.2.0] - 2026-10-11

### Fixed
- Folders can now be moved and copied, not just files. Dragging a folder to
  another machine always failed with "... is not a file," because the
  cross-machine relay downloaded a single file. It now recreates the whole
  folder on the destination, including subfolders and empty folders, and
  relays it file by file. A folder move only deletes the original after
  every file has arrived, so a failure partway through never loses data.
  A folder isn't merged into an existing one with the same name.
- Moving a file or folder between drives on the same machine (for example
  D:\ to C:\, or between two mounted disks on Linux) failed, because the
  agent's move is an OS rename, which can't cross drives. The hub now falls
  back to copy-then-delete, as native file managers do. No agent update is
  needed.
- Dropping a folder into itself or one of its own subfolders is refused
  with a clear message instead of being attempted.

### Changed
- Text inside form fields and buttons is now black. In dark mode, typed text
  in fields (and in dropdowns, text areas, and the Explorer rename and search
  boxes) turned near-white on a white box and was almost unreadable. Fields
  now always show black text on white in both themes. Placeholder hints
  stay grey. Filled buttons (gold primary, red danger) use black text, and
  outlined buttons are white with black text. Icon-only buttons, menu items,
  and text-style links like "Cancel" are unchanged, since they sit directly
  on the dark background.

## [0.9.1.0] - 2026-10-11

### Fixed
- Profile page cards used Breeze's default `bg-white`/`dark:bg-gray-800`,
  which rendered navy blue in dark mode instead of LANHub's stone/tan
  palette. They now use the same card style as every other page
  (`bg-paper`, soft shadow, stone border).

## [0.9.0.0] - 2026-10-11

Pull it, start it, and it works — no Docker knowledge, no edits to the
compose file.

### Added
- Log in with an authenticator app (Google Authenticator, Microsoft
  Authenticator, Authy, 1Password, or any TOTP app) instead of an emailed
  code. Set it up from the Profile page by scanning a QR code; you get 8
  one-time recovery codes for a lost phone. Users with an app set up are
  asked for its 6-digit code at login (each code works once) and can still
  choose "Email me a code instead" when email is configured.
- The setup wizard now sends the new admin straight to authenticator setup.
  Before, a fresh install with no email configured locked its admin out on
  their first logout, because the login code only went to the server log.
- A "Before you log out" banner appears for anyone who has no way to get a
  login code (no authenticator app, and email not set up).
- `php artisan lanhub:reset-authenticator {email}` removes someone's
  authenticator app if they lose their phone and their recovery codes.
- A "Hub address" setting on the Settings page, used for links in invite
  and password-reset emails. It's filled in automatically from the address
  the admin uses during setup (or on their next login for existing
  installs).

### Fixed
- A fresh install sent every browser to `http://localhost:8000/...` unless
  `APP_URL` was edited by hand, so pages failed to load or showed no styling
  on any other computer. This is what broke a real Dokploy deployment. The
  hub now works out its own address from each request: IP, hostname, port,
  or a reverse proxy's domain and HTTPS (Dokploy, Traefik, Caddy, nginx).
  The root cause was Debian nginx 1.26's `fastcgi_params` setting
  `HTTP_HOST` to `$host`, which drops the port. The nginx config now passes
  the real `Host` header through.
- Links in password-reset and invite emails are never built from the
  request's Host header, so a forged header can't get a link to someone
  else's server emailed to a user.

### Changed
- The default port in `docker-compose.yml` is now `8949` instead of `8000`.
  Port 8000 is often already taken (Portainer and others), which made Docker
  fail with "port is already allocated."
- `APP_URL` is optional. A deliberately set address still overrides the
  automatic one; the old `http://localhost...` placeholder is ignored.
- The README install steps were rewritten for people new to Docker, and now
  cover Dokploy/Coolify/Portainer and common error messages.

## [0.8.2.0] - 2026-09-20

### Fixed
- The dark mode toggle in the top nav could show the wrong position
  (knob on the light side) right after navigating to a page via
  wire:navigate, even though the page itself was correctly dark-themed.
  wire:navigate replaces the toggle's DOM node with a fresh server
  render — which never carries the client-only "dark" class — a moment
  before the theme gets reapplied, so the toggle's one-time initial read
  could catch it in that in-between state. It now re-reads its state on
  every navigation instead of only once.

## [0.8.1.0] - 2026-09-20

### Fixed
- The published Docker image now enables OPcache and caches config,
  routes, and compiled views at container start, instead of PHP
  re-parsing every source file from disk on every single request. This
  had been invisible on fast hardware but made the hub noticeably
  sluggish on slower machines.
- Agent HTTP calls now fail fast (3s connect timeout) instead of hanging
  for up to 15s each. Dashboard's machine-status and network-speed
  polling calls several endpoints per machine, sequentially, on every
  page load and every `wire:poll` tick — a single asleep, firewalled, or
  otherwise unreachable machine could turn that into tens of seconds of
  hang per poll, and a few unreachable machines together could tie up
  every php-fpm worker and make the whole hub feel unusable, even though
  nothing was actually broken.

## [0.8.0.0] - 2026-09-14

### Added
- A fresh install (zero users) now shows an in-browser setup wizard at
  `/` and `/login` to create the first admin account, instead of
  requiring `php artisan lanhub:create-admin` from the command line.
  Creating the account logs you straight in (no emailed 2FA code, since
  SMTP isn't configured yet) and lands on Settings to configure outgoing
  mail next. The wizard only ever appears once — on a genuinely fresh
  install with zero users; afterward, adding people goes through the
  Users page instead, since self-registration is deliberately disabled.

### Changed
- The CLI admin-creation command still works as a scriptable
  alternative to the wizard, for anyone who wants to automate first-run
  setup instead of using the browser.

## [0.7.0.0] - 2026-09-14

### Added
- Dashboard and Machines are now one page: an accordion list per machine.
  Collapsed, each row shows name, computer name, OS (with a real
  Windows/Linux logo), LAN IP, and status; expanded, it shows full
  detail, storage, and three live speed gauges (upstream, downstream,
  average).
- The gauges are genuinely live now, not derived from file-transfer
  history — a new agent endpoint (`GET /api/netstats`, agent v1.1.0)
  reports each machine's real network-interface byte counters, and the
  hub samples it every few seconds to compute an actual current speed.

### Changed
- The Docker install no longer needs a `.env` file or a manual
  `key:generate` step — `docker compose up -d` is enough on its own.
  `APP_KEY` is generated automatically on first boot and persisted in
  the same volume as the database, so it survives restarts and image
  updates without any action from the user. Setting `APP_KEY` (or any
  other Laravel env var) directly in `docker-compose.yml`'s
  `environment:` block now just works, as expected.
- `/machines` now redirects to `/dashboard` (the pages were merged); the
  separate "Machines" nav link was removed.

## [0.6.1.0] - 2026-09-14

### Fixed
- The previous fix for the APP_KEY restart-loop only made the crash
  message clearer — it didn't stop the loop itself. Reproduced this for
  real: a fresh `docker compose up` with the last fix still restart-
  looped forever whenever the bind-mounted `.env` genuinely can't be
  written to (confirmed reproducible, not a one-host fluke). The
  container now stays up and serves a plain setup-instructions page on
  its own port instead of exiting — `docker ps` shows the real state
  (Up, not Restarting), and the actual problem is visible just by
  loading the page. Same treatment for a missing `.env` file entirely.

## [0.6.0.0] - 2026-09-14

### Fixed
- Reported by a real deployer: the container crash-looped forever on
  first deploy if `APP_KEY` was never manually generated, and nginx's
  listen port was hardcoded to 8000 regardless of any port configured
  on the deploy platform (broke on Dokploy, which routes to a specific
  container-internal port). The entrypoint now tries to generate
  `APP_KEY` itself via Laravel's own file-writing (falls back to the
  old clear-instructions-then-exit behavior only if the `.env` mount
  truly isn't writable, which does happen on some hosts), and nginx's
  port is now driven by a `PORT` environment variable (default 8000)
  instead of being baked into the image.

## [0.5.9.0] - 2026-09-14

### Fixed
- Right-clicking a file/folder in Explorer opened its context menu
  anchored to the row's kebab-menu button (CSS `absolute`), not the
  cursor — on a wide row or a pane near the screen edge, the menu could
  render off-screen entirely. It's now `fixed`-positioned at the actual
  click/right-click coordinates (clamped to stay on-screen), which also
  stops it from being clipped by a scrolled pane's overflow.

## [0.5.8.0] - 2026-09-14

### Changed
- Cross-machine search now shows real per-machine progress ("Searching
  Desktop-02…") instead of one opaque spinner for the whole run.
  `searchEverywhere()` was split into `startGlobalSearch()` (builds the
  queue) and `searchNextMachine()` (searches one machine), driven by a
  browser-side loop that awaits one real Livewire round-trip per
  machine — the label reflects an actual in-flight request to that
  machine, not a client-side timer, and a slow/unresponsive machine
  visibly takes longer instead of being hidden behind a generic spinner.

## [0.5.7.0] - 2026-09-14

### Fixed
- Cross-machine search ("Search for a file on any machine connected to
  LANHub") had no visual indicator while it was running, which can take
  a few seconds since it queries every drive on every accessible
  machine — looked like it wasn't working at all. Now shows a spinning
  icon and "Searching…" text, and disables the input until it finishes.

## [0.5.6.0] - 2026-09-14

### Fixed
- The transfer queue panel (bottom-right floating widget) had no way to
  close it — added a dismiss button. Also fixed the real reason a
  finished cross-machine transfer could sit there for up to 10 minutes
  regardless of status: Carbon 3 changed `diffInSeconds()`/etc. to
  return a signed result (negative when the argument is in the past),
  so an un-`abs()`'d `< 30` age check was always true for anything
  already in the past. Same-machine transfers had this exact bug too
  (never actually expired from the panel by age, just relied on status).

## [0.5.5.0] - 2026-09-14

### Fixed
- `docker-compose.yml` used `build: ./hub`, which only works if the
  whole repo is already checked out next to the compose file — broke
  outright on Dokploy (reported: "unable to prepare context... not
  found") and would break equally on Portainer/Coolify/any platform
  that only fetches the compose file itself. `.github/workflows/
  publish-image.yml` now publishes the hub's image to
  `ghcr.io/ac3labs/lanhub` on every push to `main` that touches `hub/`,
  and `docker-compose.yml` pulls that instead of building locally — a
  root-level `.env.example` replaces the old `hub/.env.example`
  reference for this flow.

## [0.5.4.0] - 2026-09-13

### Changed
- 2FA login codes are still 10 characters but now draw from letters,
  digits, and a handful of special characters instead of alphanumeric
  only — deliberately excludes lookalike characters (0/O, 1/I/L) and
  anything awkward to type or read in an email (backtick, quotes,
  backslash).

## [0.5.3.0] - 2026-09-13

### Fixed
- Dark mode no longer reverts to light when navigating between pages.
  `wire:navigate` swaps in fresh server-rendered HTML (which never carries
  a `dark` class, since the theme is applied client-side only) without
  re-running unchanged inline `<script>` tags, so the one-time theme
  script never fired again after the first page load. Now reapplied on
  every `livewire:navigated` event, in both the authenticated and guest
  layouts.

## [0.5.2.0] - 2026-09-13

### Fixed
- Cross-machine search now lists which machines it couldn't search and
  why, instead of silently omitting them. Found because every deployed
  agent was still running a version from before `/api/search` existed —
  each one returned a 404 that was being swallowed the same way as a
  genuinely offline machine, so a real file went unfound with no
  indication anything was wrong. All four running agents were updated to
  the current `agent.py`.

## [0.5.1.0] - 2026-09-13

### Added
- Cross-machine search in the Explorer toolbar ("Search every machine…"):
  queries every machine the user has access to (all drives on each),
  aggregates results into one flat list showing which machine each match
  is on, and clicking a result opens/reuses a pane for that machine
  navigated to the containing folder. Complements the existing per-pane
  "search this folder" box, which only ever covered one already-open
  machine. A machine that's offline or errors is skipped rather than
  failing the whole search (see 0.5.2.0 below for surfacing which ones).

### Removed
- Network Map page (`/network-map`) — the hub-and-spoke diagram didn't
  convey anything the Machines list didn't already show, since machines
  only ever connect to the hub, never to each other.

## [0.5.0.0] - 2026-09-13

Invite-only multi-user access, email-based two-factor login, and a
cleaned-up auth surface — replaces Breeze's self-registration model
entirely.

### Added
- `is_admin` flag on `User`. Only admins see the new Users page
  (`/users`) and can invite people, resend invites, grant/revoke admin,
  and delete users. Existing users are backfilled as admins on upgrade.
- Invite flow: an admin invites by name+email, which creates the user
  with an unusable password and emails a "set your password" link
  (`invite_token`, expires in 7 days — same pattern as this project's
  sibling Helpdesk codebase's staff onboarding). New public
  `/set-password/{token}` page activates the account.
- Email-based 2FA on every login: `LoginForm::authenticate()` now
  validates credentials without logging in (`Auth::validate()`, not
  `Auth::attempt()`), emails a 10-character alphanumeric code (hashed,
  10-minute expiry), and only calls `Auth::login()` after a new
  `/verify-2fa` page confirms it. Rate-limited on both login and code
  verification.
- Root route (`/`) now redirects — `dashboard` if logged in, `login`
  otherwise — replacing the static Breeze welcome page.
- Branded transactional emails (`resources/views/emails/`) for
  invitations, 2FA codes, and password resets — the latter replaces
  Laravel's default generic notification via a custom
  `ResetPasswordNotification`.

### Removed
- Self-registration (`/register`), `/confirm-password`, `/verify-email`
  and their Breeze scaffold pages/controller — this is an invite-only
  tool, and 2FA-on-every-login plus the emailed set-password link make
  separate email verification redundant.
- `resources/views/welcome.blade.php` and its orphaned navigation
  component.

### Security
- `App\Livewire\Users\Index::mount()` independently re-checks
  `is_admin` — the `admin` route middleware alone doesn't protect this
  component's individual actions (`invite`/`toggleAdmin`/`delete`),
  since those run through Livewire's separate AJAX update endpoint, not
  the original page route.

## [0.4.0.0] - 2026-09-12

Visual features — fourth and final milestone of the GitHub-release
feature set (search, transfer queue, sync rules, previews, access
control, disk-space/activity monitoring, and now the visual layer all
shipped).

### Added
- Dark mode: every color token (`paper`/`stone`/`tan` in
  `tailwind.config.js`) now resolves through a CSS custom property (see
  `resources/css/app.css`), re-pointed under a `.dark` class — no
  per-view changes needed. Toggle button in the nav, persisted to
  `localStorage`, applied before first paint to avoid a flash of the
  wrong theme.
- Thumbnails in the Explorer grid view: image files render a real
  thumbnail (via the existing preview endpoint, lazy-loaded) instead of
  the generic file icon.
- Network Map page (`/network-map`): a simple hub-and-spoke SVG diagram
  of every accessible machine, colored by its machine color, dashed/
  dimmed when offline.
- Drag-and-drop polish: a custom canvas-rendered drag ghost (filename
  pill) instead of the browser's default row screenshot, and drop-target
  highlights now tint with the destination pane's machine color instead
  of a fixed color.
- Per-machine color consistency: the Sync Rules list now shows the same
  color dot used everywhere else (Explorer panes, Transfers panel,
  Network Map) next to each rule's source/destination machine.

### Fixed
- The active nav-link's text was unreadable in dark mode (dark text on a
  light, theme-invariant tan background) — switched to a dark-tan text
  color that stays readable against that same pill in both themes.

## [0.3.0.0] - 2026-09-12

Transfer queue UI, sync rules, file preview, and search — third milestone
toward the GitHub-release feature set.

### Added
- Transfer queue panel: a floating widget (mounted globally) showing
  progress for both same-machine transfer-queue jobs (agent-side, byte
  progress) and cross-machine relays (hub-side, phase progress —
  queued/downloading/uploading/done).
- Cross-machine drag/drop now runs on the queue (`App\Jobs
  \RelayTransferJob`, backed by a new `relay_transfers` table) instead of
  blocking the Livewire request for the whole transfer. Requires a queue
  worker running — `docker-entrypoint.sh` now starts one alongside the
  existing scheduler loop.
- Sync Rules page (`/sync-rules`): one-way or mirror sync between a
  folder on one machine and a folder on another, on an interval. Diffs
  full directory trees via a new `AgentClient::listFilesRecursive()`
  (bounded, no index). Never overwrites/deletes a destination file that
  changed since it was scanned — flags the rule with a conflict instead
  of clobbering it. Runs via `sync:run-rules`, scheduled every minute.
- File preview: agent gained `GET /api/preview` — images and PDFs stream
  inline, everything else (including e.g. `.html`) is always served as
  `text/plain`, never as a type a browser would execute, since it's
  proxied through the hub's own origin. Hub adds a `PreviewController`
  route and an Explorer context-menu "Preview" action opening a
  sandboxed `<iframe>` modal.
- Cross-machine/whole-tree search: agent gained `GET /api/search`
  (bounded recursive filename search); Explorer gained a per-pane search
  box.

### Tests
- `RelayTransferTest`, `RunSyncRulesTest`, `PreviewControllerTest`,
  `ExplorerSearchTest`.

## [0.2.0.0] - 2026-09-12

Hub-side access control, HTTPS wiring, disk-space alerting, and an
activity log — second milestone toward the GitHub-release feature set.

### Added
- Per-machine access control: `machine_user` pivot with a `read_only`/
  `full` role per user, enforced in both `Machines\Index` (own the
  machine record, manage sharing) and `Explorer\Index` (browse/act on
  files). Existing users are backfilled with full access to every
  existing machine on upgrade so nobody is locked out.
- `Machines\Index` gained a "Shared with" picker per machine.
- `AgentClient` now actually honors `Machine.use_tls`, skipping cert
  verification only for a private/loopback host (never a public one).
- `App\Services\NtfyClient` — extracted from `CheckMachineHealth` so
  other alerts (disk space, and later sync/transfer failures) share one
  implementation instead of duplicating the ntfy.sh HTTP call.
- `machines:check-disk-space` (scheduled every 15 minutes): records a
  `disk_readings` row per machine and alerts via ntfy on the transition
  into <10% free space (mirrors the existing online/offline alerting
  pattern), pruning readings older than 30 days.
- Activity page (`/activity`): merges every accessible machine's own
  request log (via the agent's new `GET /api/activity`) into one feed,
  filterable by machine. No hub-side duplicate of this data is kept.

### Tests
- `MachineAccessControlTest`, `CheckDiskSpaceTest`, `ActivityPageTest`,
  plus an updated `ExplorerSmokeTest` covering the new access-control
  behavior.

## [0.1.0.0] - 2026-09-12

Agent foundations for the GitHub-release feature set (search, transfer
queue, throttling, HTTPS, activity log) — first of several planned
milestones building toward a public release.

### Added
- `agent/agent.py`:
  - `GET /api/search` — bounded recursive filename search (depth/result/
    timeout caps), no index, matches the agent's existing "always live"
    philosophy.
  - Transfer queue (`POST /api/transfers`, `GET /api/transfers`,
    `GET /api/transfers/{id}`) — background copy/move with byte-level
    progress, for anything too large to block a request on.
  - `GET /api/activity` — reads the agent's own request log back as a
    structured audit trail.
  - Chunked, optionally throttled (`throttle_kbps` in `config.json`)
    download/upload/transfer streaming.
  - HTTPS support (`cert_file`/`key_file` in `config.json`); both install
    scripts gained a `--tls`/`-Tls` flag to generate a self-signed cert.
- `docs/AGENT_API.md` updated for every new endpoint and config field.

### Fixed
- Agent error responses now return `{"message": "..."}` as documented —
  previously FastAPI's default handler returned `{"detail": "..."}`,
  which the hub's `AgentClient` silently never read, so every failure
  showed a generic fallback message instead of the real reason.
- `agent/README.md`'s Windows install step described the older Scheduled
  Task approach; corrected to reflect the current NSSM-based service
  install.

## [0.0.0.0] - 2026-09-07

Initial scaffold.

### Added
- `hub/` — Laravel 13 + Livewire 3 web app with Breeze auth, styled in a
  white/grey/light-tan palette.
- `agent/` — Python (FastAPI) agent implementing the LANHub agent API on
  both Windows and Linux, with systemd and NSSM install scripts.
- `docs/AGENT_API.md` — the hub↔agent HTTP contract.
- Machines page: register/edit/delete machines, live health-check ping,
  per-machine color tag.
- Explorer page: unlimited multi-pane file browser, breadcrumb navigation,
  list/grid view, sortable columns, hidden-file toggle, new folder, rename,
  delete, download.
- Drag-and-drop: move/copy within a machine, cross-machine relay transfer
  through the hub, and OS-file drag-in for uploads.
