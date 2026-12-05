<script lang="ts">
  import { api, type Backup, type Schedule } from "../../lib/api";
  import { bytes } from "../../lib/format";
  import Modal from "../../lib/components/Modal.svelte";
  import JobLog from "../../lib/components/JobLog.svelte";
  import Toggle from "../../lib/components/Toggle.svelte";

  let { serverId, stopped, task }: { serverId: string; stopped: boolean; task?: string } = $props();

  let backups = $state<Backup[]>([]);
  let schedule = $state<Schedule>({ enabled: false, intervalHours: 24, keep: 0 });
  let savedSchedule = $state("");
  let error = $state("");
  let jobId = $state<string | null>(null);
  let jobTitle = $state("");
  let confirmRestore = $state<string | null>(null);
  let confirmDelete = $state<string | null>(null);
  let savingSchedule = $state(false);

  const intervals = [1, 3, 6, 12, 24, 48, 168];
  const dirty = $derived(JSON.stringify(schedule) !== savedSchedule);

  async function load() {
    try {
      const [b, s] = await Promise.all([api.backups(serverId), api.schedule(serverId)]);
      backups = b;
      if (!dirty || !savedSchedule) {
        schedule = s;
        savedSchedule = JSON.stringify(s);
      }
    } catch (e) {
      error = (e as Error).message;
    }
  }

  $effect(() => {
    serverId;
    load();
    api.serverJobs(serverId).then((jobs) => {
      const active = jobs.find((j) => j.status === "running" && (j.kind === "backup" || j.kind === "restore"));
      if (active) {
        jobId = active.id;
        jobTitle = active.title;
      }
    }).catch(() => {});
  });

  async function backupNow() {
    error = "";
    try {
      const j = await api.backup(serverId);
      jobId = j.id;
      jobTitle = "Backup";
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function restore() {
    const name = confirmRestore!;
    confirmRestore = null;
    error = "";
    try {
      const j = await api.restore(serverId, name);
      jobId = j.id;
      jobTitle = "Restore";
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function remove() {
    const name = confirmDelete!;
    confirmDelete = null;
    try {
      await api.deleteBackup(serverId, name);
      load();
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function saveSchedule() {
    savingSchedule = true;
    error = "";
    try {
      schedule = await api.setSchedule(serverId, schedule);
      savedSchedule = JSON.stringify(schedule);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      savingSchedule = false;
    }
  }

  function label(name: string) {
    const m = name.match(/^(\d{4})-(\d{2})-(\d{2})_(\d{2})-(\d{2})-(\d{2})/);
    if (!m) return name;
    return new Date(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6]).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  }

  function every(h: number) {
    if (h === 168) return "Every week";
    if (h % 24 === 0) return h === 24 ? "Every day" : `Every ${h / 24} days`;
    return h === 1 ? "Every hour" : `Every ${h} hours`;
  }
</script>

<div class="grid">
  <div class="panel section">
    <div class="section-title">
      <h2>Backups</h2>
      <button class="btn primary small" disabled={!!task} onclick={backupNow}>Back up now</button>
    </div>
    <p class="muted small">Backups are zip files of the world folders. A running server keeps running; world saving pauses while the backup is written.</p>
    {#if error}<div class="error-box">{error}</div>{/if}
    {#if jobId}
      <JobLog jobId={jobId} ondone={() => load()} />
    {/if}
    {#if backups.length === 0}
      <div class="empty muted">No backups yet.</div>
    {:else}
      <table class="list">
        <thead><tr><th>Created</th><th class="r">Size</th><th class="r"></th></tr></thead>
        <tbody>
          {#each backups as b (b.name)}
            <tr>
              <td><span class="num">{label(b.name)}</span></td>
              <td class="r num muted">{bytes(b.size)}</td>
              <td class="r actions">
                <a class="btn small ghost" href={api.backupURL(serverId, b.name)} download>Download</a>
                <button class="btn small ghost" disabled={!stopped || !!task} title={stopped ? "" : "Stop the server first"} onclick={() => (confirmRestore = b.name)}>Restore</button>
                <button class="btn small ghost danger" onclick={() => (confirmDelete = b.name)}>Delete</button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>

  <div class="panel section">
    <h2>Schedule</h2>
    <div class="line">
      <span>Automatic backups</span>
      <Toggle checked={schedule.enabled} label="Automatic backups" onchange={(v) => (schedule.enabled = v)} />
    </div>
    <label class="field">
      <span>How often</span>
      <select bind:value={schedule.intervalHours} disabled={!schedule.enabled}>
        {#each intervals as h}<option value={h}>{every(h)}</option>{/each}
      </select>
    </label>
    <label class="field">
      <span>Keep</span>
      <select bind:value={schedule.keep}>
        <option value={0}>All backups</option>
        {#each [3, 5, 7, 10, 14, 30] as n}<option value={n}>Newest {n}</option>{/each}
      </select>
    </label>
    <p class="muted small">Older backups beyond this number are deleted after each new backup, manual ones included.</p>
    <button class="btn primary" disabled={!dirty || savingSchedule} onclick={saveSchedule}>Save schedule</button>
  </div>
</div>

{#if confirmRestore}
  <Modal title="Restore backup" onclose={() => (confirmRestore = null)}>
    <p>Replace the current world with the backup from <b>{label(confirmRestore)}</b>? Everything built since then will be lost. Consider making a backup first.</p>
    {#snippet actions()}
      <button class="btn" onclick={() => (confirmRestore = null)}>Cancel</button>
      <button class="btn danger" onclick={restore}>Restore</button>
    {/snippet}
  </Modal>
{/if}

{#if confirmDelete}
  <Modal title="Delete backup" onclose={() => (confirmDelete = null)}>
    <p>Permanently delete the backup from <b>{label(confirmDelete)}</b>?</p>
    {#snippet actions()}
      <button class="btn" onclick={() => (confirmDelete = null)}>Cancel</button>
      <button class="btn danger" onclick={remove}>Delete</button>
    {/snippet}
  </Modal>
{/if}

<style>
  .grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 320px;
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
  .r {
    text-align: right;
  }
  .actions {
    white-space: nowrap;
  }
  .actions .btn {
    height: 28px;
    padding: 0 8px;
    font-size: 11px;
  }
  .line {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  @media (max-width: 1000px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
</style>
