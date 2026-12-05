<script lang="ts" module>
  export interface Series {
    label: string;
    color: string;
    values: (number | null)[];
  }
</script>

<script lang="ts">
  import { clock } from "../format";

  let {
    ts,
    series,
    max,
    format,
    height = 140,
  }: {
    ts: number[];
    series: Series[];
    max?: number;
    format: (v: number) => string;
    height?: number;
  } = $props();

  const padL = 64;
  const padR = 8;
  const padT = 8;
  const padB = 24;

  let width = $state(600);
  let hover = $state<number | null>(null);

  const yMax = $derived.by(() => {
    if (max !== undefined) return max;
    let m = 0;
    for (const s of series) for (const v of s.values) if (v !== null && v > m) m = v;
    return m > 0 ? m * 1.15 : 1;
  });

  const plotW = $derived(Math.max(10, width - padL - padR));
  const plotH = $derived(height - padT - padB);
  const t0 = $derived(ts[0] ?? 0);
  const t1 = $derived(ts[ts.length - 1] ?? 1);

  function x(t: number) {
    return padL + (t1 === t0 ? plotW : ((t - t0) / (t1 - t0)) * plotW);
  }
  function y(v: number) {
    return padT + plotH - (Math.min(v, yMax) / yMax) * plotH;
  }

  const gap = $derived.by(() => {
    const diffs = ts.slice(1).map((t, i) => t - ts[i]).sort((a, b) => a - b);
    return (diffs[Math.floor(diffs.length / 2)] ?? 0) * 3;
  });

  function path(values: (number | null)[]) {
    let d = "";
    let pen = false;
    values.forEach((v, i) => {
      if (v === null) {
        pen = false;
        return;
      }
      if (i > 0 && gap > 0 && ts[i] - ts[i - 1] > gap) pen = false;
      d += `${pen ? "L" : "M"}${x(ts[i]).toFixed(1)},${y(v).toFixed(1)}`;
      pen = true;
    });
    return d;
  }

  const ticks = $derived([0, 0.5, 1].map((f) => f * yMax));

  function onMove(e: PointerEvent) {
    if (ts.length === 0) return;
    const rect = (e.currentTarget as SVGElement).getBoundingClientRect();
    const px = e.clientX - rect.left;
    let best = 0;
    let bestD = Infinity;
    ts.forEach((t, i) => {
      const d = Math.abs(x(t) - px);
      if (d < bestD) {
        bestD = d;
        best = i;
      }
    });
    hover = best;
  }
</script>

<div class="chart" bind:clientWidth={width}>
  {#if series.length > 1}
    <div class="legend">
      {#each series as s}
        <span><i style="background:{s.color}"></i>{s.label}</span>
      {/each}
    </div>
  {/if}
  {#if ts.length < 2}
    <div class="empty" style="height:{height}px">Collecting data...</div>
  {:else}
    <svg
      {width}
      {height}
      role="img"
      aria-label={series.map((s) => s.label).join(", ") + " over time"}
      onpointermove={onMove}
      onpointerleave={() => (hover = null)}
    >
      {#each ticks as t}
        <line class="grid" x1={padL} x2={width - padR} y1={y(t)} y2={y(t)} />
        <text class="axis" x={padL - 8} y={y(t) + 4} text-anchor="end">{format(t)}</text>
      {/each}
      <text class="axis" x={padL} y={height - 6} text-anchor="start">{clock(t0)}</text>
      <text class="axis" x={width - padR} y={height - 6} text-anchor="end">{clock(t1)}</text>
      {#each series as s}
        <path d={path(s.values)} fill="none" stroke={s.color} stroke-width="2" stroke-linejoin="miter" />
      {/each}
      {#if hover !== null}
        <line class="cross" x1={x(ts[hover])} x2={x(ts[hover])} y1={padT} y2={padT + plotH} />
        {#each series as s}
          {#if s.values[hover] !== null}
            <rect
              x={x(ts[hover]) - 4}
              y={y(s.values[hover] as number) - 4}
              width="8"
              height="8"
              fill={s.color}
              stroke="var(--surface)"
              stroke-width="2"
            />
          {/if}
        {/each}
      {/if}
    </svg>
    {#if hover !== null}
      {@const left = x(ts[hover])}
      <div class="tip" style="left:{left}px; transform: translateX({left > width / 2 ? 'calc(-100% - 12px)' : '12px'})">
        <div class="tip-time">{clock(ts[hover])}</div>
        {#each series as s}
          <div class="tip-row">
            <i style="background:{s.color}"></i>
            <span>{s.label}</span>
            <b class="num">{s.values[hover] === null ? "-" : format(s.values[hover] as number)}</b>
          </div>
        {/each}
      </div>
    {/if}
  {/if}
</div>

<style>
  .chart {
    position: relative;
    width: 100%;
  }
  svg {
    display: block;
    touch-action: none;
  }
  .grid {
    stroke: var(--border);
    stroke-width: 1;
    shape-rendering: crispEdges;
  }
  .cross {
    stroke: var(--muted);
    stroke-width: 1;
    shape-rendering: crispEdges;
  }
  .axis {
    font-family: var(--font-mono);
    font-size: 11px;
    fill: var(--muted);
  }
  .legend {
    display: flex;
    gap: 16px;
    font-size: 12px;
    color: var(--muted);
    margin-bottom: 8px;
  }
  .legend span,
  .tip-row {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  i {
    display: inline-block;
    width: 10px;
    height: 10px;
  }
  .empty {
    display: grid;
    place-items: center;
    color: var(--muted);
    font-family: var(--font-mono);
    font-size: 12px;
    border: 2px dashed var(--border);
  }
  .tip {
    position: absolute;
    top: 0;
    pointer-events: none;
    background: var(--surface);
    border: 2px solid var(--border-strong);
    padding: 8px 12px;
    font-size: 12px;
    white-space: nowrap;
    z-index: 2;
  }
  .tip-time {
    font-family: var(--font-mono);
    color: var(--muted);
    margin-bottom: 4px;
  }
  .tip-row {
    display: flex;
    gap: 8px;
  }
  .tip-row b {
    margin-left: auto;
    padding-left: 12px;
  }
</style>
