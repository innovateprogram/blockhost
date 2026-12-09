<script lang="ts">
  import { onMount } from "svelte";
  import { api, type ServerPoint, type ServerState } from "../lib/api";
  import { app, navigate, removeServer, upsertServer } from "../lib/state.svelte";
  import { bytes, duration, isActive, mb, pct, typeLabel } from "../lib/format";
  import StatusBlock from "../lib/components/StatusBlock.svelte";
  import Meter from "../lib/components/Meter.svelte";
  import Chart from "../lib/components/Chart.svelte";
  import Console from "../lib/components/Console.svelte";
  import Files from "./server/Files.svelte";
  import Backups from "./server/Backups.svelte";
  import Plugins from "./server/Plugins.svelte";
  import ServerSettings from "./server/ServerSettings.svelte";
  import Modal from "../lib/components/Modal.svelte";
  import type { ServerTab } from "../lib/state.svelte";

  let { id, tab }: { id: string; tab: ServerTab } = $props();

  const sv = $derived(app.servers.find((s) => s.id === id));

  const tabList = $derived<{ id: ServerTab; label: string }[]>([
    { id: "console", label: "Console" },
    { id: "files", label: "Files" },
    { id: "backups", label: "Backups" },
    { id: "plugins", label: sv?.type === "fabric" ? "Mods" : "Plugins" },
    { id: "settings", label: "Settings" },
  ]);
  type Action = "start" | "stop" | "restart" | "kill" | "install";
  let pending = $state<Action | "delete" | null>(null);
  let error = $state("");
  let confirmDelete = $state(false);
  let deleteBackups = $state(false);
  let points = $state<ServerPoint[]>([]);
  let now = $state(Date.now());

  async function loadHistory() {
    try {
      points = (await api.serverHistory(id, 60)).points;
    } catch {}
  }

  onMount(() => {
    loadHistory();
    const h = window.setInterval(loadHistory, 15000);
    const c = window.setInterval(() => (now = Date.now()), 1000);
    return () => {
      window.clearInterval(h);
      window.clearInterval(c);
    };
  });

  function onState(s: ServerState) {
    if (sv && sv.state !== s) upsertServer({ ...sv, state: s });
  }

  const optimistic: Partial<Record<Action, ServerState>> = {
    start: "starting",
    stop: "stopping",
    restart: "stopping",
    kill: "stopping",
    install: "installing",
  };

  async function refreshServer() {
    try {
      upsertServer(await api.server(id));
    } catch {}
  }

  async function act(action: Action) {
    if (pending || !sv) return;
    pending = action;
    error = "";
    const next = optimistic[action];
    if (next) upsertServer({ ...sv, state: next });
    try {
      upsertServer(await api.action(id, action));
    } catch (e) {
      error = (e as Error).message;
      await refreshServer();
    } finally {
      pending = null;
    }
  }

  const transitional = $derived(
    sv?.state === "starting" || sv?.state === "stopping" || sv?.state === "installing",
  );

  $effect(() => {
    if (!transitional) return;
    const t = window.setInterval(refreshServer, 1000);
    return () => window.clearInterval(t);
  });

  async function del() {
    pending = "delete";
    error = "";
    try {
      await api.remove(id, deleteBackups);
      confirmDelete = false;
      removeServer(id);
      navigate("/");
    } catch (e) {
      error = (e as Error).message;
      confirmDelete = false;
    } finally {
      pending = null;
    }
  }

  const uptime = $derived(sv?.startedAt ? (now - Date.parse(sv.startedAt)) / 1000 : 0);
  const memPct = $derived(sv ? (sv.mem / (sv.ramMB * 1024 * 1024)) * 100 : 0);
  const ts = $derived(points.map((p) => p.ts));
  const canStart = $derived(sv?.state === "stopped" || sv?.state === "crashed");
  const canStop = $derived(sv?.state === "running" || sv?.state === "starting");
  const canDelete = $derived(sv?.state === "stopped" || sv?.state === "crashed" || sv?.state === "install_failed");
</script>

