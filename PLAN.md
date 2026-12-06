# BlockHost OS - Build Plan

A Debian-based Linux distro for hosting Minecraft servers. You install it from a USB drive, and everything is managed through a native GUI on the server's own screen. The same app runs on Windows for controlling the server from another PC.

## Core decisions

1. **Don't build a distro from scratch.** Remaster Debian 13 (trixie) with `live-build`. The output is one hybrid `.iso` that you flash to a USB drive with Rufus, balenaEtcher or Ventoy.
2. **One native UI, written once.** The UI is a Slint (Rust) app that talks to blockhostd's HTTP/WebSocket API. It is used in two places:
   - on the server's own screen, full-screen through Slint's `linuxkms` backend (DRM/KMS + libinput). No X, no Wayland, no compositor, no browser.
   - on Windows, as the desktop app (same codebase, winit backend).
3. **Keep the backend to one binary.** It is a Go daemon (`blockhostd`). It still embeds the web panel through `go:embed`, but the web panel is an optional "browser access" setting that is **off by default**.
4. **Lowest possible resource use.** The installed OS runs the daemon, the Slint app (screen installs only) and the Minecraft servers. Nothing else.
5. **Write code in a normal folder on the PC, never on the USB.** Use a Git repo, ideally pushed to GitHub. GitHub Actions builds the ISO, or WSL2 builds it locally. The ISO gets flashed to the USB at the end.

## Tech stack

| Part | Choice |
|---|---|
| Base OS | Debian 13 minimal, built with live-build |
| Installer | Calamares, with a choice of "With screen" or "Headless" |
| Server screen | Slint app on the `linuxkms` backend, started by a systemd unit on tty1. Software renderer by default (works on any GPU) |
| Backend | Go: `net/http`, `gorilla/websocket`, `creack/pty`, `gopsutil`, `modernc.org/sqlite`, `x/crypto/argon2` |
| UI | Slint 1.x + Rust (`tokio`, `reqwest` with rustls, `tokio-tungstenite`), one crate for the server screen and Windows |
| Terminal in UI | Slint app renders a VT grid from the PTY WebSocket (`vte` parser crate) |
| Optional web panel | Svelte + Vite + TypeScript, xterm.js, embedded in blockhostd, off by default |
| Minecraft runtimes | Paper (recommended default, PaperMC Fill v3 API), Vanilla (Mojang manifest), Fabric (Fabric meta API) |
| Java | Eclipse Temurin JREs, downloaded per server version (8 / 17 / 21 / 25 as required), launched with Aikar's flags |
| LAN discovery | Avahi/mDNS, advertises `_blockhost._tcp` and `blockhost.local` |
| File sharing | Upload/download in the UI, plus an optional Samba share so the server folder shows up in Windows Explorer |
| Remote access | UPnP auto port-forward for the game port (25565). Tailscale toggle for remote access. Don't expose the API to the internet directly. |
| SSH | `openssh-server` installed, off by default, toggle in Settings |

## Repo layout

```
blockhost/
  daemon/            Go backend (blockhostd), embeds web/ build output
  web/               Svelte web panel (optional browser access)
  app/               Slint + Rust UI (server screen and Windows desktop app)
  iso/               live-build config
    auto/                         lb config / build / clean scripts
    config/package-lists/         blockhost.list.chroot (installed OS), installer.list.chroot (live only, removed by Calamares)
    config/includes.chroot/       files copied into the OS (systemd units, network, banner)
      etc/calamares/              installer settings, module configs and branding
      usr/lib/calamares/modules/blockhostmode/   writes the screen/headless choice, removes installer files
    config/hooks/live/            build hooks (enable services, create users)
    config/bootloaders/           branded boot menus (BIOS and UEFI)
  .github/workflows/build-iso.yml
  .github/workflows/build-app.yml
  PLAN.md
```

## Daemon features (blockhostd)

