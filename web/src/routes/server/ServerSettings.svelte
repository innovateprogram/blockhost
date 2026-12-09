<script lang="ts">
  import { api, type CrossplayStatus, type Player, type Property, type PublicStatus, type Server } from "../../lib/api";
  import { upsertServer } from "../../lib/state.svelte";
  import { mb } from "../../lib/format";
  import Toggle from "../../lib/components/Toggle.svelte";
  import JobLog from "../../lib/components/JobLog.svelte";

  let { server }: { server: Server } = $props();

  type Field =
    | { key: string; label: string; kind: "text" }
    | { key: string; label: string; kind: "number"; min: number; max: number }
    | { key: string; label: string; kind: "bool" }
    | { key: string; label: string; kind: "select"; options: string[] };

  const fields: Field[] = [
    { key: "motd", label: "Message of the day", kind: "text" },
    { key: "max-players", label: "Max players", kind: "number", min: 1, max: 1000 },
    { key: "gamemode", label: "Game mode", kind: "select", options: ["survival", "creative", "adventure", "spectator"] },
    { key: "difficulty", label: "Difficulty", kind: "select", options: ["peaceful", "easy", "normal", "hard"] },
    { key: "view-distance", label: "View distance", kind: "number", min: 3, max: 32 },
    { key: "simulation-distance", label: "Simulation distance", kind: "number", min: 3, max: 32 },
    { key: "spawn-protection", label: "Spawn protection radius", kind: "number", min: 0, max: 1000 },
    { key: "level-seed", label: "World seed (new worlds only)", kind: "text" },
    { key: "pvp", label: "PvP", kind: "bool" },
    { key: "online-mode", label: "Online mode (verify accounts)", kind: "bool" },
    { key: "white-list", label: "Whitelist", kind: "bool" },
    { key: "enforce-whitelist", label: "Kick players not on the whitelist", kind: "bool" },
    { key: "allow-flight", label: "Allow flight", kind: "bool" },
    { key: "hardcore", label: "Hardcore", kind: "bool" },
  ];
  const known = new Set(fields.map((f) => f.key));

  let name = $state("");
  let ram = $state(1024);
  let port = $state(25565);
  let memTotalMB = $state(4096);
  let generalError = $state("");
  let generalSaved = $state(false);

  let properties = $state<Property[]>([]);
  let values = $state<Record<string, string>>({});
  let original = $state<Record<string, string>>({});
  let propsError = $state("");
  let propsSaved = $state(false);
  let showAll = $state(false);

  let whitelist = $state<Player[]>([]);
  let ops = $state<Player[]>([]);
  let newWl = $state("");
  let newOp = $state("");
  let listError = $state("");
  let listBusy = $state(false);

  let radius = $state(2000);
  let cross = $state<CrossplayStatus | null>(null);
  let crossJob = $state<string | null>(null);
  let crossError = $state("");
  let pregenJob = $state<string | null>(null);
  let pregenError = $state("");

  let pub = $state<PublicStatus | null>(null);
  let pubBusy = $state(false);
  let pubError = $state("");
  const pubAddress = $derived(pub ? (pub.hostname || pub.externalIP) + (pub.port === 25565 ? "" : `:${pub.port}`) : "");

  const changed = $derived(Object.keys(values).filter((k) => values[k] !== original[k]));
  const maxRAM = $derived(Math.max(1024, Math.floor((memTotalMB - 1024) / 256) * 256));
  const safeRAM = $derived(Math.max(0, memTotalMB - 2048));
  const ramWarn = $derived(ram > safeRAM);
  const stopped = $derived(server.state === "stopped" || server.state === "crashed" || server.state === "install_failed");
  const generalDirty = $derived(name !== server.name || ram !== server.ramMB || port !== server.port);

  async function loadProps() {
    try {
      properties = await api.properties(server.id);
      const v: Record<string, string> = {};
      for (const p of properties) if (!p.managed) v[p.key] = p.value;
      values = { ...v };
      original = { ...v };
    } catch (e) {
      propsError = (e as Error).message;
    }
  }

  async function loadLists() {
    try {
      [whitelist, ops] = await Promise.all([api.players(server.id, "whitelist"), api.players(server.id, "ops")]);
    } catch (e) {
      listError = (e as Error).message;
    }
  }

  $effect(() => {
    const id = server.id;
    name = server.name;
    ram = server.ramMB;
    port = server.port;
    loadProps();
    loadLists();
    pub = null;
    loadPublic(id);
    cross = null;
    crossJob = null;
    crossError = "";
    loadCrossplay(id);
    api.system().then((s) => (memTotalMB = Math.floor(s.memTotal / 1048576))).catch(() => {});
    api.serverJobs(id).then((jobs) => {
      const j = jobs.find((x) => x.kind === "pregen" && x.status === "running");
      if (j) pregenJob = j.id;
      const c = jobs.find((x) => x.kind === "crossplay" && x.status === "running");
      if (c) crossJob = c.id;
    }).catch(() => {});
  });

  async function loadCrossplay(id: string) {
    try {
      const st = await api.crossplay(id);
      if (id === server.id) cross = st;
    } catch (e) {
      crossError = (e as Error).message;
    }
  }

  async function setCrossplay(on: boolean) {
    crossError = "";
    try {
      crossJob = (await api.setCrossplay(server.id, on)).id;
    } catch (e) {
      crossError = (e as Error).message;
    }
  }

  async function loadPublic(id: string) {
    try {
      const st = await api.publicStatus(id);
      if (id !== server.id) return;
      pub = st;
      if (st.state === "working") setTimeout(() => id === server.id && loadPublic(id), 3000);
    } catch (e) {
      pubError = (e as Error).message;
    }
  }

  async function publicAction(fn: () => Promise<PublicStatus>) {
    const id = server.id;
    pubBusy = true;
    pubError = "";
    try {
      const st = await fn();
      if (id === server.id) pub = st;
      upsertServer({ ...server, public: st.enabled });
    } catch (e) {
      pubError = (e as Error).message;
    } finally {
      pubBusy = false;
    }
  }

  async function saveGeneral() {
    generalError = "";
    generalSaved = false;
    try {
      const body: { name?: string; ramMB?: number; port?: number } = {};
      if (name !== server.name) body.name = name;
      if (ram !== server.ramMB) body.ramMB = ram;
      if (port !== server.port) body.port = port;
      upsertServer(await api.update(server.id, body));
      generalSaved = true;
    } catch (e) {
      generalError = (e as Error).message;
    }
  }

  async function saveProps() {
    propsError = "";
    propsSaved = false;
    const body: Record<string, string> = {};
    for (const k of changed) body[k] = values[k];
    try {
      await api.setProperties(server.id, body);
      await loadProps();
      propsSaved = true;
    } catch (e) {
      propsError = (e as Error).message;
    }
  }

  async function changeList(list: "whitelist" | "ops", player: string, add: boolean) {
    listError = "";
    listBusy = true;
    try {
      const res = add ? await api.addPlayer(server.id, list, player) : await api.removePlayer(server.id, list, player);
      if (list === "whitelist") {
        whitelist = res;
        if (add) newWl = "";
      } else {
        ops = res;
        if (add) newOp = "";
      }
    } catch (e) {
      listError = (e as Error).message;
    } finally {
      listBusy = false;
    }
  }

  async function pregen() {
    pregenError = "";
    try {
      const j = await api.pregen(server.id, radius);
      pregenJob = j.id;
    } catch (e) {
      pregenError = (e as Error).message;
    }
  }

  async function cancelPregen() {
    pregenError = "";
    try {
      await api.cancelPregen(server.id);
    } catch (e) {
      pregenError = (e as Error).message;
    }
  }

  const others = $derived(properties.filter((p) => !known.has(p.key)));
