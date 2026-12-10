<script lang="ts">
  let { list, value = $bindable(), disabled = false }: { list: string[]; value: string; disabled?: boolean } = $props();

  let query = $state("");
  const matches = $derived(search(list, query));

  function search(all: string[], q0: string) {
    const norm = (v: string) => v.toLowerCase().replace(/[_/-]/g, " ");
    const q = norm(q0.trim());
    const words = q.split(/\s+/).filter(Boolean);
    if (!words.length) return [];
    const hits: [number, number, string][] = [];
    for (const tz of all) {
      const full = norm(tz);
      if (!words.every((w) => full.includes(w))) continue;
      const last = norm(tz.split("/").pop() ?? tz);
      const rank = last === q ? 0 : last.startsWith(q) ? 1 : full.split(" ").some((p) => p.startsWith(words[0])) ? 2 : 3;
      hits.push([rank, tz.length, tz]);
    }
    hits.sort((a, b) => a[0] - b[0] || a[1] - b[1] || a[2].localeCompare(b[2]));
    return hits.slice(0, 8).map((h) => h[2]);
  }

  function pick(tz: string) {
    value = tz;
    query = "";
  }
</script>

<div class="tz-pick">
  <input
    type="search"
    bind:value={query}
    placeholder={`${value}  ·  type a city or region to change`}
    aria-label="Search timezones"
    {disabled}
    onkeydown={(e) => {
      if (e.key === "Enter" && matches.length) {
        e.preventDefault();
        pick(matches[0]);
      }
      if (e.key === "Escape") query = "";
    }}
  />
  {#if query.trim()}
    <div class="tz-list">
      {#each matches as tz}
        <button type="button" class:current={tz === value} onclick={() => pick(tz)}>{tz}</button>
      {:else}
        <span class="muted">No match</span>
      {/each}
    </div>
  {/if}
</div>

<style>
  .tz-pick {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .tz-pick input {
    width: 100%;
  }
  .tz-list {
    display: flex;
    flex-direction: column;
    border: 2px solid var(--border-strong);
    background: var(--surface);
  }
  .tz-list button {
    text-align: left;
    background: none;
    border: none;
    color: inherit;
    font: inherit;
    padding: 8px 12px;
    cursor: pointer;
  }
  .tz-list button:hover {
    background: var(--surface-2);
  }
  .tz-list button.current {
    color: var(--accent);
  }
  .tz-list span {
    padding: 8px 12px;
    font-size: 13px;
  }
</style>
