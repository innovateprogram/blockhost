<script lang="ts">
  import type { ServerState } from "../api";
  import { stateLabel } from "../format";

  let { state, size = 12, label = false }: { state: ServerState; size?: number; label?: boolean } = $props();

  const kind = $derived(
    state === "running"
      ? "on"
      : state === "crashed" || state === "install_failed"
        ? "bad"
        : state === "stopped"
          ? "off"
          : "busy",
  );
</script>

<span class="status {kind}" title={stateLabel[state]}>
  <span class="block" style="width:{size}px;height:{size}px" aria-hidden="true"></span>
  {#if label}<span class="label">{stateLabel[state]}</span>{/if}
</span>

<style>
  .status {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .block {
    display: inline-block;
    border: 2px solid var(--muted);
    flex: none;
  }
  .on .block {
    background: var(--accent);
    border-color: var(--accent);
  }
  .bad .block {
    background: var(--danger);
    border-color: var(--danger);
  }
  .busy .block {
    background: var(--warn);
    border-color: var(--warn);
    animation: blink 1s steps(2, jump-none) infinite;
  }
  .label {
    font-family: var(--font-mono);
    font-size: 12px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }
  .on .label {
    color: var(--accent);
  }
  .bad .label {
    color: var(--danger);
  }
  .busy .label {
    color: var(--warn);
  }
  .off .label {
    color: var(--muted);
  }
  @keyframes blink {
    0% {
      opacity: 1;
    }
    100% {
      opacity: 0.35;
    }
  }
</style>
