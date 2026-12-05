<script lang="ts">
  import { api, uploadFile, type FileEntry, type Job } from "../../lib/api";
  import { bytes } from "../../lib/format";
  import Modal from "../../lib/components/Modal.svelte";
  import JobLog from "../../lib/components/JobLog.svelte";

  let { serverId, running }: { serverId: string; running: boolean } = $props();

  const textExt = /\.(txt|properties|json|json5|ya?ml|toml|cfg|conf|ini|log|md|sh|mcmeta|csv|xml|js|lang|secret|snbt|mcfunction)$/i;

  let path = $state("");
  let entries = $state<FileEntry[]>([]);
  let loading = $state(false);
  let error = $state("");
  let selected = $state<Set<string>>(new Set());
  let dragging = $state(0);
  let uploads = $state<{ name: string; size: number; sent: number; error?: string; done?: boolean }[]>([]);

  let editor = $state<{ path: string; content: string; original: string; saving: boolean; error: string } | null>(null);
  let renaming = $state<{ from: string; to: string; error: string } | null>(null);
  let folder = $state<{ name: string; error: string } | null>(null);
  let confirmDelete = $state<string[] | null>(null);
  let extractJob = $state<string | null>(null);
  let input: HTMLInputElement;

  const crumbs = $derived(path ? path.split("/") : []);
  const join = (name: string) => (path ? `${path}/${name}` : name);

  async function load(p = path) {
    loading = true;
    error = "";
    try {
      const res = await api.files(serverId, p);
      path = res.path;
      entries = res.entries;
      selected = new Set();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    serverId;
    load("");
  });

  function open(e: FileEntry) {
    if (e.dir) load(join(e.name));
    else if (textExt.test(e.name) && e.size <= 2 * 1024 * 1024) edit(join(e.name));
    else location.href = api.downloadURL(serverId, join(e.name));
  }

  async function edit(p: string) {
    try {
      const { content } = await api.readFile(serverId, p);
      editor = { path: p, content, original: content, saving: false, error: "" };
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function save() {
    if (!editor) return;
    editor.saving = true;
    editor.error = "";
    try {
      await api.writeFile(serverId, editor.path, editor.content);
      editor.original = editor.content;
      load();
    } catch (e) {
      editor.error = (e as Error).message;
    } finally {
      editor.saving = false;
    }
  }

  function closeEditor() {
    if (editor && editor.content !== editor.original && !confirm("Discard unsaved changes?")) return;
    editor = null;
  }

  async function doRename() {
    if (!renaming) return;
    try {
      await api.rename(serverId, renaming.from, join(renaming.to.trim()));
      renaming = null;
      load();
    } catch (e) {
      if (renaming) renaming.error = (e as Error).message;
    }
  }

  async function doMkdir() {
    if (!folder) return;
    try {
      await api.mkdir(serverId, join(folder.name.trim()));
      folder = null;
      load();
    } catch (e) {
      if (folder) folder.error = (e as Error).message;
    }
  }

  async function doDelete() {
    if (!confirmDelete) return;
    try {
      await api.deleteFiles(serverId, confirmDelete);
      confirmDelete = null;
      load();
    } catch (e) {
      error = (e as Error).message;
      confirmDelete = null;
    }
  }

  async function doExtract(name: string) {
    try {
      const j = await api.extract(serverId, join(name));
      extractJob = j.id;
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function upload(list: FileList | File[]) {
    const files = Array.from(list);
    const base = path;
    for (const f of files) {
      const item = { name: f.name, size: f.size, sent: 0 } as (typeof uploads)[number];
      uploads = [...uploads, item];
      const idx = uploads.length - 1;
      try {
        await uploadFile(serverId, base ? `${base}/${f.name}` : f.name, f, (sent) => {
          uploads[idx].sent = sent;
        });
        uploads[idx].done = true;
      } catch (e) {
        uploads[idx].error = (e as Error).message;
      }
    }
    if (base === path) load();
    window.setTimeout(() => {
      uploads = uploads.filter((u) => !u.done);
    }, 3000);
  }

  function onDrop(e: DragEvent) {
    e.preventDefault();
    dragging = 0;
    if (e.dataTransfer?.files.length) upload(e.dataTransfer.files);
  }

  function toggle(name: string) {
    const s = new Set(selected);
    if (s.has(name)) s.delete(name);
    else s.add(name);
    selected = s;
  }

  function date(s: string) {
    return new Date(s).toLocaleString([], { dateStyle: "short", timeStyle: "short" });
  }
</script>

<div
  class="files panel"
  class:dragging={dragging > 0}
  role="region"
  aria-label="Files"
  ondragenter={(e) => {
    if (e.dataTransfer?.types.includes("Files")) dragging++;
  }}
  ondragleave={() => (dragging = Math.max(0, dragging - 1))}
  ondragover={(e) => e.preventDefault()}
  ondrop={onDrop}
>
  <div class="toolbar">
    <nav class="crumbs mono" aria-label="Path">
      <button class="crumb" onclick={() => load("")}>server</button>
      {#each crumbs as c, i}
        <span class="sep">/</span>
        <button class="crumb" onclick={() => load(crumbs.slice(0, i + 1).join("/"))}>{c}</button>
      {/each}
    </nav>
    <div class="row-gap">
      {#if selected.size}
        <button class="btn small danger" onclick={() => (confirmDelete = [...selected].map(join))}>Delete {selected.size}</button>
      {/if}
      <button class="btn small" onclick={() => (folder = { name: "", error: "" })}>New folder</button>
      <button class="btn small primary" onclick={() => input.click()}>Upload</button>
      <input bind:this={input} type="file" multiple hidden onchange={(e) => {
        const t = e.currentTarget as HTMLInputElement;
        if (t.files?.length) upload(t.files);
        t.value = "";
      }} />
    </div>
  </div>

  {#if running}
    <div class="note muted">The server is running. Changes to config files usually need a restart, and the server may overwrite some files while it runs.</div>
  {/if}
  {#if error}<div class="error-box">{error}</div>{/if}

  {#if uploads.length}
    <div class="uploads">
      {#each uploads as u}
        <div class="up">
          <span class="mono name">{u.name}</span>
          {#if u.error}
            <span class="err">{u.error}</span>
          {:else}
            <div class="bar"><i style="width:{u.size ? (u.sent / u.size) * 100 : 100}%"></i></div>
            <span class="num muted">{u.done ? "Done" : `${bytes(u.sent)} / ${bytes(u.size)}`}</span>
          {/if}
        </div>
      {/each}
    </div>
  {/if}

  <table class="list">
    <thead>
      <tr>
        <th class="c"></th>
        <th>Name</th>
        <th class="r">Size</th>
        <th>Modified</th>
        <th class="r"></th>
      </tr>
    </thead>
    <tbody>
      {#if path}
        <tr>
          <td></td>
          <td colspan="4"><button class="link mono" onclick={() => load(crumbs.slice(0, -1).join("/"))}>..</button></td>
        </tr>
      {/if}
      {#each entries as e (e.name)}
        <tr class:sel={selected.has(e.name)}>
          <td class="c"><input type="checkbox" checked={selected.has(e.name)} onchange={() => toggle(e.name)} aria-label="Select {e.name}" /></td>
          <td>
            <button class="link" onclick={() => open(e)}>
              <span class="icon" class:dir={e.dir} aria-hidden="true"></span>
              <span class:mono={e.dir}>{e.name}{e.dir ? "/" : ""}</span>
            </button>
          </td>
          <td class="r num muted">{e.dir ? "" : bytes(e.size)}</td>
          <td class="num muted">{date(e.modified)}</td>
          <td class="r actions">
            {#if !e.dir && /\.zip$/i.test(e.name)}
              <button class="btn small ghost" onclick={() => doExtract(e.name)}>Extract</button>
            {/if}
            <a class="btn small ghost" href={api.downloadURL(serverId, join(e.name))} download>Download</a>
            <button class="btn small ghost" onclick={() => (renaming = { from: join(e.name), to: e.name, error: "" })}>Rename</button>
            <button class="btn small ghost danger" onclick={() => (confirmDelete = [join(e.name)])}>Delete</button>
          </td>
        </tr>
      {:else}
        {#if !loading}
          <tr><td colspan="5" class="empty muted">This folder is empty. Drop files here to upload them.</td></tr>
        {/if}
      {/each}
    </tbody>
  </table>

  {#if dragging > 0}
    <div class="drop mono">Drop to upload to /{path}</div>
  {/if}
</div>

{#if editor}
  <Modal title={editor.path} wide onclose={closeEditor}>
    <textarea class="editor" bind:value={editor.content} spellcheck="false" aria-label="File contents"></textarea>
    {#if editor.error}<div class="error-box">{editor.error}</div>{/if}
    {#snippet actions()}
      <span class="muted dirty">{editor!.content !== editor!.original ? "Unsaved changes" : ""}</span>
      <button class="btn" onclick={closeEditor}>Close</button>
      <button class="btn primary" disabled={editor!.saving || editor!.content === editor!.original} onclick={save}>
        {editor!.saving ? "Saving..." : "Save"}
      </button>
    {/snippet}
  </Modal>
{/if}

{#if renaming}
  <Modal title="Rename" onclose={() => (renaming = null)}>
    <label class="field">
      <span>New name</span>
      <input type="text" bind:value={renaming.to} onkeydown={(e) => e.key === "Enter" && doRename()} />
    </label>
    {#if renaming.error}<div class="error-box">{renaming.error}</div>{/if}
    {#snippet actions()}
      <button class="btn" onclick={() => (renaming = null)}>Cancel</button>
      <button class="btn primary" onclick={doRename}>Rename</button>
    {/snippet}
  </Modal>
{/if}

{#if folder}
  <Modal title="New folder" onclose={() => (folder = null)}>
    <label class="field">
      <span>Folder name</span>
      <input type="text" bind:value={folder.name} onkeydown={(e) => e.key === "Enter" && doMkdir()} />
    </label>
    {#if folder.error}<div class="error-box">{folder.error}</div>{/if}
    {#snippet actions()}
      <button class="btn" onclick={() => (folder = null)}>Cancel</button>
      <button class="btn primary" disabled={!folder!.name.trim()} onclick={doMkdir}>Create</button>
    {/snippet}
  </Modal>
{/if}

{#if confirmDelete}
  <Modal title="Delete" onclose={() => (confirmDelete = null)}>
    <p>Permanently delete {confirmDelete.length === 1 ? confirmDelete[0] : `${confirmDelete.length} items`}? Folders are deleted with everything inside them.</p>
    {#snippet actions()}
      <button class="btn" onclick={() => (confirmDelete = null)}>Cancel</button>
      <button class="btn danger" onclick={doDelete}>Delete</button>
    {/snippet}
  </Modal>
{/if}

{#if extractJob}
  <Modal title="Extract" onclose={() => (extractJob = null)}>
    <JobLog jobId={extractJob} ondone={(_j: Job) => load()} />
    {#snippet actions()}
      <button class="btn" onclick={() => (extractJob = null)}>Close</button>
    {/snippet}
  </Modal>
{/if}

<style>
  .files {
    position: relative;
    display: flex;
    flex-direction: column;
    min-height: 420px;
  }
  .files.dragging {
    border-color: var(--accent);
  }
  .toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 16px;
    padding: 12px 16px;
    border-bottom: 2px solid var(--border);
    flex-wrap: wrap;
  }
  .crumbs {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    font-size: 13px;
    min-width: 0;
  }
  .crumb {
    background: none;
    border: none;
    color: var(--text);
    font: inherit;
    padding: 4px;
    cursor: pointer;
  }
  .crumb:hover {
    color: var(--accent);
  }
  .sep {
    color: var(--muted);
  }
  .note {
    font-size: 12px;
    padding: 8px 16px;
    border-bottom: 2px solid var(--border);
  }
  .error-box {
    margin: 12px 16px 0;
  }
  .uploads {
    padding: 12px 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    border-bottom: 2px solid var(--border);
  }
  .up {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 200px 160px;
    gap: 12px;
    align-items: center;
    font-size: 12px;
  }
  .up .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .up .err {
    color: var(--danger);
    grid-column: span 2;
  }
  .bar {
    height: 8px;
    background: var(--border);
  }
  .bar i {
    display: block;
    height: 100%;
    background: var(--accent);
  }
  .c {
    width: 36px;
  }
  .r {
    text-align: right;
  }
  .link {
    background: none;
    border: none;
    color: var(--text);
    font: inherit;
    padding: 0;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 10px;
    text-align: left;
  }
  .link:hover span:last-child {
    text-decoration: underline;
  }
  .icon {
    width: 10px;
    height: 12px;
    border: 2px solid var(--muted);
    flex: none;
  }
  .icon.dir {
    width: 12px;
    height: 10px;
    border-color: var(--warn);
    background: var(--warn);
  }
  .actions {
    white-space: nowrap;
  }
  .actions .btn {
    height: 28px;
    padding: 0 8px;
    font-size: 11px;
    opacity: 0;
  }
  tr:hover .actions .btn,
  .actions .btn:focus-visible {
    opacity: 1;
  }
  tr.sel td {
    background: var(--surface-2);
  }
  .empty {
    text-align: center;
    padding: 48px 12px;
  }
  .drop {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    background: color-mix(in srgb, var(--bg) 85%, transparent);
    border: 2px dashed var(--accent);
    color: var(--accent);
    font-weight: 700;
    pointer-events: none;
  }
  .editor {
    flex: 1;
    min-height: 300px;
    white-space: pre;
    overflow: auto;
    tab-size: 4;
  }
  .dirty {
    margin-right: auto;
    font-size: 12px;
    align-self: center;
  }
  @media (hover: none) {
    .actions .btn {
      opacity: 1;
    }
  }
</style>