{#if !sv}
  {#if app.serversLoaded}
    <div class="panel missing">
      <h1>Server not found</h1>
      <a class="btn" href="#/">Back to servers</a>
    </div>
  {/if}
{:else}
  <div class="head">
    <div class="title">
      <a class="back mono muted" href="#/">&larr; Servers</a>
      <div class="name-row">
        <StatusBlock state={sv.state} size={20} />
        <h1>{sv.name}</h1>
      </div>
      <div class="meta mono muted">
        <span>{typeLabel[sv.type]} {sv.version}</span>
        <span>Port {sv.port}</span>
        <span>{mb(sv.ramMB)} RAM</span>
        {#if sv.javaMajor}<span>Java {sv.javaMajor}</span>{/if}
      </div>
    </div>
    <div class="actions">
      {#if sv.state === "install_failed"}
        <button class="btn primary" disabled={!!pending} onclick={() => act("install")}>Retry install</button>
      {:else if canStart}
        <button class="btn primary" disabled={!!pending} onclick={() => act("start")}>
          {pending === "start" ? "Starting..." : "Start"}
        </button>
      {:else}
        <button class="btn" disabled={!!pending || !canStop} onclick={() => act("stop")}>
          {sv.state === "stopping" ? "Stopping..." : "Stop"}
        </button>
      {/if}
      <button class="btn" disabled={!!pending || !(canStart || canStop)} onclick={() => act("restart")}>Restart</button>
      {#if sv.state === "stopping" || sv.state === "starting"}
        <button
          class="btn danger"
          disabled={pending === "kill" || (!!pending && pending !== "stop" && pending !== "restart")}
          title="End the Java process immediately without saving"
          onclick={() => act("kill")}
        >
          {pending === "kill" ? "Killing..." : "Kill"}
        </button>
      {/if}
      <button
        class="btn danger"
        disabled={!!pending || !canDelete}
        onclick={() => {
          deleteBackups = false;
          confirmDelete = true;
        }}
        title={canDelete ? "" : "Stop the server first"}
      >
        Delete
      </button>
    </div>
  </div>

  {#if error}<div class="error-box">{error}</div>{/if}
  {#if sv.error && (sv.state === "crashed" || sv.state === "install_failed")}
    <div class="error-box">{sv.error}</div>
  {/if}

  {#if sv.task}
    <div class="warn-box task">A {sv.task} is in progress.</div>
  {/if}

  <nav class="tabs" aria-label="Server sections">
    {#each tabList as t}
      <a href="#/servers/{sv.id}/{t.id}" class:active={tab === t.id}>{t.label}</a>
    {/each}
  </nav>

  {#if tab === "files"}
    <Files serverId={sv.id} running={sv.state === "running" || sv.state === "starting"} />
  {:else if tab === "backups"}
    <Backups serverId={sv.id} stopped={sv.state === "stopped" || sv.state === "crashed"} task={sv.task} />
  {:else if tab === "plugins"}
    <Plugins serverId={sv.id} task={sv.task} />
  {:else if tab === "settings"}
    <ServerSettings server={sv} />
  {:else}
  <div class="layout">
    <div class="console-wrap">
      <Console serverId={sv.id} serverState={sv.state} onstate={onState} />
    </div>
    <aside>
      <div class="panel box">
        <h2>Status</h2>
        <dl>
          <dt>State</dt>
          <dd><StatusBlock state={sv.state} size={0} label /></dd>
          <dt>Uptime</dt>
          <dd class="num">{sv.startedAt && isActive(sv.state) ? duration(uptime) : "-"}</dd>
          <dt>TPS</dt>
          <dd class="num">{sv.tps != null ? sv.tps.toFixed(1) : "-"}</dd>
          <dt>CPU</dt>
          <dd class="num">{isActive(sv.state) ? pct(sv.cpu) : "-"}</dd>
        </dl>
        <div class="mem">
          <div class="mem-head">
            <span class="k">Memory</span>
            <span class="num">{isActive(sv.state) ? `${bytes(sv.mem)} / ${mb(sv.ramMB)}` : "-"}</span>
          </div>
          <Meter value={isActive(sv.state) ? memPct : 0} />
        </div>
      </div>

      <div class="panel box">
        <h2>Players <span class="num pc">{sv.state === "running" ? `${sv.playerCount}/${sv.maxPlayers}` : ""}</span></h2>
        {#if sv.state !== "running"}
          <p class="muted small">Server is not running.</p>
        {:else if sv.players.length === 0}
          <p class="muted small">Nobody online.</p>
        {:else}
          <ul class="players">
            {#each sv.players as p}
              <li><i aria-hidden="true"></i><span class="mono">{p}</span></li>
            {/each}
          </ul>
        {/if}
      </div>

      <div class="panel box">
        <h2>CPU · last hour</h2>
        <Chart {ts} height={100} format={(v) => `${Math.round(v)}%`} series={[{ label: "CPU", color: "var(--series-1)", values: points.map((p) => p.cpu) }]} />
      </div>
      <div class="panel box">
        <h2>Memory · last hour</h2>
        <Chart {ts} height={100} max={sv.ramMB * 1024 * 1024 * 1.2} format={(v) => bytes(v, 1)} series={[{ label: "Memory", color: "var(--series-1)", values: points.map((p) => p.mem) }]} />
      </div>
      <div class="panel box">
        <h2>Players · last hour</h2>
        <Chart {ts} height={100} format={(v) => `${Math.round(v)}`} series={[{ label: "Players", color: "var(--series-1)", values: points.map((p) => p.players) }]} />
      </div>
    </aside>
  </div>
  {/if}

  {#if confirmDelete}
    <Modal title="Delete {sv.name}" onclose={() => (confirmDelete = false)}>
      <p class="modal-text">Permanently delete this server and all of its files, including the world? This cannot be undone.</p>
      <label class="check-row">
        <input type="checkbox" bind:checked={deleteBackups} />
        <span>Also delete its backups</span>
      </label>
      <p class="muted modal-note">
        {deleteBackups ? "The backups will be deleted too." : "Backups are kept in the backups folder in the BlockHost data directory."}
      </p>
      {#snippet actions()}
        <button class="btn" onclick={() => (confirmDelete = false)}>Cancel</button>
        <button class="btn danger" disabled={pending === "delete"} onclick={del}>
          {pending === "delete" ? "Deleting..." : deleteBackups ? "Delete server and backups" : "Delete server"}
        </button>
      {/snippet}
    </Modal>
  {/if}
{/if}

<style>
  .modal-text {
    margin: 0;
    font-size: 14px;
  }
  .check-row {
    display: flex;
    align-items: center;
    gap: 12px;
    cursor: pointer;
    font-size: 14px;
  }
  .modal-note {
    margin: 0;
    font-size: 12px;
  }
  .missing {
    padding: 48px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 16px;
  }
  .head {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 24px;
    flex-wrap: wrap;
    margin-bottom: 24px;
  }
  .title {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .back {
    font-size: 12px;
    text-decoration: none;
  }
  .back:hover {
    color: var(--text);
  }
  .name-row {
    display: flex;
    align-items: center;
    gap: 16px;
  }
  .name-row h1 {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 20px;
    font-size: 12px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
  }
  .error-box,
  .task {
    margin-bottom: 16px;
  }
  .tabs {
    margin-bottom: 16px;
  }
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 320px;
    gap: 16px;
    align-items: start;
  }
  .console-wrap {
    height: calc(100vh - 290px);
    min-height: 420px;
    position: sticky;
    top: 80px;
  }
  aside {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .box {
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  dl {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 8px 16px;
    margin: 0;
    font-size: 13px;
  }
  dt,
  .k {
    font-family: var(--font-mono);
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--muted);
    align-self: center;
  }
  dd {
    margin: 0;
    text-align: right;
  }
  .mem {
    display: flex;
    flex-direction: column;
    gap: 8px;
    font-size: 13px;
  }
  .mem-head {
    display: flex;
    justify-content: space-between;
  }
  .pc {
    float: right;
    color: var(--text);
  }
  .small {
    font-size: 13px;
    margin: 0;
  }
  .players {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 240px;
    overflow: auto;
  }
  .players li {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 13px;
  }
  .players i {
    width: 8px;
    height: 8px;
    background: var(--accent);
  }
  @media (max-width: 1000px) {
    .layout {
      grid-template-columns: 1fr;
    }
    .console-wrap {
      position: static;
      height: 60vh;
    }
  }
</style>