- First-boot setup wizard: hostname, admin password, timezone. Credentials are stored with argon2id. Until setup is done, requests from anything other than localhost must include a one-time setup code that is printed on the text console (and in the daemon log).
- Auth: the admin password logs in. Browser sessions use an HttpOnly cookie; the Slint app pairs once with the password and gets a long-lived API token (sent as `Authorization: Bearer`). Tokens are listed and revocable in Settings. HTTPS uses a self-signed cert generated on first boot; `/api/discover` publishes its SHA-256 fingerprint and the app pins it.
- Servers: create, start, stop, restart, kill and delete. From milestone 3 each server is its own systemd unit (`blockhost-mc@<id>.service`) under `/srv/blockhost/servers/<id>`, running as the unprivileged `blockhost-mc` user. Inside the unit, `blockhostd mc-run` supervises Java and serves its console on a Unix socket, so servers keep running when the daemon restarts and the daemon reconnects to them. Without root (development in WSL) the daemon starts the same supervisor as a child process.
- Server creation: choose the type (Paper preselected and marked "Recommended") and version, accept the EULA (checkbox), set RAM with a slider and set the port. The slider warns when RAM is set above total RAM minus 2 GB, and the default stays below that. The daemon downloads the jar and the matching Java.
- Minecraft defaults for new servers: `view-distance=8`, `simulation-distance=6`. Java launches with Aikar's flags (G1 tuning chosen from the RAM size).
- Pre-generate world (Paper only): one button that downloads Chunky from Modrinth into `plugins/`, (re)starts the server if needed and runs `chunky radius <r>` + `chunky start`. Progress shows in the console.
- Live console over WebSocket: read stdout and send commands to stdin.
- Full system terminal over WebSocket with a PTY (admin only).
- Stats: CPU, RAM, disk, network and temperatures (gopsutil). Player list, player count and TPS via RCON. Each server gets its own RCON port (checked again on every start). Minecraft binds RCON to all addresses and has no `rcon.ip` setting, so on BlockHost OS the daemon keeps an nftables table (`inet blockhost`) that drops RCON traffic not coming from loopback. Polled every 5 seconds, and only while a UI is connected (an open WebSocket or an API request in the last 30 seconds). History is kept in SQLite for graphs; time when nobody was watching shows as a gap.
- Files: browse, upload (chunked, drag-and-drop), download (folders as zip), rename, delete, new folder and edit text files. Zip upload with extract.
- Backups: manual or scheduled zip of the world folders (`save-off` / `save-all flush` / `save-on` around a running server), with retention, download, restore and delete.
- Settings: per server, a form for `server.properties`, plus whitelist, ops, name, RAM and port. System: hostname, timezone, password, paired devices, SSH toggle, Samba toggle, browser access toggle, "With screen" / "Headless" mode switch, UPnP toggle, Tailscale login, OS updates (`apt` run through the daemon) and reboot/shutdown.
- `/api/discover` endpoint plus mDNS advertisement so the app can find servers.
- The daemon runs as root (it manages hostname, services, updates and the Minecraft units). Minecraft itself never runs as root.

## Install modes

The live USB session runs Calamares full-screen on Xorg with openbox (needed for keyboard focus and dialogs). Calamares removes X, openbox and the live packages from the installed system.

Calamares shows a page with two choices:

