<script lang="ts">
  import { onMount } from "svelte";
  import { Terminal } from "@xterm/xterm";
  import { FitAddon } from "@xterm/addon-fit";
  import "@xterm/xterm/css/xterm.css";
  import { wsURL } from "../lib/api";
  import { app } from "../lib/state.svelte";
  import { xtermTheme } from "../lib/xtermTheme";

  let host: HTMLDivElement;
  let status = $state<"connecting" | "open" | "closed">("connecting");
  let term: Terminal | undefined;
  let connect: () => void = () => {};

  $effect(() => {
    app.theme;
    if (term) term.options.theme = xtermTheme(app.theme);
  });

  onMount(() => {
    term = new Terminal({
      fontFamily: '"JetBrains Mono", monospace',
      fontSize: 13,
      lineHeight: 1.2,
      cursorBlink: true,
      cursorStyle: "block",
      scrollback: 5000,
      theme: xtermTheme(app.theme),
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    fit.fit();
    document.fonts.ready.then(() => fit.fit());

    let ws: WebSocket | undefined;
    const enc = new TextEncoder();
    const sendSize = () => {
      if (ws?.readyState === WebSocket.OPEN && term) ws.send(JSON.stringify({ t: "resize", cols: term.cols, rows: term.rows }));
    };
    connect = () => {
      term!.reset();
      status = "connecting";
      ws = new WebSocket(wsURL("/api/terminal"));
      ws.binaryType = "arraybuffer";
      ws.onopen = () => {
        status = "open";
        sendSize();
        term!.focus();
      };
      ws.onmessage = (e) => {
        if (typeof e.data === "string") {
          const m = JSON.parse(e.data);
          if (m.t === "exit") term!.write("\r\n\x1b[2m[session ended]\x1b[0m\r\n");
          return;
        }
        term!.write(new Uint8Array(e.data));
      };
      ws.onclose = () => (status = "closed");
    };
    const dataSub = term.onData((d) => {
      if (ws?.readyState === WebSocket.OPEN) ws.send(enc.encode(d));
    });
    const resizeSub = term.onResize(sendSize);
    const ro = new ResizeObserver(() => {
      try {
        fit.fit();
      } catch {}
    });
    ro.observe(host);
    connect();
    return () => {
      ws?.close();
      ro.disconnect();
      dataSub.dispose();
      resizeSub.dispose();
      term?.dispose();
      term = undefined;
    };
  });
</script>

<div class="head">
  <h1>Terminal</h1>
  <span class="status mono {status}">{status === "open" ? "Connected" : status === "connecting" ? "Connecting" : "Disconnected"}</span>
  {#if status === "closed"}
    <button class="btn small" onclick={() => connect()}>New session</button>
  {/if}
</div>
<p class="muted note">A full shell on the server, running as the BlockHost daemon's user. Commands here can change or break the system.</p>
<div class="term-wrap">
  <div class="term" bind:this={host}></div>
</div>

<style>
  .head {
    display: flex;
    align-items: center;
    gap: 16px;
  }
  .status {
    font-size: 12px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }
  .open {
    color: var(--accent);
  }
  .connecting {
    color: var(--warn);
  }
  .closed {
    color: var(--danger);
  }
  .note {
    font-size: 13px;
    margin: 8px 0 16px;
  }
  .term-wrap {
    border: 2px solid var(--border);
    background: var(--terminal-bg);
    padding: 8px 0 8px 8px;
    height: calc(100vh - 200px);
    min-height: 360px;
  }
  .term {
    height: 100%;
  }
  .term :global(.xterm-viewport) {
    background: var(--terminal-bg) !important;
  }
</style>