</script>

<div class="grid">
  <div class="col">
    <div class="panel section">
      <h2>General</h2>
      <label class="field">
        <span>Name</span>
        <input type="text" bind:value={name} maxlength="48" />
      </label>
      <div class="field">
        <div class="ram-head">
          <span class="field-label">Memory</span>
          <span class="num ram-val">{mb(ram)}</span>
        </div>
        <input type="range" min="512" max={maxRAM} step="256" bind:value={ram} aria-label="Memory in MB" />
        {#if ramWarn}<div class="warn-box">{mb(ram)} is more than total RAM minus 2 GB ({mb(safeRAM)}). The system and other servers may run out of memory.</div>{/if}
      </div>
      <label class="field">
        <span>Port</span>
        <input type="number" min="1024" max="65535" bind:value={port} disabled={!stopped} />
        {#if !stopped}<small class="muted">Stop the server to change its port.</small>{/if}
      </label>
      {#if generalError}<div class="error-box">{generalError}</div>{/if}
      <div class="row-gap end">
        {#if generalSaved && !generalDirty}<span class="ok mono">Saved. Memory changes apply on the next start.</span>{/if}
        <button class="btn primary" disabled={!generalDirty} onclick={saveGeneral}>Save</button>
      </div>
    </div>

    <div class="panel section">
      <div class="section-title">
        <h2>Game settings</h2>
        <span class="muted small">server.properties</span>
      </div>
      <div class="form-grid">
        {#each fields as f}
          {#if f.kind === "bool"}
            <div class="bool">
              <span>{f.label}</span>
              <Toggle
                checked={values[f.key] === "true"}
                label={f.label}
                onchange={(v) => (values[f.key] = v ? "true" : "false")}
              />
            </div>
          {:else if f.kind === "select"}
            <label class="field">
              <span>{f.label}</span>
              <select bind:value={values[f.key]}>
                {#each f.options as o}<option value={o}>{o}</option>{/each}
              </select>
            </label>
          {:else if f.kind === "number"}
            <label class="field">
              <span>{f.label}</span>
              <input type="number" min={f.min} max={f.max} value={values[f.key] ?? ""} oninput={(e) => (values[f.key] = (e.currentTarget as HTMLInputElement).value)} />
            </label>
          {:else}
            <label class="field" class:wide={f.key === "motd"}>
              <span>{f.label}</span>
              <input type="text" bind:value={values[f.key]} />
            </label>
          {/if}
        {/each}
      </div>

      <button class="btn small ghost all" onclick={() => (showAll = !showAll)}>
        {showAll ? "Hide" : "Show"} all properties ({others.length} more)
      </button>
      {#if showAll}
        <table class="list">
          <tbody>
            {#each others as p (p.key)}
              <tr>
                <td class="mono key">{p.key}</td>
                <td>
                  {#if p.managed}
                    <span class="muted mono">{p.key === "rcon.password" ? "hidden" : p.value} · managed by BlockHost</span>
                  {:else}
                    <input type="text" class="inline" bind:value={values[p.key]} aria-label={p.key} />
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}

      {#if propsError}<div class="error-box">{propsError}</div>{/if}
      <div class="row-gap end">
        {#if propsSaved && changed.length === 0}<span class="ok mono">Saved. Restart the server to apply.</span>{/if}
        {#if changed.length}<span class="muted small">{changed.length} unsaved change{changed.length === 1 ? "" : "s"}</span>{/if}
        <button class="btn ghost" disabled={!changed.length} onclick={() => (values = { ...original })}>Reset</button>
        <button class="btn primary" disabled={!changed.length} onclick={saveProps}>Save</button>
      </div>
    </div>
  </div>

  <div class="col">
    <div class="panel section">
      <div class="pub-head">
        <h2>Internet access</h2>
        <Toggle
          checked={!!pub?.enabled}
          disabled={pubBusy || !pub}
          label="Internet access"
          onchange={(v) => publicAction(() => api.setPublic(server.id, v))}
        />
      </div>
      <p class="muted small">Lets players outside your home network join. BlockHost asks your router to forward port {server.port} to this server (UPnP).</p>
      {#if pubBusy || pub?.state === "working"}
        <p class="muted small mono">Asking your router...</p>
      {:else if pub?.state === "open" && pub.shared}
        <div class="warn-box">
          Your router's internet address is <span class="mono">{pub.externalIP}</span>, which your internet provider shares between customers (CGNAT). Players outside your network cannot reach it. Ask your provider for a public IPv4 address, or use a tunnelling service.
        </div>
      {:else if pub?.state === "open"}
        <div class="share">
          <span class="field-label">Address for players</span>
          <span class="mono addr">{pub.externalIP ? pubAddress : "Port open"}</span>
        </div>
        {#if pub.error}<p class="muted small">{pub.error}</p>{/if}
        <p class="muted small">Only give it to people you trust, and consider turning on the whitelist.</p>
      {:else if pub?.state === "failed"}
        <div class="error-box">{pub.error}</div>
        <p class="muted small">
          To do it by hand, open your router's settings and forward TCP port <span class="mono">{pub.port}</span> to <span class="mono">{pub.localIP || "this server"}</span>.
        </p>
      {/if}
      {#if pub?.enabled && !pubBusy}
        <div><button class="btn small" onclick={() => publicAction(() => api.checkPublic(server.id))}>Check again</button></div>
      {/if}
      {#if pubError}<div class="error-box">{pubError}</div>{/if}
    </div>

    <div class="panel section">
      <div class="pub-head">
        <h2>Bedrock crossplay</h2>
        <Toggle
          checked={!!cross?.enabled}
          disabled={!cross?.available || !!crossJob || !!server.task || server.state === "installing"}
          label="Bedrock crossplay"
          onchange={setCrossplay}
        />
      </div>
      <p class="muted small">Lets players on phones, tablets, Xbox, PlayStation, Switch and Windows (Bedrock Edition) join this Java server, using Geyser and Floodgate. They do not need a Java account.</p>
      {#if cross && !cross.available}
        <p class="muted small">{cross.reason}</p>
      {:else if cross?.enabled}
        <div class="share">
          <span class="field-label">Bedrock address</span>
          <span class="mono addr">{(pub?.state === "open" && (pub.hostname || pub.externalIP)) || pub?.localIP || "this server"}</span>
          <span class="mono small muted">Port {cross.port}</span>
        </div>
        {#if cross.needsRestart}<div class="warn-box">Restart the server to apply the change.</div>{/if}
        {#if pub?.enabled && pub.state === "open" && !pub.bedrockOK}
          <p class="muted small">Your router did not open UDP port {cross.port}. Forward UDP port <span class="mono">{cross.port}</span> to <span class="mono">{pub.localIP || "this server"}</span> by hand for players outside your network.</p>
        {/if}
        <p class="muted small">Bedrock players add a server with this address and port. Their names start with a dot (.) in the whitelist and operator lists.</p>
      {/if}
      {#if crossError}<div class="error-box">{crossError}</div>{/if}
      {#if crossJob}<JobLog jobId={crossJob} ondone={() => loadCrossplay(server.id)} />{/if}
    </div>

    {#each [{ id: "whitelist" as const, title: "Whitelist", items: whitelist, bindKey: "wl" }, { id: "ops" as const, title: "Operators", items: ops, bindKey: "op" }] as l}
      <div class="panel section">
        <h2>{l.title}</h2>
        <form class="add" onsubmit={(e) => {
          e.preventDefault();
          const v = (l.id === "whitelist" ? newWl : newOp).trim();
          if (v) changeList(l.id, v, true);
        }}>
          {#if l.id === "whitelist"}
            <input type="text" bind:value={newWl} placeholder="Player name" maxlength="16" aria-label="Player to whitelist" />
          {:else}
            <input type="text" bind:value={newOp} placeholder="Player name" maxlength="16" aria-label="Player to make operator" />
          {/if}
          <button class="btn small" type="submit" disabled={listBusy}>Add</button>
        </form>
        {#if l.items.length === 0}
          <p class="muted small">Nobody yet.</p>
        {:else}
          <ul class="players">
            {#each l.items as p (p.uuid)}
              <li>
                <i aria-hidden="true"></i>
                <span class="mono">{p.name}</span>
                <button class="btn small ghost danger" disabled={listBusy} onclick={() => changeList(l.id, p.name, false)}>Remove</button>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    {/each}
    {#if listError}<div class="error-box">{listError}</div>{/if}

    {#if server.type === "paper"}
      <div class="panel section">
        <h2>Pre-generate world</h2>
        <p class="muted small">Generates chunks ahead of time with the Chunky plugin so exploring causes less lag. BlockHost installs Chunky and starts the server if needed.</p>
        <label class="field">
          <span>Radius around spawn</span>
          <select bind:value={radius}>
            {#each [500, 1000, 2000, 3000, 5000] as r}<option value={r}>{r} blocks</option>{/each}
          </select>
        </label>
        <div class="row-gap">
          <button class="btn primary" disabled={!!server.task || server.state === "installing"} onclick={pregen}>Pre-generate</button>
          <button class="btn" disabled={server.state !== "running"} onclick={cancelPregen}>Cancel</button>
        </div>
        {#if pregenError}<div class="error-box">{pregenError}</div>{/if}
        {#if pregenJob}<JobLog jobId={pregenJob} />{/if}
      </div>
    {/if}
  </div>
</div>

<style>
  .grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 360px;
    gap: 16px;
    align-items: start;
  }
  .col {
    display: flex;
    flex-direction: column;
    gap: 16px;
    min-width: 0;
  }
  .small {
    font-size: 13px;
    margin: 0;
  }
  .form-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px 24px;
  }
  .wide {
    grid-column: 1 / -1;
  }
  .bool {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    font-size: 13px;
    min-height: 40px;
  }
  .ram-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .ram-val {
    font-size: 18px;
    font-weight: 700;
  }
  .end {
    justify-content: flex-end;
  }
  .ok {
    color: var(--accent);
    font-size: 12px;
  }
  .pub-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 16px;
  }
  .pub-head h2 {
    margin: 0;
  }
  .share {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 12px;
    border: 2px solid var(--accent);
  }
  .addr {
    font-size: 18px;
    font-weight: 700;
    word-break: break-all;
  }
  .all {
    align-self: flex-start;
  }
  .key {
    width: 40%;
    font-size: 12px;
  }
  input.inline {
    height: 32px;
  }
  .add {
    display: flex;
    gap: 8px;
  }
  .add input {
    height: 32px;
  }
  .players {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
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
  .players .btn {
    margin-left: auto;
    height: 26px;
    font-size: 11px;
    padding: 0 8px;
  }
  small {
    font-size: 12px;
  }
  @media (max-width: 1100px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
  @media (max-width: 640px) {
    .form-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
