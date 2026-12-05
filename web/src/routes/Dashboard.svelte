<script lang="ts">
  import { onMount } from "svelte";
  import { api, type HostPoint, type Server } from "../lib/api";
  import { app, upsertServer } from "../lib/state.svelte";
  import { bytes, duration, isActive, mb, pct, rate, typeLabel } from "../lib/format";
  import StatusBlock from "../lib/components/StatusBlock.svelte";
  import Meter from "../lib/components/Meter.svelte";
  import Chart from "../lib/components/Chart.svelte";

  const ranges = [
    { label: "1H", minutes: 60 },
    { label: "6H", minutes: 360 },
    { label: "24H", minutes: 1440 },
    { label: "7D", minutes: 10080 },
  ];
  let range = $state(60);
  let points = $state<HostPoint[]>([]);
  let busy = $state<Record<string, boolean>>({});
  let actionError = $state("");

  async function loadHistory() {
    try {
      points = (await api.hostHistory(range)).points;
    } catch {}
  }

  $effect(() => {
    range;
    loadHistory();
  });

  onMount(() => {
    const t = window.setInterval(loadHistory, 15000);
    return () => window.clearInterval(t);
  });

  const s = $derived(app.stats);
  const memPct = $derived(s && s.memTotal ? (s.memUsed / s.memTotal) * 100 : 0);
  const diskPct = $derived(s && s.diskTotal ? (s.diskUsed / s.diskTotal) * 100 : 0);
  const ts = $derived(points.map((p) => p.ts));
  const running = $derived(app.servers.filter((x) => x.state === "running").length);

  async function act(sv: Server, action: "start" | "stop") {
    if (busy[sv.id]) return;
    busy[sv.id] = true;
    actionError = "";
    upsertServer({ ...sv, state: action === "start" ? "starting" : "stopping" });
    try {
      upsertServer(await api.action(sv.id, action));
    } catch (e) {
      actionError = `${sv.name}: ${(e as Error).message}`;
      try {
        upsertServer(await api.server(sv.id));
      } catch {}
    } finally {
      busy[sv.id] = false;
    }
  }
</script>

<section class="tiles">
  <div class="panel tile">
    <h2>CPU</h2>
    <div class="big num">{s ? pct(s.cpu) : "-"}</div>
    <Meter value={s?.cpu ?? 0} />
    <div class="sub muted">{s ? `${s.cores} cores` : ""}{s?.temp != null ? ` · ${Math.round(s.temp)}°C` : ""}</div>
  </div>
  <div class="panel tile">
    <h2>Memory</h2>
    <div class="big num">{s ? pct(memPct) : "-"}</div>
    <Meter value={memPct} />
    <div class="sub muted num">{s ? `${bytes(s.memUsed)} / ${bytes(s.memTotal)}` : ""}</div>
  </div>
  <div class="panel tile">
    <h2>Disk</h2>
    <div class="big num">{s ? pct(diskPct) : "-"}</div>
    <Meter value={diskPct} />
    <div class="sub muted num">{s ? `${bytes(s.diskUsed)} / ${bytes(s.diskTotal)}` : ""}</div>
  </div>
  <div class="panel tile">
    <h2>Network</h2>
    <div class="net num">
      <span><span class="muted">IN&nbsp;</span>{s ? rate(s.netRx) : "-"}</span>
      <span><span class="muted">OUT</span> {s ? rate(s.netTx) : "-"}</span>
    </div>
    <div class="sub muted">{s ? `Up ${duration(s.uptime)}` : ""}</div>
  </div>
</section>

