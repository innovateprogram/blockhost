<script lang="ts">
  let {
    checked,
    disabled = false,
    label,
    onchange,
  }: { checked: boolean; disabled?: boolean; label: string; onchange: (v: boolean) => void } = $props();
</script>

<button
  type="button"
  class="toggle"
  class:on={checked}
  role="switch"
  aria-checked={checked}
  aria-label={label}
  {disabled}
  onclick={() => onchange(!checked)}
>
  <span class="knob"></span>
</button>

<style>
  .toggle {
    width: 48px;
    height: 24px;
    padding: 2px;
    border: 2px solid var(--border-strong);
    background: var(--bg);
    cursor: pointer;
    display: inline-flex;
    flex: none;
  }
  .knob {
    width: 16px;
    height: 16px;
    background: var(--muted);
    transition: transform 80ms steps(2);
  }
  .on {
    border-color: var(--accent);
  }
  .on .knob {
    background: var(--accent);
    transform: translateX(24px);
  }
  .toggle:disabled {
    opacity: 0.4;
    cursor: not-allowed;
  }
</style>
