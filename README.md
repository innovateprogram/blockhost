# BlockHost OS

A Debian-based OS for hosting Minecraft servers, managed through a web panel. See [PLAN.md](PLAN.md) for the full design.

## Status

- Milestone 1 (v0.1.0): daemon and web UI, create/start/stop servers, live console, stats.
- Milestone 2 (v0.2.0): first-boot setup, login and API tokens, HTTPS with a self-signed certificate, files, backups, system terminal, server and system settings, Paper as the recommended type, Aikar's flags, view/simulation distance 8/6, Chunky world pre-generation, and stats polling every 5 seconds that pauses when no UI is connected.
- Milestone 3 (v0.3.0): the BlockHost OS ISO (Debian 13 with live-build), the Calamares installer with "With screen" / "Headless", one `blockhost-mc@<id>` systemd unit per Minecraft server, and a trimmed OS. Tested in VirtualBox with BIOS and UEFI.

## Requirements (inside WSL2 / Linux)

- Go 1.24+ (the Go tool downloads the 1.26 toolchain the module asks for automatically)
- Node.js 20.19+ and npm
- `make`

```bash
sudo apt install -y golang nodejs npm make
```

Java is not needed. BlockHost downloads the right Eclipse Temurin JRE for each Minecraft version.

## Build and run

```bash
make            # builds web/ into daemon/web/dist, then builds bin/blockhostd with the UI embedded
./bin/blockhostd
```

Then open `http://localhost:8080` in a browser on Windows. WSL2 forwards localhost automatically.

On the first visit the panel shows the setup wizard: server name, timezone and the admin password. Requests from the machine itself need nothing else. Requests from another machine also need the setup code, which the daemon prints in its log and writes to `<data>/setup-code`. Server name and timezone are only applied when the daemon runs as root (as on BlockHost OS); otherwise setup finishes with a warning and keeps the current values.

As root (as on BlockHost OS) HTTPS is also served on `:443` with a self-signed certificate. Its SHA-256 fingerprint is in the log, in Settings > About and in `/api/discover`. Without root it is off unless you pass `-tls-listen 127.0.0.1:8443`. Failed TLS handshakes (clients that reject the self-signed certificate) are not logged.

Flags:

| Flag | Default | Meaning |
|---|---|---|
| `-listen` | `127.0.0.1:8080` | Address the panel listens on over HTTP |
| `-tls-listen` | `:443` as root, otherwise off | HTTPS address, empty to disable |
| `-data` | `/srv/blockhost` as root, otherwise `~/.local/share/blockhost` | Servers, Java runtimes and the SQLite database |
| `-web` | (embedded) | Serve the UI from a folder instead of the embedded copy |
| `-dev` | off | Allow cross-origin WebSocket connections (for the Vite dev server) |

Press Ctrl+C to stop the daemon. It sends `stop` to every running Minecraft server and waits up to 60 seconds for them to save.

## The BlockHost app

`app/` is the Slint app in Rust. The same code runs full-screen on the server's own monitor ("With screen" mode, `blockhost-ui --kiosk` on tty1 with the `linuxkms` backend) and as the Windows desktop app, which finds servers with mDNS, pins their certificate on first connect and pairs with the admin password.

Needs Rust (rustup) and, for the Windows build, `rustup target add x86_64-pc-windows-gnu` and `sudo apt install -y gcc-mingw-w64-x86-64`. Release builds need a lot of memory; on a small machine use the GitHub Actions builds below and only run `CARGO_BUILD_JOBS=1 cargo check` locally.

```bash
make app            # app/target/release/blockhost-ui (Linux, used by the ISO)
make app-windows    # dist/BlockHost.exe
```

For development in WSL (WSLg shows the window): `app/target/debug/blockhost-ui --local http://127.0.0.1:8080` talks to a daemon running in WSL; `--kiosk --window` shows the server screen in a window.

Browser access to the web panel is off by default on BlockHost OS. Turn it on in Settings > Services. The app always works over HTTPS.

