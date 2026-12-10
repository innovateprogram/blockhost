<script lang="ts">
  import { api, type PluginHit, type PluginList } from "../../lib/api";
  import { bytes } from "../../lib/format";
  import Modal from "../../lib/components/Modal.svelte";
  import JobLog from "../../lib/components/JobLog.svelte";
  import Toggle from "../../lib/components/Toggle.svelte";

  let { serverId, task }: { serverId: string; task?: string } = $props();

  let list = $state<PluginList | null>(null);
  let loading = $state(false);
  let error = $state("");
  let jobId = $state<string | null>(null);
  let query = $state("");
  let hits = $state<PluginHit[]>([]);
  let total = $state(0);
  let searching = $state(false);
  let searchError = $state("");
  let confirmRemove = $state<string | null>(null);
  let timer: ReturnType<typeof setTimeout> | undefined;

  const word = $derived(list?.kind === "mod" ? "mod" : "plugin");
  const updates = $derived((list?.items ?? []).filter((p) => p.latest && p.enabled) ?? []);

  async function load() {
    loading = true;
    try {
      const l = await api.plugins(serverId);
      list = { ...l, items: l.items ?? [] };
      error = "";
    } catch (e) {
      error = (e as Error).message;
    }
    loading = false;
  }

  async function search(offset = 0) {
    if (!list?.available) return;
    searching = true;
    searchError = "";
    const id = serverId;
    const q = query;
    try {
      const r = await api.searchPlugins(id, q, offset);
      if (id !== serverId || q !== query) return;
      hits = offset ? [...hits, ...r.hits] : r.hits;
      total = r.total_hits;
    } catch (e) {
      searchError = (e as Error).message;
    }
    searching = false;
  }

  $effect(() => {
    serverId;
    list = null;
    hits = [];
    jobId = null;
    query = "";
    load().then(() => search());
    api.serverJobs(serverId).then((jobs) => {
      const j = jobs.find((x) => x.kind === "plugins" && x.status === "running");
      if (j) jobId = j.id;
    }).catch(() => {});
  });

  function typed() {
    clearTimeout(timer);
    timer = setTimeout(() => search(), 350);
  }

  async function run(fn: () => Promise<{ id: string }>) {
    error = "";
    try {
      jobId = (await fn()).id;
    } catch (e) {
      error = (e as Error).message;
    }
  }

  function done() {
    load();
    if (hits.length) search();
  }

  async function toggle(file: string, on: boolean) {
    error = "";
    try {
      await api.setPlugin(serverId, file, on);
    } catch (e) {
      error = (e as Error).message;
    }
    load();
  }

  async function remove() {
    const file = confirmRemove!;
    confirmRemove = null;
    error = "";
    if (list) list = { ...list, items: list.items.filter((p) => p.file !== file) };
    try {
      await api.removePlugin(serverId, file);
    } catch (e) {
      error = (e as Error).message;
    }
    load();
    if (hits.length) search();
  }

  function count(n: number) {
    if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
    if (n >= 1000) return `${Math.round(n / 1000)}k`;
    return String(n);
  }
</script>

