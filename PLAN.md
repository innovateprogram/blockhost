# BlockHost OS - Build Plan

A Debian-based Linux distro for hosting Minecraft servers. You install it from a USB drive, and everything is managed through a GUI. There is also a desktop app for controlling the server from another PC.

## Core decisions

1. **Don't build a distro from scratch.** Remaster Debian 13 (trixie) with `live-build`. The output is one hybrid `.iso` that you flash to a USB drive with Rufus, balenaEtcher or Ventoy.
2. **Write the UI once.** The control panel is a web app served by a daemon on the server. That same UI is used in three places:
   - on the server's own screen (a kiosk browser that opens at boot)
   - in any browser on the LAN (`http://blockhost.local`)
   - in the desktop app (a Tauri wrapper around the same frontend)
3. **Keep the backend to one binary.** It is a Go daemon (`blockhostd`) with the frontend embedded through `go:embed`.
4. **Write code in a normal folder on the PC, never on the USB.** Use a Git repo, ideally pushed to GitHub. GitHub Actions builds the ISO, or WSL2 builds it locally. The ISO gets flashed to the USB at the end.

## Tech stack

| Part | Choice |
|---|---|
| Base OS | Debian 13 minimal, built with live-build |
| Installer | Calamares (graphical installer, wipes the disk and installs) |
| Server screen | `cage` (Wayland kiosk) + `firefox-esr` in kiosk mode pointed at `http://localhost` |
| Backend | Go: `net/http`, `gorilla/websocket`, `creack/pty`, `gopsutil` |
| Frontend | Svelte + Vite + TypeScript, xterm.js for terminals |
| Desktop app | Tauri v2 (Windows `.msi`; macOS and Linux later) |
| Minecraft runtimes | Vanilla (Mojang manifest), Paper (PaperMC API), Fabric (Fabric meta API) |
| Java | Eclipse Temurin JREs, downloaded per server version (8 / 17 / 21 / newer as required) |
| LAN discovery | Avahi/mDNS, advertises `_blockhost._tcp` and `blockhost.local` |
| File sharing | Drag-and-drop upload in the UI, plus an optional Samba share so the server folder shows up in Windows Explorer |
| Remote access | UPnP auto port-forward for the game port (25565). Tailscale toggle for remote panel access. Don't expose the panel to the internet directly. |
| SSH | `openssh-server` installed, toggle in Settings |

## Repo layout

```
blockhost/
  daemon/            Go backend (blockhostd)
  web/               Svelte frontend (shared by kiosk, browser, desktop app)
  desktop/           Tauri v2 app wrapping web/
  iso/               live-build config
    config/package-lists/blockhost.list.chroot
    config/includes.chroot/       files copied into the OS (systemd units, kiosk config, branding)
    config/hooks/live/            build hooks (enable services, create user)
    calamares/                    installer branding and settings
  .github/workflows/build-iso.yml
  .github/workflows/build-desktop.yml
  PLAN.md
```

## Daemon features (blockhostd)

- First-boot setup wizard: hostname, admin password, timezone. Credentials are stored with argon2id.
- Auth: session cookie for the web UI, plus an API token that the desktop app gets when it pairs. HTTPS uses a self-signed cert generated on first boot, and the desktop app pins its fingerprint.
- Servers: create, start, stop, restart and delete. Each server is its own systemd unit (`blockhost-mc@<id>.service`) under `/srv/blockhost/servers/<id>`.
- Server creation: choose the type and version, accept the EULA (checkbox), set RAM with a slider and set the port. The daemon downloads the jar and the matching Java.
- Live console over WebSocket: read stdout and send commands to stdin.
- Full system terminal over WebSocket with a PTY (admin only).
- Stats: CPU, RAM, disk, network and temperatures (gopsutil). Player list, player count and TPS via RCON. History is kept in SQLite for graphs.
- Files: browse, upload (chunked, drag-and-drop), download, rename, delete and edit text files. Zip upload with extract.
- Backups: manual or scheduled zip of world folders, with retention settings.
- Settings: edit `server.properties` through a form, plus whitelist, ops, SSH toggle, Samba toggle, UPnP toggle, Tailscale login, OS updates (`apt` run through the daemon) and reboot/shutdown.
- `/api/discover` endpoint plus mDNS advertisement so the desktop app can find servers.

