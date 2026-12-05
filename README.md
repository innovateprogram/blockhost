# BlockHost OS

A Debian-based OS for hosting Minecraft servers, managed through a web panel. See [PLAN.md](PLAN.md) for the full design.

## Status

- Milestone 1 (v0.1.0): daemon and web UI, create/start/stop servers, live console, stats.
- Milestone 2: first-boot setup, login and API tokens, HTTPS with a self-signed certificate, files, backups, system terminal, server and system settings, Paper as the recommended type, Aikar's flags, view/simulation distance 8/6, Chunky world pre-generation, and stats polling every 5 seconds that pauses when no UI is connected.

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
  internal/servers      server lifecycle, console, RCON polling, properties, whitelist/ops, backups, Chunky
  internal/files        path-confined file operations, chunked uploads, zip extract and download
  internal/jobs         background jobs with logs (backups, restores, extraction, updates)
  internal/system       hostname, timezone, SSH and Samba toggles, apt updates, power
  internal/tlscert      self-signed certificate
  internal/runtimes     Vanilla (Mojang), Paper (Fill v3), Fabric (meta) resolvers and downloads
  internal/java         Temurin JRE download and selection
  internal/rcon         minimal RCON client
  internal/stats        host stats sampler (gopsutil)
  internal/store        SQLite (servers, stats history)
  web/dist              build output of web/, embedded with go:embed
web/                    Svelte 5 + Vite + TypeScript UI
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
| PUT | `/api/system/{hostname,timezone,ssh,samba}` | system settings (root only) |
| POST | `/api/system/{update,reboot,shutdown}` | updates and power (root only) |
| GET | `/api/stats`, `/api/stats/history?minutes=60`, `/api/servers/{id}/history` | stats |
| GET | `/api/versions/{vanilla,paper,fabric}` | available versions |
| GET | `/api/discover` | service, version, hostname, certificate fingerprint |
