<script lang="ts">
  let { value, segments = 20 }: { value: number; segments?: number } = $props();

  const filled = $derived(Math.round((Math.max(0, Math.min(100, value)) / 100) * segments));
  const tone = $derived(value >= 90 ? "danger" : value >= 75 ? "warn" : "ok");
</script>

<div class="meter {tone}" role="meter" aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(value)}>
  {#each { length: segments } as _, i}
    <span class:on={i < filled}></span>
  {/each}
</div>

<style>
  .meter {
    display: grid;
    grid-auto-flow: column;
    grid-auto-columns: 1fr;
    gap: 2px;
    height: 12px;
  }
  span {
    background: var(--border);
  }
  .ok span.on {
    background: var(--accent);
  }
  .warn span.on {
    background: var(--warn);
  }
  .danger span.on {
    background: var(--danger);
  }
</style>