## Desktop app (Tauri)

- On launch it scans the LAN through mDNS and lists the BlockHost servers it finds. You can also add one manually by IP or hostname for remote access.
- Pairing: enter the admin password once, then the app stores a token.
- Uses the same UI as the web panel, plus native extras: drag files from Explorer onto the window to upload, a tray icon showing server status, and notifications when a server crashes.

## Design system (blocky, minimal)

- `border-radius: 0` everywhere. No gradients, glows, blur or soft shadows.
- 2px solid borders. An offset hard shadow (`4px 4px 0`) is allowed on primary buttons only.
- 8px grid. Panels are flat blocks with a 2px border.
- Fonts: `JetBrains Mono` for headings, numbers and the terminal. `Inter` for body text. Both are bundled locally with no CDN, so the panel works offline.
- Dark (default):
  - bg `#121212`, surface `#1c1c1c`, border `#2e2e2e`, text `#e6e6e6`, muted `#8a8a8a`
  - accent `#5fae3e` (grass green), danger `#c8423b`, warn `#d9a62e`
- Light: bg `#f2f2f0`, surface `#ffffff`, border `#d0d0cc`, text `#1a1a1a`. Same accent colors.
- The theme toggle is in the top bar and saved per user. All colours are CSS variables on `:root[data-theme]`.
- Status is shown as square blocks (filled green for running, outlined for stopped). No round dots.
- Use the frontend-design skill when building `web/`.

## Build order (milestones)

1. **Daemon + web UI on any Linux/WSL2.** Create a server, start/stop it, use the console, see stats. Run it in WSL2 during development, then open `http://localhost:8080` on Windows.
2. **Files, backups, terminal, settings.**
3. **ISO.** live-build config that installs blockhostd, the kiosk and Calamares. Test in VirtualBox or Hyper-V before touching real hardware.
4. **Desktop app.** Tauri wrapper, mDNS discovery, pairing, native drag-and-drop.
5. **Remote access + polish.** UPnP, Tailscale toggle, update mechanism (a BlockHost apt repo or self-update of the binary).
6. **CI.** GitHub Actions builds the ISO and the Windows installer on every tag and attaches them to a Release.

## Building on Windows (PowerShell)

Option A, recommended: GitHub Actions. Push to GitHub, and the workflow builds the ISO in a privileged Debian container on the Linux runner. Download the ISO from the workflow's artifacts.

Option B: local build with WSL2.

```powershell
wsl --install -d Debian
wsl -d Debian -- sudo apt update
wsl -d Debian -- sudo apt install -y live-build golang nodejs npm
wsl -d Debian -- bash -c "cd /mnt/c/path/to/blockhost/iso && sudo lb build"
```

Keep the repo inside the WSL filesystem (`\\wsl$\Debian\home\...`) rather than `/mnt/c`. live-build is much faster there and file permissions behave correctly.

Desktop app requirements on Windows: Rust (rustup), Node.js and the MSVC build tools. Build it with:

```powershell
cd desktop
npm install
npm run tauri build
```

## Flashing

- Rufus: select the ISO, choose DD image mode if it asks, then Start.
- Or balenaEtcher: Flash from file, select the USB, then Flash.
- Boot the old PC from the USB, and Calamares installs to the internal disk. After reboot the kiosk shows the setup wizard.

## Instructions for Claude Code

- Work through the milestones in order and stop after each one so it can be tested.
- Don't put comments in the code.
- Give Windows-side commands as PowerShell only (no cmd).
- Target an old PC with 4 GB RAM and a 64-bit x86 CPU. Keep the base OS lean, with no full desktop environment.
