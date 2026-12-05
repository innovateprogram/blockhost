<script lang="ts">
  import { onMount, tick } from "svelte";
  import { api, type Job } from "../api";

  let { jobId, ondone }: { jobId: string; ondone?: (job: Job) => void } = $props();

  let lines = $state<string[]>([]);
  let job = $state<Job | null>(null);
  let box: HTMLPreElement;

  onMount(() => {
    let next = 0;
    let stopped = false;
    let timer: number | undefined;
    const poll = async () => {
      try {
        const j = await api.job(jobId, next);
        next = j.next;
        if (j.lines.length) {
          lines = [...lines, ...j.lines].slice(-2000);
          await tick();
          box?.scrollTo(0, box.scrollHeight);
        }
        job = j;
        if (j.status !== "running") {
          ondone?.(j);
          return;
        }
      } catch {}
      if (!stopped) timer = window.setTimeout(poll, 1000);
    };
    poll();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  });
</script>

<div class="job">
  <div class="head">
    <span class="title mono">{job?.title ?? "Working..."}</span>
    <span class="status mono {job?.status ?? 'running'}">{job?.status ?? "running"}</span>
  </div>
  <pre bind:this={box}>{lines.join("\n") || " "}</pre>
</div>

<style>
  .job {
    border: 2px solid var(--border);
    background: var(--terminal-bg);
  }
  .head {
    display: flex;
    justify-content: space-between;
    padding: 8px 12px;
    border-bottom: 2px solid var(--border);
    background: var(--surface);
    font-size: 12px;
  }
  .title {
    font-weight: 700;
  }
  .status {
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }
  .running {
    color: var(--warn);
  }
  .done {
    color: var(--accent);
  }
  .failed {
    color: var(--danger);
  }
  pre {
    margin: 0;
    padding: 12px;
    max-height: 240px;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 12px;
    line-height: 1.5;
    white-space: pre-wrap;
    word-break: break-all;
  }
</style>