{#if list && !list.available}
  <div class="panel section">
    <h2>Plugins and mods</h2>
    <p class="muted">{list.reason}</p>
  </div>
{:else}
  <div class="grid">
    <div class="panel section">
      <div class="section-title">
        <h2>Installed {word}s</h2>
        {#if updates.length}
          <button class="btn primary small" disabled={!!task} onclick={() => run(() => api.updatePlugins(serverId))}>Update all ({updates.length})</button>
        {/if}
      </div>
      <p class="muted small">Files in the <span class="mono">{list?.dir ?? ""}</span> folder. Changes apply when the server restarts.</p>
      {#if error}<div class="error-box">{error}</div>{/if}
      {#if list?.lookupError}<p class="muted small">Could not check Modrinth for names and updates: {list.lookupError}</p>{/if}
      {#if jobId}<JobLog jobId={jobId} ondone={done} />{/if}
      {#if !list && loading}
        <p class="muted small mono">Loading...</p>
      {:else if list && list.items.length === 0}
        <div class="empty muted">No {word}s yet. Find one on the right.</div>
      {:else if list}
        <ul class="items">
          {#each list.items as p (p.file)}
            <li class:off={!p.enabled}>
              {#if p.icon}<img src={p.icon} alt="" loading="lazy" />{:else}<span class="ph"></span>{/if}
              <div class="info">
                <b>{p.title || p.file}</b>
                <span class="mono small muted">{p.version ? `${p.version} · ` : ""}{bytes(p.size)}{p.title ? ` · ${p.file}` : ""}</span>
                {#if p.latest && p.enabled}<span class="upd small">Update available: {p.latest}</span>{/if}
              </div>
              <div class="acts">
                {#if p.latest && p.enabled}
                  <button class="btn small" disabled={!!task} onclick={() => run(() => api.updatePlugins(serverId, [p.file]))}>Update</button>
                {/if}
                <Toggle checked={p.enabled} label="Enabled" onchange={(v) => toggle(p.file, v)} />
                <button class="btn small ghost danger" onclick={() => (confirmRemove = p.file)}>Remove</button>
              </div>
            </li>
          {/each}
        </ul>
      {/if}
    </div>

    <div class="panel section">
      <h2>Find {word}s</h2>
      <p class="muted small">From Modrinth, showing {word}s made for Minecraft {list?.minecraft ?? ""}. Anything they need is installed with them.</p>
      <input type="search" placeholder="Search Modrinth" bind:value={query} oninput={typed} />
      {#if searchError}<div class="error-box">{searchError}</div>{/if}
      <ul class="items">
        {#each hits as h (h.project_id)}
          <li>
            {#if h.icon_url}<img src={h.icon_url} alt="" loading="lazy" />{:else}<span class="ph"></span>{/if}
            <div class="info">
              <a href="https://modrinth.com/{list?.kind ?? 'plugin'}/{h.slug}" target="_blank" rel="noreferrer"><b>{h.title}</b></a>
              <span class="small muted">by {h.author} · {count(h.downloads)} downloads</span>
              <span class="small desc">{h.description}</span>
            </div>
            <div class="acts">
              {#if h.installed}
                <span class="small muted">Installed</span>
              {:else}
                <button class="btn small primary" disabled={!!task} onclick={() => run(() => api.installPlugin(serverId, h.project_id))}>Install</button>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
      {#if searching}
        <p class="muted small mono">Searching...</p>
      {:else if hits.length === 0}
        <div class="empty muted">Nothing found.</div>
      {:else if hits.length < total}
        <button class="btn small" onclick={() => search(hits.length)}>Show more</button>
      {/if}
    </div>
  </div>
{/if}

{#if confirmRemove}
  <Modal title="Remove {word}" onclose={() => (confirmRemove = null)}>
    <p>Delete <b class="mono">{confirmRemove}</b>? Its settings folder is kept.</p>
    {#snippet actions()}
      <button class="btn" onclick={() => (confirmRemove = null)}>Cancel</button>
      <button class="btn danger" onclick={remove}>Remove</button>
    {/snippet}
  </Modal>
{/if}

<style>
  .grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 16px;
    align-items: start;
  }
  .small {
    font-size: 13px;
    margin: 0;
  }
  .empty {
    border: 2px dashed var(--border);
    padding: 32px;
    text-align: center;
  }
  input[type="search"] {
    width: 100%;
  }
  .items {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
  }
  .items li {
    display: flex;
    gap: 12px;
    align-items: center;
    padding: 10px 0;
    border-bottom: 1px solid var(--border);
  }
  .items li.off .info {
    opacity: 0.55;
  }
  .items img,
  .ph {
    width: 40px;
    height: 40px;
    flex: none;
    object-fit: cover;
    background: var(--surface-2);
  }
  .info {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .info a {
    color: inherit;
    text-decoration: none;
  }
  .info a:hover {
    text-decoration: underline;
  }
  .info .mono {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .desc {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .upd {
    color: var(--accent);
    font-weight: 600;
  }
  .acts {
    display: flex;
    gap: 8px;
    align-items: center;
    flex: none;
  }
  .acts .btn {
    height: 28px;
    padding: 0 8px;
    font-size: 11px;
  }
  @media (max-width: 1100px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
</style>
