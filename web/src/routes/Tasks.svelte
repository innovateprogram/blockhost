<script lang="ts">
  import { onMount } from "svelte";
  import { api, type Server, type Task, type TaskInput, type TaskStep } from "../lib/api";
  import Toggle from "../lib/components/Toggle.svelte";
  import Modal from "../lib/components/Modal.svelte";

  const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  const KINDS: { value: TaskStep["kind"]; label: string }[] = [
    { value: "command", label: "Minecraft console command" },
    { value: "shell", label: "Terminal command" },
    { value: "wait", label: "Wait" },
    { value: "start", label: "Start server" },
    { value: "stop", label: "Stop server" },
    { value: "restart", label: "Restart server" },
    { value: "backup", label: "Back up server" },
  ];

  let tasks = $state<Task[]>([]);
  let servers = $state<Server[]>([]);
  let error = $state("");
  let loaded = $state(false);
  let editing = $state<(TaskInput & { id?: string }) | null>(null);
  let editError = $state("");
  let saving = $state(false);
  let confirmDelete = $state<Task | null>(null);
  let openLog = $state<Record<string, boolean>>({});
  let logs = $state<Record<string, string[]>>({});
  let timer: ReturnType<typeof setTimeout> | undefined;

  async function load() {
    clearTimeout(timer);
    try {
      tasks = await api.tasks();
      error = "";
      for (const id of Object.keys(openLog)) if (openLog[id]) loadLog(id);
    } catch (e) {
      error = (e as Error).message;
    }
    loaded = true;
    timer = setTimeout(load, tasks.some((t) => t.running) ? 2000 : 15000);
  }

  async function loadLog(id: string) {
    try {
      const t = await api.task(id);
      logs = { ...logs, [id]: t.lastRun?.log ?? [] };
    } catch {}
  }

  onMount(() => {
    load();
    api.servers().then((s) => (servers = s)).catch(() => {});
    return () => clearTimeout(timer);
  });

  function serverName(id?: string) {
    return servers.find((s) => s.id === id)?.name ?? "missing server";
  }

  function when(t: Task) {
    const s = t.schedule;
    if (s.kind === "manual") return "Only when run by hand";
    if (s.kind === "interval") return s.every === 1 ? "Every minute" : s.every! % 60 === 0 ? `Every ${s.every! / 60} hour${s.every === 60 ? "" : "s"}` : `Every ${s.every} minutes`;
    const days = !s.days || s.days.length === 0 ? "Every day" : s.days.map((d) => DAYS[d]).join(", ");
    return `${days} at ${s.time}`;
  }

  function fmtTime(iso?: string) {
    if (!iso) return "";
    const d = new Date(iso);
    const today = new Date();
    const sameDay = d.toDateString() === today.toDateString();
    return sameDay ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : d.toLocaleString([], { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
  }

  function stepText(s: TaskStep) {
    switch (s.kind) {
      case "command":
        return `${serverName(s.server)}: /${s.command}`;
      case "shell":
        return `$ ${s.command}`;
      case "wait":
        return `Wait ${duration(s.seconds ?? 0)}`;
      case "backup":
        return `Back up ${serverName(s.server)}`;
      default:
        return `${s.kind[0].toUpperCase()}${s.kind.slice(1)} ${serverName(s.server)}`;
    }
  }

  function duration(sec: number) {
    if (sec % 3600 === 0) return `${sec / 3600} h`;
    if (sec % 60 === 0) return `${sec / 60} min`;
    return `${sec} s`;
  }

  function blank(): TaskInput {
    const first = servers[0]?.id ?? "";
    return {
      name: "",
      enabled: true,
      keepGoing: false,
      schedule: { kind: "daily", time: "04:00", days: [], every: 60 },
      steps: [
        { kind: "command", server: first, command: "say Restarting in 5 minutes" },
        { kind: "wait", seconds: 300 },
        { kind: "restart", server: first },
      ],
    };
  }

  function edit(t?: Task) {
    editError = "";
    editing = t
      ? { id: t.id, name: t.name, enabled: t.enabled, keepGoing: t.keepGoing, schedule: { kind: t.schedule.kind, time: t.schedule.time ?? "04:00", days: [...(t.schedule.days ?? [])], every: t.schedule.every ?? 60 }, steps: t.steps.map((s) => ({ ...s })) }
      : blank();
  }

  function addStep() {
    editing!.steps.push({ kind: "command", server: servers[0]?.id ?? "", command: "" });
  }

  function moveStep(i: number, d: number) {
    const s = editing!.steps;
    const j = i + d;
    if (j < 0 || j >= s.length) return;
    [s[i], s[j]] = [s[j], s[i]];
  }

  function toggleDay(d: number) {
    const days = editing!.schedule.days ?? [];
    editing!.schedule.days = days.includes(d) ? days.filter((x) => x !== d) : [...days, d].sort();
  }

  async function save() {
    if (!editing) return;
    saving = true;
    editError = "";
    const { id, ...body } = editing;
    const s = body.schedule;
    body.schedule = s.kind === "daily" ? { kind: "daily", time: s.time, days: s.days } : s.kind === "interval" ? { kind: "interval", every: Number(s.every) } : { kind: "manual" };
    body.steps = body.steps.map((st) => ({ kind: st.kind, server: st.server, command: st.command, seconds: st.kind === "wait" ? Number(st.seconds) : undefined }));
    try {
      if (id) await api.updateTask(id, body);
      else await api.createTask(body);
      editing = null;
      load();
    } catch (e) {
      editError = (e as Error).message;
    }
    saving = false;
  }

  async function act(fn: () => Promise<unknown>) {
    error = "";
    try {
      await fn();
    } catch (e) {
      error = (e as Error).message;
    }
    load();
  }

  async function setEnabled(t: Task, on: boolean) {
    await act(() => api.updateTask(t.id, { name: t.name, enabled: on, keepGoing: t.keepGoing, schedule: t.schedule, steps: t.steps }));
  }

  function toggleLog(id: string) {
    openLog = { ...openLog, [id]: !openLog[id] };
    if (openLog[id]) loadLog(id);
  }
</script>

<div class="head">
  <h1>Scheduled tasks</h1>
  <button class="btn primary" onclick={() => edit()}>New task</button>
</div>
<p class="muted small intro">
  A task runs its steps in order: Minecraft console commands, terminal commands, waits, starts, stops, restarts and backups. Any number of tasks can run at the same time. Times use the server's timezone.
</p>

{#if error}<div class="error-box">{error}</div>{/if}

{#if loaded && tasks.length === 0}
  <section class="panel section empty">
    <p>No tasks yet.</p>
    <p class="muted small">For example: warn players, wait 5 minutes, then restart the server every night at 04:00.</p>
  </section>
{/if}

<div class="list">
  {#each tasks as t (t.id)}
    <section class="panel section task">
      <div class="top">
        <div class="title">
          <span class="status" class:run={t.running} class:ok={!t.running && t.lastRun?.status === "done"} class:bad={!t.running && (t.lastRun?.status === "failed" || t.lastRun?.status === "stopped")}></span>
          <b>{t.name}</b>
        </div>
        <Toggle checked={t.enabled} label={`Schedule for ${t.name}`} onchange={(v) => setEnabled(t, v)} />
      </div>
      <div class="meta mono small">
        <span>{when(t)}</span>
        {#if t.enabled && t.next}<span>Next: {fmtTime(t.next)}</span>{/if}
        {#if !t.enabled && t.schedule.kind !== "manual"}<span class="muted">Schedule off</span>{/if}
        {#if t.running}<span class="accent">Running</span>
        {:else if t.lastRun}<span class:bad-text={t.lastRun.status !== "done"}>Last: {t.lastRun.status} {fmtTime(t.lastRun.finished ?? t.lastRun.started)}</span>{/if}
      </div>
      <ol class="steps small">
        {#each t.steps as s}<li class="mono">{stepText(s)}</li>{/each}
      </ol>
      {#if t.lastRun?.error && !t.running}<div class="error-box small">{t.lastRun.error}</div>{/if}
      <div class="row-gap">
        {#if t.running}
          <button class="btn small danger" onclick={() => act(() => api.stopTask(t.id))}>Stop</button>
        {:else}
          <button class="btn small" onclick={() => act(() => api.runTask(t.id))}>Run now</button>
        {/if}
        <button class="btn small" onclick={() => edit(t)}>Edit</button>
        {#if t.lastRun}<button class="btn small" onclick={() => toggleLog(t.id)}>{openLog[t.id] ? "Hide log" : "Log"}</button>{/if}
        <button class="btn small danger" disabled={t.running} onclick={() => (confirmDelete = t)}>Delete</button>
      </div>
      {#if openLog[t.id]}<pre class="log">{(logs[t.id] ?? t.lastRun?.log ?? []).join("\n")}</pre>{/if}
    </section>
  {/each}
</div>

{#if editing}
  <Modal title={editing.id ? "Edit task" : "New task"} wide onclose={() => !saving && (editing = null)}>
    <div class="form">
      <label class="field"><span>Name</span><input type="text" maxlength="60" bind:value={editing.name} placeholder="Nightly restart" /></label>

      <div class="field">
        <span>When</span>
        <div class="seg">
          <button class="seg-btn" class:on={editing.schedule.kind === "daily"} onclick={() => (editing!.schedule.kind = "daily")}>At a time</button>
          <button class="seg-btn" class:on={editing.schedule.kind === "interval"} onclick={() => (editing!.schedule.kind = "interval")}>Repeat</button>
          <button class="seg-btn" class:on={editing.schedule.kind === "manual"} onclick={() => (editing!.schedule.kind = "manual")}>Only by hand</button>
        </div>
      </div>
      {#if editing.schedule.kind === "daily"}
        <div class="inline">
          <label class="field"><span>Time</span><input type="time" bind:value={editing.schedule.time} /></label>
          <div class="field">
            <span>Days (none picked = every day)</span>
            <div class="days">
              {#each DAYS as d, i}
                <button class="day" class:on={editing.schedule.days?.includes(i)} onclick={() => toggleDay(i)}>{d}</button>
              {/each}
            </div>
          </div>
        </div>
      {:else if editing.schedule.kind === "interval"}
        <label class="field narrow"><span>Every (minutes)</span><input type="number" min="1" max="10080" bind:value={editing.schedule.every} /></label>
      {/if}

      <div class="field">
        <span>Steps, run in order</span>
        <div class="edit-steps">
          {#each editing.steps as s, i}
            <div class="step">
              <span class="n mono">{i + 1}</span>
              <select bind:value={s.kind} aria-label={`Step ${i + 1} type`}>
                {#each KINDS as k}<option value={k.value}>{k.label}</option>{/each}
              </select>
              {#if ["command", "start", "stop", "restart", "backup"].includes(s.kind)}
                <select bind:value={s.server} aria-label={`Step ${i + 1} server`}>
                  {#each servers as sv}<option value={sv.id}>{sv.name}</option>{/each}
                </select>
              {/if}
              {#if s.kind === "command"}
                <input class="grow mono" type="text" bind:value={s.command} placeholder="say Restarting soon" aria-label={`Step ${i + 1} command`} />
              {:else if s.kind === "shell"}
                <input class="grow mono" type="text" bind:value={s.command} placeholder="df -h /srv" aria-label={`Step ${i + 1} terminal command`} />
              {:else if s.kind === "wait"}
                <input class="secs" type="number" min="1" max="86400" bind:value={s.seconds} aria-label={`Step ${i + 1} seconds`} /><span class="muted small">seconds</span>
              {/if}
              <span class="tools">
                <button class="btn" disabled={i === 0} aria-label="Move up" onclick={() => moveStep(i, -1)}>↑</button>
                <button class="btn" disabled={i === editing.steps.length - 1} aria-label="Move down" onclick={() => moveStep(i, 1)}>↓</button>
                <button class="btn danger" aria-label="Remove step" onclick={() => editing!.steps.splice(i, 1)}>✕</button>
              </span>
            </div>
          {/each}
          <div><button class="btn small" disabled={editing.steps.length >= 50} onclick={addStep}>Add step</button></div>
        </div>
      </div>
      {#if editing.steps.some((s) => s.kind === "shell")}
        <p class="muted small">Terminal commands run as root on the server, like the Terminal page. They are stopped after 30 minutes.</p>
      {/if}

      <label class="check"><input type="checkbox" bind:checked={editing.keepGoing} /> Keep going if a step fails</label>
      <label class="check"><input type="checkbox" bind:checked={editing.enabled} /> Run on schedule</label>
      {#if editError}<div class="error-box">{editError}</div>{/if}
    </div>
    {#snippet actions()}
      <button class="btn" disabled={saving} onclick={() => (editing = null)}>Cancel</button>
      <button class="btn primary" disabled={saving} onclick={save}>{saving ? "Saving..." : "Save task"}</button>
    {/snippet}
  </Modal>
{/if}

{#if confirmDelete}
  <Modal title="Delete task" onclose={() => (confirmDelete = null)}>
    <p class="small">Delete <b>{confirmDelete.name}</b>? This cannot be undone.</p>
    {#snippet actions()}
      <button class="btn" onclick={() => (confirmDelete = null)}>Cancel</button>
      <button
        class="btn danger"
        onclick={() => {
          const id = confirmDelete!.id;
          confirmDelete = null;
          act(() => api.deleteTask(id));
        }}>Delete</button
      >
    {/snippet}
  </Modal>
{/if}

<style>
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  .intro {
    margin: 0 0 16px;
    max-width: 760px;
  }
  .list {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(420px, 1fr));
    gap: 16px;
  }
  .empty p {
    margin: 0;
  }
  .task {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  .title {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .title b {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .status {
    width: 12px;
    height: 12px;
    flex: none;
    border: 2px solid var(--muted);
  }
  .status.run {
    background: var(--warn);
    border-color: var(--warn);
  }
  .status.ok {
    background: var(--accent);
    border-color: var(--accent);
  }
  .status.bad {
    background: var(--danger);
    border-color: var(--danger);
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
    color: var(--muted);
  }
  .accent {
    color: var(--accent);
  }
  .bad-text {
    color: var(--danger);
  }
  .steps {
    margin: 0;
    padding-left: 22px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .steps li {
    overflow-wrap: anywhere;
  }
  .log {
    margin: 0;
    max-height: 260px;
    overflow: auto;
    padding: 10px;
    background: var(--terminal-bg);
    border: 2px solid var(--border);
    font-size: 11px;
    white-space: pre-wrap;
    word-break: break-all;
  }
  .form {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .field > span {
    font-size: 12px;
    color: var(--muted);
  }
  .narrow {
    max-width: 200px;
  }
  .inline {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
    align-items: flex-end;
  }
  .seg {
    display: flex;
    flex-wrap: wrap;
  }
  .seg-btn,
  .day {
    font: inherit;
    font-size: 13px;
    padding: 6px 12px;
    background: var(--surface);
    color: var(--text);
    border: 2px solid var(--border);
    margin-right: -2px;
    cursor: pointer;
  }
  .seg-btn.on,
  .day.on {
    background: var(--accent);
    color: var(--accent-text);
    border-color: var(--accent);
    position: relative;
  }
  .days {
    display: flex;
    flex-wrap: wrap;
  }
  .day {
    padding: 6px 8px;
    font-family: var(--mono, monospace);
  }
  .edit-steps {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .step {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 8px;
    border: 2px solid var(--border);
  }
  .step .n {
    width: 20px;
    color: var(--muted);
  }
  .step .grow {
    flex: 1 1 220px;
    min-width: 0;
  }
  .step .secs {
    width: 100px;
  }
  .tools {
    margin-left: auto;
    display: flex;
    gap: 4px;
  }
  .tools .btn {
    height: 32px;
    width: 32px;
    padding: 0;
    font-size: 14px;
  }
  .step select {
    width: auto;
    max-width: 100%;
  }
  input[type="time"] {
    height: 40px;
    padding: 0 12px;
    font: inherit;
    color: var(--text);
    background: var(--bg);
    border: 2px solid var(--border-strong);
    color-scheme: light dark;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 14px;
  }
</style>
