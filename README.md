# BlockHost OS

A Debian-based OS for hosting Minecraft servers, managed through a web panel. See [PLAN.md](PLAN.md) for the full design.

## Status

Milestone 1 is done: the `blockhostd` daemon and web UI run on any Linux or WSL2 machine. You can create Vanilla, Paper and Fabric servers, start, stop, restart and kill them, use the live console, and see system and per-server stats with history graphs.

## Requirements (inside WSL2 / Linux)

- Go 1.24+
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

Flags:

| Flag | Default | Meaning |
|---|---|---|
| `-listen` | `127.0.0.1:8080` | Address the panel listens on |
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
  internal/api          HTTP + WebSocket API, static UI
  internal/servers      server lifecycle, console, RCON polling
  internal/runtimes     Vanilla (Mojang), Paper (Fill v3), Fabric (meta) resolvers and downloads
  internal/java         Temurin JRE download and selection
  internal/rcon         minimal RCON client
  internal/stats        host stats sampler (gopsutil)
  internal/store        SQLite (servers, stats history)
  web/dist              build output of web/, embedded with go:embed
web/                    Svelte 5 + Vite + TypeScript UI
```

## API (milestone 1)

| Method | Path | |
|---|---|---|
| GET | `/api/servers` | list servers with live state and stats |
| POST | `/api/servers` | create `{name, type, version, ramMB, port, eula}` |
| GET / DELETE | `/api/servers/{id}` | read / delete (must be stopped) |
| POST | `/api/servers/{id}/{start,stop,restart,kill,install,command}` | actions |
| GET | `/api/servers/{id}/console` | WebSocket: backlog, live lines, state; send `{"t":"cmd","d":"..."}` |
| GET | `/api/servers/{id}/history?minutes=60` | per-server CPU, memory, players, TPS |
| GET | `/api/stats`, `/api/stats/history?minutes=60` | host stats |
| GET | `/api/versions/{vanilla,paper,fabric}` | available versions |
| GET | `/api/system`, `/api/discover` | host info |