- **With screen:** installs blockhostd and the Slint app. The machine boots straight into the full-screen UI on tty1. Before setup, the UI shows the first-boot wizard.
- **Headless:** installs blockhostd only. tty1 shows a text login with a banner (written by blockhostd to `/run/issue.d/`, using agetty's live `\4` address) that prints `http://<ip>` and the setup code until setup is finished. Manage it from the Windows app.
- Until the Slint app exists (milestone 4), "With screen" behaves like Headless. The choice is stored in `/etc/blockhost/display`.
- Console and SSH login use the `blockhost` account (in the `sudo` group). Its password is locked until setup and then always matches the admin password. root is locked.

Settings has a "Display" switch to change mode after install. It enables or disables `blockhost-ui.service` (the Slint package is always installed, so switching needs no download) and restarts tty1 accordingly.

## Resource budget

Target: an old PC with 4 GB RAM and a 64-bit x86 CPU.

- No desktop environment, no display server, no compositor, no browser. Package list stays minimal (`--no-install-recommends`).
- Disabled/masked by default: `ModemManager`, `bluetooth`, `cups`, `avahi` publishing of anything but BlockHost, `apt-daily*` timers (updates are run from Settings), `man-db` timer, `e2scrub`, `fstrim` stays on.
- The Slint UI uses the software renderer, redraws only on change, blanks the screen (DPMS off via KMS) and stops its render loop after 5 minutes idle (configurable). Any key or mouse input wakes it.
- CPU priority: Minecraft units run with `Nice=-5` and `CPUWeight=1000`; `blockhostd` and `blockhost-ui` run with `Nice=10` and `CPUWeight=50`. I/O: `IOSchedulingClass=idle` for backups.
- Stats polling every 5 seconds, paused when no UI is connected. RCON connections close when paused.
- Target idle footprint (no Minecraft running): under 250 MB RAM total.

## Design system (blocky, minimal)

Applies to both the Slint app and the web panel, and must look identical in both.

- `border-radius: 0` everywhere. No gradients, glows, blur or soft shadows.
- 2px solid borders. An offset hard shadow (`4px 4px 0`) is allowed on primary buttons only.
- 8px grid. Panels are flat blocks with a 2px border.
- Fonts: `JetBrains Mono` for headings, numbers and the terminal. `Inter` for body text. Both are bundled (embedded in the Slint binary, bundled by Vite in the web panel), never loaded from a CDN.
- Dark (default):
  - bg `#121212`, surface `#1c1c1c`, border `#2e2e2e`, text `#e6e6e6`, muted `#8a8a8a`
  - accent `#5fae3e` (grass green), danger `#c8423b`, warn `#d9a62e`
- Light: bg `#f2f2f0`, surface `#ffffff`, border `#d0d0cc`, text `#1a1a1a`. Same accent colors.
- The theme toggle is in the top bar and saved per user on the daemon (`/api/prefs`). In Slint the colours live in one `global Theme`; in the web panel they are CSS variables on `:root[data-theme]`.
- Status is shown as square blocks (filled green for running, outlined for stopped). No round dots.
- Chart series colours: dark `#5fae3e` / `#4a90d9`, light `#4e9a2f` / `#2f6fb8` (validated for colour-vision deficiency).

## Build order (milestones)

1. **Done (v0.1.0).** Daemon + web UI on any Linux/WSL2. Create a server, start/stop it, use the console, see stats.
2. **Done (v0.2.0).** **Files, backups, system terminal, settings, first-boot setup wizard, login and API tokens.** Also the Minecraft defaults (view/simulation distance, Aikar's flags, Paper recommended), the Chunky pre-generate button, HTTPS with a self-signed cert, and the 5-second stats polling that pauses without a UI. Built and tested through the web panel, which is still the only UI.
3. **Done (v0.3.0).** **ISO and systemd units.** live-build config, Calamares with the screen/headless choice, a `blockhost-mc@.service` unit per Minecraft server, priorities and the trimmed service list. Test in VirtualBox or Hyper-V before touching real hardware.
4. **Slint app.** Recreate the design exactly in Slint, full-screen on the server via `linuxkms`, and the Windows desktop app: mDNS discovery, pairing, cert pinning, file drag-and-drop, tray icon, crash notifications, idle blanking. Browser access becomes off by default.
5. **Remote access + polish.** UPnP, Tailscale toggle, update mechanism (a BlockHost apt repo or self-update of the binary).
6. **CI.** GitHub Actions builds the ISO and the Windows installer on every tag and attaches them to a Release.

## Building on Windows (PowerShell)

Option A, recommended: GitHub Actions. Push to GitHub, and the workflow builds the ISO in a privileged Debian container on the Linux runner. Download the ISO from the workflow's artifacts.

Option B: local build with WSL2.

```powershell
wsl --install -d Debian
wsl -d Debian -- sudo apt update
wsl -d Debian -- sudo apt install -y live-build golang nodejs npm make
wsl -d Debian -- bash -c "cd ~/blockhost && make && cd iso && sudo lb build"
```

Keep the repo inside the WSL filesystem (`\\wsl$\Debian\home\...`) rather than `/mnt/c`. live-build is much faster there and file permissions behave correctly.

Windows app requirements: Rust (rustup) and the MSVC build tools. Build it with:

```powershell
cd app
cargo build --release
```

## Flashing

- Rufus: select the ISO, choose DD image mode if it asks, then Start.
- Or balenaEtcher: Flash from file, select the USB, then Flash.
- Boot the old PC from the USB, and Calamares installs to the internal disk. After reboot either the UI shows the setup wizard (With screen), or the text console shows the IP address and setup code (Headless).

## Instructions for Claude Code

- Work through the milestones in order and stop after each one so it can be tested.
- Don't put comments in the code.
- Give Windows-side commands as PowerShell only (no cmd).
- Target an old PC with 4 GB RAM and a 64-bit x86 CPU. Keep the base OS lean, with no desktop environment or display server.