<section class="servers">
  <div class="section-head">
    <h1>Servers</h1>
    <span class="muted mono count">{running} / {app.servers.length} running</span>
    <a class="btn primary" href="#/new">+ New server</a>
  </div>

  {#if actionError}<div class="error-box">{actionError}</div>{/if}

  {#if app.serversLoaded && app.servers.length === 0}
    <div class="panel empty">
      <div class="empty-blocks" aria-hidden="true"><i></i><i></i><i></i></div>
      <h3>No servers yet</h3>
      <p class="muted">Create your first Minecraft server. BlockHost downloads the server jar and the right Java version for you.</p>
      <a class="btn primary" href="#/new">Create a server</a>
    </div>
  {:else}
    <div class="list">
      {#each app.servers as sv (sv.id)}
        <div class="panel row">
          <a class="row-main" href="#/servers/{sv.id}">
            <StatusBlock state={sv.state} size={16} />
            <div class="name">
              <strong>{sv.name}</strong>
              <span class="muted mono meta">{typeLabel[sv.type]} {sv.version} · :{sv.port}</span>
            </div>
          </a>
          <div class="cell">
            <span class="k">State</span>
            <StatusBlock state={sv.state} size={0} label />
          </div>
          <div class="cell num">
            <span class="k">Players</span>
            {sv.state === "running" ? `${sv.playerCount}/${sv.maxPlayers}` : "-"}
          </div>
          <div class="cell num">
            <span class="k">CPU</span>
            {isActive(sv.state) ? pct(sv.cpu) : "-"}
          </div>
          <div class="cell num">
            <span class="k">RAM</span>
            {isActive(sv.state) ? `${bytes(sv.mem, 1)} / ${mb(sv.ramMB)}` : mb(sv.ramMB)}
          </div>
          <div class="actions">
            {#if sv.state === "stopped" || sv.state === "crashed"}
              <button class="btn small" disabled={busy[sv.id]} onclick={() => act(sv, "start")}>Start</button>
            {:else if sv.state === "running" || sv.state === "starting"}
              <button class="btn small" disabled={busy[sv.id]} onclick={() => act(sv, "stop")}>Stop</button>
            {/if}
            <a class="btn small ghost" href="#/servers/{sv.id}">Open</a>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</section>

<section class="history">
  <div class="section-head">
    <h1>System history</h1>
    <div class="seg" role="group" aria-label="Time range">
      {#each ranges as r}
        <button class:on={range === r.minutes} onclick={() => (range = r.minutes)}>{r.label}</button>
      {/each}
    </div>
  </div>
  <div class="charts">
    <div class="panel chart-panel">
      <h2>CPU</h2>
      <Chart {ts} max={100} format={(v) => `${Math.round(v)}%`} series={[{ label: "CPU", color: "var(--series-1)", values: points.map((p) => p.cpu) }]} />
    </div>
    <div class="panel chart-panel">
      <h2>Memory</h2>
      <Chart
        {ts}
        max={100}
        format={(v) => `${Math.round(v)}%`}
        series={[{ label: "Memory", color: "var(--series-1)", values: points.map((p) => (p.memTotal ? (p.memUsed / p.memTotal) * 100 : null)) }]}
      />
    </div>
    <div class="panel chart-panel wide">
      <h2>Network</h2>
      <Chart
        {ts}
        format={(v) => rate(v)}
        series={[
          { label: "In", color: "var(--series-1)", values: points.map((p) => p.netRx) },
          { label: "Out", color: "var(--series-2)", values: points.map((p) => p.netTx) },
        ]}
      />
    </div>
  </div>
</section>

<style>
  section + section {
    margin-top: 40px;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 16px;
  }
  .tile {
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .big {
    font-size: 32px;
    line-height: 40px;
    font-weight: 700;
  }
  .net {
    display: flex;
    flex-direction: column;
    font-size: 18px;
    line-height: 28px;
    font-weight: 700;
    min-height: 60px;
    justify-content: center;
  }
  .sub {
    font-size: 12px;
    min-height: 18px;
  }
  .section-head {
    display: flex;
    align-items: center;
    gap: 16px;
    margin-bottom: 16px;
  }
  .section-head .btn,
  .section-head .seg {
    margin-left: auto;
  }
  .count {
    font-size: 12px;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .row {
    display: grid;
    grid-template-columns: minmax(200px, 2fr) repeat(4, minmax(80px, 1fr)) auto;
    align-items: center;
    gap: 16px;
    padding: 12px 16px;
  }
  .row:hover {
    border-color: var(--border-strong);
  }
  .row-main {
    display: flex;
    align-items: center;
    gap: 16px;
    text-decoration: none;
    min-width: 0;
  }
  .name {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .name strong {
    font-size: 15px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meta {
    font-size: 12px;
  }
  .cell {
    display: flex;
    flex-direction: column;
    font-size: 13px;
  }
  .k {
    font-family: var(--font-mono);
    font-size: 10px;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--muted);
  }
  .actions {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
  }
  .empty {
    padding: 48px 24px;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 12px;
  }
  .empty p {
    max-width: 420px;
    margin: 0 0 12px;
  }
  .empty h3 {
    font-size: 18px;
  }
  .empty-blocks {
    display: flex;
    gap: 4px;
  }
  .empty-blocks i {
    width: 16px;
    height: 16px;
    border: 2px solid var(--border-strong);
  }
  .empty-blocks i:last-child {
    background: var(--accent);
    border-color: var(--accent);
  }
  .seg {
    display: flex;
    border: 2px solid var(--border-strong);
  }
  .seg button {
    font-family: var(--font-mono);
    font-size: 12px;
    font-weight: 700;
    padding: 6px 12px;
    border: none;
    background: transparent;
    color: var(--muted);
    cursor: pointer;
  }
  .seg button + button {
    border-left: 2px solid var(--border-strong);
  }
  .seg button.on {
    background: var(--text);
    color: var(--bg);
  }
  .charts {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px;
  }
  .chart-panel {
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
  }
  .wide {
    grid-column: 1 / -1;
  }
  @media (max-width: 1000px) {
    .tiles {
      grid-template-columns: repeat(2, 1fr);
    }
    .row {
      grid-template-columns: 1fr auto;
    }
    .row .cell {
      display: none;
    }
    .charts {
      grid-template-columns: 1fr;
    }
  }
</style>
