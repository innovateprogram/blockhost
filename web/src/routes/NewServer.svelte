<script lang="ts">
  import { onMount } from "svelte";
  import { api, type ServerType, type Version } from "../lib/api";
  import { app, navigate, upsertServer } from "../lib/state.svelte";
  import { mb } from "../lib/format";

  const types: { id: ServerType; label: string; desc: string; recommended?: boolean }[] = [
    { id: "paper", label: "Paper", desc: "Fastest on old hardware. Supports Bukkit and Paper plugins.", recommended: true },
    { id: "vanilla", label: "Vanilla", desc: "The official Mojang server." },
    { id: "fabric", label: "Fabric", desc: "Lightweight loader for Fabric mods." },
  ];

  let name = $state("My Server");
  let type = $state<ServerType>("paper");
  let versions = $state<Version[]>([]);
  let versionsError = $state("");
  let loadingVersions = $state(false);
  let showUnstable = $state(false);
  let version = $state("");
  let memTotalMB = $state(4096);
  let ramMB = $state(2048);
  let port = $state(25565);
  let eula = $state(false);
  let submitting = $state(false);
  let error = $state("");

  const maxRAM = $derived(Math.max(1024, Math.floor((memTotalMB - 1024) / 256) * 256));
  const safeRAM = $derived(Math.max(0, memTotalMB - 2048));
  const ramWarn = $derived(ramMB > safeRAM);
  const shown = $derived(versions.filter((v) => showUnstable || v.stable));

  onMount(async () => {
    try {
      const sys = await api.system();
      memTotalMB = Math.floor(sys.memTotal / (1024 * 1024));
      ramMB = Math.min(ramMB, maxRAM, Math.max(512, Math.floor(safeRAM / 256) * 256));
    } catch {}
    const used = new Set(app.servers.map((s) => s.port));
    while (used.has(port)) port++;
  });

  let seq = 0;
  async function loadVersions(t: ServerType) {
    const mine = ++seq;
    loadingVersions = true;
    versionsError = "";
    versions = [];
    version = "";
    try {
      const v = await api.versions(t);
      if (mine !== seq) return;
      versions = v;
      version = v.find((x) => x.stable)?.id ?? v[0]?.id ?? "";
    } catch (e) {
      if (mine === seq) versionsError = (e as Error).message;
    } finally {
      if (mine === seq) loadingVersions = false;
    }
  }

  $effect(() => {
    loadVersions(type);
  });

  $effect(() => {
    if (!showUnstable && version && !versions.find((v) => v.id === version)?.stable) {
      version = shown[0]?.id ?? "";
    }
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    error = "";
    submitting = true;
    try {
      const sv = await api.create({ name, type, version, ramMB, port, eula });
      upsertServer(sv);
      navigate(`/servers/${sv.id}`);
    } catch (err) {
      error = (err as Error).message;
    } finally {
      submitting = false;
    }
  }
</script>

<div class="wrap">
  <a class="back mono muted" href="#/">&larr; Servers</a>
  <h1>New server</h1>

  <form class="panel form" onsubmit={submit}>
    <label class="field">
      <span>Name</span>
      <input type="text" bind:value={name} maxlength="48" required />
    </label>

    <fieldset>
      <legend class="field-label">Type</legend>
      <div class="types">
        {#each types as t}
          <label class="type" class:on={type === t.id}>
            <input type="radio" name="type" value={t.id} bind:group={type} />
            <span class="type-name mono">{t.label}{#if t.recommended}<span class="rec">Recommended</span>{/if}</span>
            <span class="type-desc muted">{t.desc}</span>
          </label>
        {/each}
      </div>
    </fieldset>

    <div class="grid2">
      <label class="field">
        <span>Version</span>
        <select bind:value={version} disabled={loadingVersions || !!versionsError} required>
          {#if loadingVersions}
            <option value="">Loading versions...</option>
          {:else}
            {#each shown as v}
              <option value={v.id}>{v.id}{v.stable ? "" : " (preview)"}</option>
            {/each}
          {/if}
        </select>
      </label>
      <label class="check">
        <input type="checkbox" bind:checked={showUnstable} />
        <span>Show snapshots and pre-releases</span>
      </label>
    </div>
    {#if versionsError}<div class="error-box">Could not load versions: {versionsError}</div>{/if}

    <div class="field">
      <div class="ram-head">
        <span class="field-label">Memory</span>
        <span class="num ram-val">{mb(ramMB)}</span>
      </div>
      <input type="range" min="512" max={maxRAM} step="256" bind:value={ramMB} aria-label="Memory in MB" />
      <div class="ram-scale muted num">
        <span>512 MB</span>
        <span>{mb(maxRAM)} max ({mb(memTotalMB)} installed)</span>
      </div>
      {#if ramWarn}<div class="warn-box">{mb(ramMB)} is more than total RAM minus 2 GB ({mb(safeRAM)}). The system and other servers may run out of memory.</div>{/if}
    </div>

    <label class="field port">
      <span>Port</span>
      <input type="number" min="1024" max="65535" bind:value={port} required />
    </label>

    <label class="check eula">
      <input type="checkbox" bind:checked={eula} required />
      <span>
        I accept the
        <a href="https://aka.ms/MinecraftEULA" target="_blank" rel="noreferrer">Minecraft End User License Agreement</a>.
      </span>
    </label>

    {#if error}<div class="error-box">{error}</div>{/if}

    <div class="foot">
      <a class="btn ghost" href="#/">Cancel</a>
      <button class="btn primary" type="submit" disabled={submitting || !eula || !version || !name.trim()}>
        {submitting ? "Creating..." : "Create server"}
      </button>
    </div>
  </form>
</div>

<style>
  .wrap {
    max-width: 720px;
    margin: 0 auto;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .back {
    font-size: 12px;
    text-decoration: none;
  }
  .back:hover {
    color: var(--text);
  }
  .form {
    padding: 24px;
    display: flex;
    flex-direction: column;
    gap: 24px;
  }
  fieldset {
    border: none;
    padding: 0;
    margin: 0;
  }
  legend {
    margin-bottom: 8px;
  }
  .types {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 8px;
  }
  .type {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 12px 16px;
    border: 2px solid var(--border-strong);
    cursor: pointer;
  }
  .type input {
    position: absolute;
    opacity: 0;
    pointer-events: none;
  }
  .type:has(input:focus-visible) {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .type.on {
    border-color: var(--accent);
    background: var(--surface-2);
  }
  .type.on .type-name::before {
    background: var(--accent);
    border-color: var(--accent);
  }
  .type-name {
    font-weight: 700;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .type-name::before {
    content: "";
    width: 10px;
    height: 10px;
    border: 2px solid var(--muted);
  }
  .rec {
    margin-left: auto;
    font-size: 10px;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    background: var(--accent);
    color: var(--accent-text);
    padding: 1px 6px;
  }
  .type-desc {
    font-size: 12px;
  }
  .grid2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px;
    align-items: end;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 12px;
    cursor: pointer;
    min-height: 40px;
  }
  .ram-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .ram-val {
    font-size: 20px;
    font-weight: 700;
  }
  .ram-scale {
    display: flex;
    justify-content: space-between;
    font-size: 11px;
  }
  .port {
    max-width: 200px;
  }
  .eula {
    padding: 12px 16px;
    border: 2px solid var(--border);
    background: var(--surface-2);
  }
  .eula a {
    color: var(--text);
    text-decoration-color: var(--accent);
    text-decoration-thickness: 2px;
  }
  .foot {
    display: flex;
    justify-content: flex-end;
    gap: 16px;
    padding-top: 8px;
  }
  @media (max-width: 640px) {
    .types,
    .grid2 {
      grid-template-columns: 1fr;
    }
  }
</style>