To use the app away from home, turn on Tailscale in Settings > Remote access, open the sign-in link and log in. Install Tailscale on the PC with the same account. After the app has connected once at home it remembers the server's Tailscale address, tries both addresses at the same time and uses whichever answers, preferring the home one. Nothing is opened to the internet.

## The iPhone app

The same Slint app runs on iPhone (iOS 16 or later) with a phone layout: bottom navigation, safe areas, a bar above the keyboard with copy and paste, a key row in the terminal, and light or dark mode following the phone. `ios/` holds what only the iPhone needs: `Info.plist`, the icon and launch screen, `build.sh`, and the simulator tests. The iPhone-only system calls are in `app/src/ios.rs`.

`.github/workflows/ios.yml` builds an unsigned `BlockHost.ipa` on a macOS runner for every push to the `ios` branch and uploads it as the `BlockHost-ipa` artifact. Install it with Sideloadly and any Apple ID; it uses no entitlements. The same run starts the app in the iOS simulator against a real daemon and uploads screenshots.

```bash
ios/build.sh device       # dist/ios/BlockHost.ipa, needs a Mac with Xcode
ios/build.sh simulator
ios/tests/run.sh
```

- **Any network.** Each saved server keeps its home address, its Tailscale address and an optional address of your own. The app tries them together, checks the saved certificate on each, and switches when the phone changes network or wakes up. Away from home the Tailscale app on the phone has to be on.
- **Alerts.** The server sends them through [ntfy](https://ntfy.sh) to a random private channel: crashes, starts and stops, failed backups, a nearly full disk or memory, updates and, if turned on, players joining. Settings > Phone alerts has the steps. Tapping an alert opens that server in the app through a `blockhost://` link. They are off until turned on.
- **Not on iPhone.** Finding servers on the network needs a paid entitlement, so the address is typed once. The app cannot update itself; it says when a new version is out.

## GitHub Actions builds

`.github/workflows/build.yml` runs on every push. It builds the web UI and daemon, the Linux app (in Debian 13), the Windows app (`BlockHost.exe` and the `BlockHost-Setup.exe` installer, built with MSVC and Inno Setup on a Windows runner) and the ISO (live-build in a privileged Debian 13 container), and uploads each as an artifact. Download them from the run's page, or with the GitHub CLI:

```bash
gh run download --name blockhost-os-iso --dir dist
gh run download --name BlockHost-windows-x64 --dir dist
```

Pushing a tag `vX.Y.Z` (or `vX.Y.Z-beta.N` for a test version) also publishes a GitHub release with `blockhostd-linux-amd64`, `blockhost-ui-linux-amd64`, `BlockHost-Setup.exe`, `BlockHost.ipa`, the ISO and `SHA256SUMS`. The tag has to match the version in `Makefile`, `app/Cargo.toml` and `daemon/main.go`; `make release V=0.5.0` (or `scripts/release.sh 0.5.0`) sets all of them, commits, tags and pushes. BlockHost OS checks these releases every 6 hours and installs one from Settings > Updates after verifying it against `SHA256SUMS`; the Windows app checks too and offers its update in Settings > Updates and on the connect screen, then installs it silently and reopens.

Changes to the OS itself (packages, files under `/etc`, services) that a new version needs go in `daemon/internal/setup/steps.go` as well as in `iso/config`. Each step has a unique ID and runs once on every installed server after it updates to that version, in order, retrying every 30 minutes if it fails; helpers cover installing or removing packages, writing files (with a command to run when they change) and running commands. Steps must be safe to run on a fresh install too, since new installs run them all once.

## Building the ISO

The ISO can also be built locally. It needs at least 8 GB of free memory, `live-build` and root, inside WSL (Debian):

```bash
sudo apt install -y live-build
make                 # web UI + bin/blockhostd
make app             # bin for the server screen
sudo make iso        # about 20-40 minutes the first time, packages are cached afterwards
```

The ISO ends up in `dist/blockhost-0.4.0-amd64.iso` (on Windows: `\\wsl.localhost\Debian\home\<user>\blockhost\dist\`). The full build log is `iso/build.log`. `sudo make iso-clean` also removes the package cache.

## Testing the ISO in VirtualBox (PowerShell)

```powershell
$iso = "$env:USERPROFILE\Downloads\blockhost-0.4.0-amd64.iso"
Copy-Item "\\wsl.localhost\Debian\home\<wsl-user>\blockhost\dist\blockhost-0.4.0-amd64.iso" $iso
$vbox = "$env:ProgramFiles\Oracle\VirtualBox\VBoxManage.exe"
& $vbox createvm --name BlockHost --ostype Debian_64 --register
& $vbox modifyvm BlockHost --memory 4096 --cpus 2 --graphicscontroller vmsvga --vram 32 --nic1 nat --boot1 disk --boot2 dvd
& $vbox modifyvm BlockHost --natpf1 "web,tcp,,8080,,80" --natpf1 "https,tcp,,8443,,443" --natpf1 "minecraft,tcp,,25565,,25565" --natpf1 "ssh,tcp,,2222,,22"
& $vbox createmedium disk --filename "$env:USERPROFILE\VirtualBox VMs\BlockHost\BlockHost.vdi" --size 20480
& $vbox storagectl BlockHost --name SATA --add sata --controller IntelAhci --hostiocache on
& $vbox storageattach BlockHost --storagectl SATA --port 0 --device 0 --type hdd --medium "$env:USERPROFILE\VirtualBox VMs\BlockHost\BlockHost.vdi"
& $vbox storageattach BlockHost --storagectl SATA --port 1 --device 0 --type dvddrive --medium $iso
& $vbox startvm BlockHost
```

The VM boots the installer. Pick the disk ("Erase disk"), choose With screen or Headless, install and restart. The disk boots first from then on, so the ISO can stay attached. After the restart the VM's screen shows the setup code. Open `http://localhost:8080` on Windows (forwarded to the VM's port 80) and enter the code with your server name, timezone and password. Minecraft connects to `localhost:25565`, and `ssh -p 2222 blockhost@localhost` works once SSH is turned on in Settings.

For UEFI instead of BIOS, add `--firmware efi` to the first `modifyvm`. Secure Boot must be off.

`--hostiocache on` matters when WSL2 or Hyper-V is enabled: VirtualBox then runs on the Windows hypervisor, and without it the VM can freeze for minutes on disk flushes (the installer stalls at "Install packages").

If Windows itself has 8 GB of RAM or less, use `--memory 2560` and stop WSL first (`wsl --shutdown`), otherwise the VM can stall while the host swaps. If `make dev-daemon` is running in WSL it already holds port 8080, so pick other host ports in `--natpf1`.

Remove the test VM and its disk:

```powershell
& $vbox controlvm BlockHost poweroff
& $vbox unregistervm BlockHost --delete
```

## Development with hot reload

Two WSL terminals:

```bash
make dev-daemon   # Go daemon on :8080 with -dev
make dev-web      # Vite on :5173, proxies /api to :8080
```

Open `http://localhost:5173` on Windows.

## Connecting to a Minecraft server from Windows

WSL2 forwards localhost, so in Minecraft on the same PC add a server with the address `localhost:25565` (or the port you picked). Other PCs on the LAN cannot reach a server inside WSL2 without extra port forwarding. That works normally once BlockHost runs on its own machine (milestone 3).

## Layout

```
daemon/                 Go backend (blockhostd)
  internal/api          HTTP + WebSocket API, auth middleware, static UI
  internal/auth         argon2id password, sessions, API tokens, login throttling, setup code
  internal/servers      server lifecycle, systemd/process launcher, console, RCON polling, properties, whitelist/ops, backups, Chunky
  internal/mcrun        `blockhostd mc-run`: supervises Java inside a unit and serves its console on a Unix socket
  internal/files        path-confined file operations, chunked uploads, zip extract and download
  internal/notify       phone alerts through ntfy
  internal/jobs         background jobs with logs (backups, restores, extraction, updates)
  internal/system       hostname, timezone, SSH and Samba toggles, apt updates, power
  internal/tlscert      self-signed certificate
  internal/runtimes     Vanilla (Mojang), Paper (Fill v3), Fabric (meta) resolvers and downloads
  internal/java         Temurin JRE download and selection
  internal/rcon         minimal RCON client
  internal/stats        host stats sampler (gopsutil)
  internal/store        SQLite (servers, stats history)
  web/dist              build output of web/, embedded with go:embed
  internal/wifisetup    `blockhostd wifi-setup`: Wi-Fi setup on the text console when there is no network
web/                    Svelte 5 + Vite + TypeScript UI
app/                    Slint app (Rust): server screen, Windows desktop app and iPhone app
ios/                    iPhone packaging: Info.plist, icon, launch screen, build script, simulator tests
iso/                    live-build config, Calamares settings and branding, systemd units
```

## API

Everything except `/api/discover`, `/api/auth/state`, `/api/auth/login`, `/api/auth/pair` and `/api/setup` needs either the `bh_session` cookie (browser) or `Authorization: Bearer <token>` (apps). Cookie requests that change something must come from the same origin.

| Method | Path | |
|---|---|---|
| POST | `/api/setup` | `{password, hostname, timezone, code}` first-boot setup |
| POST | `/api/auth/login`, `/api/auth/logout` | browser session |
| POST | `/api/auth/pair` | `{password, name}` returns a long-lived API token |
| PUT | `/api/auth/password` | `{current, new}` |
| GET / DELETE | `/api/tokens`, `/api/tokens/{id}` | paired devices |
| GET / PUT | `/api/prefs` | `{theme}` |
| GET | `/api/servers` | list servers with live state and stats |
| POST | `/api/servers` | create `{name, type, version, ramMB, port, eula}` |
| GET / PATCH / DELETE | `/api/servers/{id}` | read / `{name, ramMB, port}` / delete (`?backups=delete` also removes its backups; kept by default) |
| POST | `/api/servers/{id}/{start,stop,restart,kill,install,command}` | actions (`kill` returns once the process has exited) |
| GET | `/api/servers/{id}/console` | WebSocket: backlog, live lines, state; send `{"t":"cmd","d":"..."}` |
| GET / PUT | `/api/servers/{id}/properties` | `server.properties` (RCON and port keys are managed) |
| GET / POST / DELETE | `/api/servers/{id}/players/{whitelist,ops}[/{name}]` | lists |
| POST / DELETE | `/api/servers/{id}/pregen` | `{radius}` Chunky pre-generation / cancel |
| GET / PUT | `/api/servers/{id}/public` | internet access: status / `{enabled}` asks the router to forward the port with UPnP |
| POST | `/api/servers/{id}/public/check` | ask the router again |
| GET | `/api/servers/{id}/files?path=` | list |
| GET / PUT | `/api/servers/{id}/files/content?path=` | text files up to 2 MB |
| GET | `/api/servers/{id}/files/download?path=` | file, or folder as zip |
| PUT | `/api/servers/{id}/files/upload?path=&offset=&total=` | raw chunk, up to 16 MB each |
| POST | `/api/servers/{id}/files/{mkdir,rename,delete,extract}` | file operations |
| GET / POST | `/api/servers/{id}/backups` | list / start a backup |
| GET / PUT | `/api/servers/{id}/backups/schedule` | `{enabled, intervalHours, keep}` |
| GET / DELETE | `/api/servers/{id}/backups/{name}` | download / delete |
| POST | `/api/servers/{id}/backups/{name}/restore` | restore (server must be stopped) |
| GET | `/api/jobs/{id}?from=n` | job status and log lines |
| GET | `/api/terminal` | WebSocket PTY: binary frames, `{"t":"resize","cols","rows"}` |
| GET | `/api/system/settings`, `/api/system/timezones` | system info |
| PUT | `/api/system/{hostname,timezone,ssh,samba,display}` | system settings (root only); display is `{mode: "screen" or "headless"}`, ssh is `{enabled, port}` |
| GET | `/api/servers/{id}/plugins` | installed plugins (Paper) or mods (Fabric), named and checked for updates on Modrinth by file hash |
| GET | `/api/servers/{id}/plugins/search?q=&offset=` | Modrinth search for the server's loader and Minecraft version |
| POST | `/api/servers/{id}/plugins` | `{project}` → job; installs the best version plus required dependencies |
| POST | `/api/servers/{id}/plugins/update` | `{files}` (empty = all) → job |
| PUT / DELETE | `/api/servers/{id}/plugins/{file}` | `{enabled}` renames to/from `.jar.disabled` / remove |
| GET / PUT | `/api/servers/{id}/crossplay` | Bedrock crossplay status / `{enabled}` → job; installs Geyser + Floodgate (Paper, or Fabric with Fabric API), picks a free UDP port from 19132 and opens it with UPnP when Internet access is on |
| GET / PUT | `/api/system/offsite` | backup copies `{status, drives}` / `{kind: off\|usb\|share, device (USB partition UUID), share (\\PC\Folder), username, password, keep}`; after every backup the zip is copied to `BlockHost/<server>/` there (password kept when empty, never returned) |
| POST | `/api/system/offsite/test` | open the destination, write a test file → `{free, total, where}` |
| GET / PUT | `/api/system/ddns` | dynamic DNS `{status, providers}` / `{provider, domain, username, token, zone, url}` (token kept when empty; provider `""` turns it off). Providers: duckdns, noip, dynu, freedns, cloudflare, namecheap, dyndns2, custom, sslip, nipio |
| POST | `/api/system/ddns/update` | update the name now |
| GET / POST | `/api/tasks` | scheduled tasks / create `{name, enabled, keepGoing, schedule: {kind: daily, time, days} or {kind: interval, every} or {kind: manual}, steps: [{kind: command, server, command} / {kind: shell, command} / {kind: wait, seconds} / {kind: start, stop, restart or backup, server}]}` |
| GET / PUT / DELETE | `/api/tasks/{id}` | read (with the last run's log) / replace / delete |
| POST | `/api/tasks/{id}/run`, `/api/tasks/{id}/stop` | run now / stop a running task |
| GET | `/api/system/blockhost-update` | BlockHost version check `{current, latest, available, beta, canApply, checked, error}` |
| POST | `/api/system/blockhost-update/check` | check GitHub Releases now |
| PUT | `/api/system/blockhost-update/beta` | `{enabled}` also offer pre-releases |
| POST | `/api/system/blockhost-update/apply` | download, verify against SHA256SUMS and install the new release (job) |
| GET / PUT | `/api/system/tailscale` | Tailscale status `{installed, enabled, state, authURL, ip, name, account, error}` / `{enabled}` (root only) |
| POST | `/api/system/tailscale/logout` | sign this server out of Tailscale |
| POST | `/api/system/{update,reboot,shutdown}` | updates and power (root only) |
| GET | `/api/stats`, `/api/stats/history?minutes=60`, `/api/servers/{id}/history` | stats |
| GET | `/api/versions/{vanilla,paper,fabric}` | available versions |
| GET | `/api/discover` | service, version, hostname, certificate fingerprint |
| PUT | `/api/system/browser` | `{enabled}` browser access to the web panel (root only, off by default) |
| GET | `/api/network`, `/api/network/wifi` | network and Wi-Fi status (also from the server itself before setup) |
| POST | `/api/network/wifi/{scan,connect,forget}` | scan / `{ssid, password, hidden}` / `{ssid}` |
