<script lang="ts">
  import { onMount } from "svelte";
  import { Terminal } from "@xterm/xterm";
  import { FitAddon } from "@xterm/addon-fit";
  import "@xterm/xterm/css/xterm.css";
  import { consoleURL, type ServerState } from "../api";
  import { app } from "../state.svelte";

  let {
    serverId,
    serverState,
    onstate,
  }: { serverId: string; serverState: ServerState; onstate?: (s: ServerState) => void } = $props();

  let host: HTMLDivElement;
  let input = $state("");
  let connected = $state(false);
  let error = $state("");
  let history: string[] = [];
  let historyPos = -1;
  let term: Terminal | undefined;

  const canSend = $derived(connected && (serverState === "running" || serverState === "starting"));

  const mcColors: Record<string, string> = {
    "0": "30", "1": "34", "2": "32", "3": "36", "4": "31", "5": "35", "6": "33", "7": "37",
    "8": "90", "9": "94", a: "92", b: "96", c: "91", d: "95", e: "93", f: "97",
    l: "1", m: "9", n: "4", o: "3", r: "0", k: "",
  };

  function toAnsi(line: string): string {
    let out = line.replace(/§([0-9a-fk-or])/gi, (_, c: string) => {
      const code = mcColors[c.toLowerCase()];
      return code ? `\x1b[${code}m` : "";
    });
    if (out !== line) out += "\x1b[0m";
    if (line.startsWith("[BlockHost]")) return `\x1b[1;32m${out}\x1b[0m`;
    if (line.startsWith("> ")) return `\x1b[2m${out}\x1b[0m`;
    if (/\/(WARN|WARNING)\]/.test(line)) return `\x1b[33m${out}\x1b[0m`;
    if (/\/(ERROR|FATAL|SEVERE)\]/.test(line)) return `\x1b[31m${out}\x1b[0m`;
    return out;
  }

  function themeFor(): Record<string, string> {
    const css = getComputedStyle(document.documentElement);
    const v = (n: string) => css.getPropertyValue(n).trim();
    const dark = app.theme === "dark";
    return {
      background: v("--terminal-bg"),
      foreground: v("--text"),
      cursor: v("--terminal-bg"),
      selectionBackground: v("--accent"),
      selectionForeground: v("--accent-text"),
      green: dark ? "#5fae3e" : "#3d7f22",
      brightGreen: dark ? "#7fcf5c" : "#4e9a2f",
      yellow: dark ? "#d9a62e" : "#9a6f0a",
      brightYellow: dark ? "#e8c15c" : "#a87d12",
      red: dark ? "#e05a52" : "#b3322b",
      brightRed: dark ? "#f07a72" : "#c8423b",
      blue: dark ? "#4a90d9" : "#2f6fb8",
      brightBlue: dark ? "#6aaaf0" : "#3b7fcc",
      white: dark ? "#d0d0d0" : "#3a3a3a",
      brightWhite: dark ? "#ffffff" : "#1a1a1a",
      black: dark ? "#2e2e2e" : "#6b6b67",
      brightBlack: dark ? "#6b6b6b" : "#8a8a8a",
    };
  }

  $effect(() => {
    app.theme;
    if (term) term.options.theme = themeFor();
  });

  onMount(() => {
    term = new Terminal({
      convertEol: true,
      disableStdin: true,
      cursorBlink: false,
      cursorStyle: "bar",
      cursorInactiveStyle: "none",
      fontFamily: '"JetBrains Mono", monospace',
      fontSize: 13,
      lineHeight: 1.2,
      scrollback: 5000,
      theme: themeFor(),
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    document.fonts.ready.then(() => fit.fit());
    fit.fit();
    const ro = new ResizeObserver(() => {
      try {
        fit.fit();
      } catch {}
    });
    ro.observe(host);

    let ws: WebSocket | undefined;
    let closed = false;
    let retry: number | undefined;

    const connect = () => {
      ws = new WebSocket(consoleURL(serverId));
      ws.onopen = () => {
        connected = true;
        error = "";
      };
      ws.onmessage = (e) => {
        const m = JSON.parse(e.data) as { t: string; d?: string; lines?: string[] };
        if (m.t === "backlog") {
          term!.reset();
          if (m.lines?.length) term!.write(m.lines.map(toAnsi).join("\n") + "\n");
        } else if (m.t === "line") {
          term!.write(toAnsi(m.d ?? "") + "\n");
        } else if (m.t === "state") {
          onstate?.(m.d as ServerState);
        } else if (m.t === "error") {
          error = m.d ?? "";
        }
      };
      ws.onclose = () => {
        connected = false;
        if (!closed) retry = window.setTimeout(connect, 2000);
      };
    };
    connect();
    sendFn = (cmd: string) => ws?.send(JSON.stringify({ t: "cmd", d: cmd }));

    return () => {
      closed = true;
      window.clearTimeout(retry);
      ws?.close();
      ro.disconnect();
      term?.dispose();
      term = undefined;
    };
  });

  let sendFn: ((cmd: string) => void) | undefined;

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const cmd = input.trim();
    if (!cmd || !canSend) return;
    sendFn?.(cmd);
    if (history[history.length - 1] !== cmd) history.push(cmd);
    if (history.length > 100) history.shift();
    historyPos = -1;
    input = "";
    error = "";
    term?.scrollToBottom();
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === "ArrowUp" && history.length) {
      e.preventDefault();
      historyPos = historyPos < 0 ? history.length - 1 : Math.max(0, historyPos - 1);
      input = history[historyPos];
    } else if (e.key === "ArrowDown" && historyPos >= 0) {
      e.preventDefault();
      historyPos++;
      if (historyPos >= history.length) {
        historyPos = -1;
        input = "";
      } else {
        input = history[historyPos];
      }
    }
  }
</script>

<div class="console">
  <div class="term" bind:this={host}></div>
  <form class="input" onsubmit={submit}>
    <span class="prompt mono">&gt;</span>
    <input
      type="text"
      bind:value={input}
      onkeydown={onKey}
      placeholder={!connected ? "Connecting..." : canSend ? "Type a command, e.g. say hello" : "Start the server to send commands"}
      disabled={!canSend}
      autocomplete="off"
      spellcheck="false"
      aria-label="Console command"
    />
    <button class="btn small" type="submit" disabled={!canSend || !input.trim()}>Send</button>
  </form>
  {#if error}<div class="err">{error}</div>{/if}
</div>

<style>
  .console {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
    border: 2px solid var(--border);
    background: var(--terminal-bg);
  }
  .term {
    flex: 1;
    min-height: 0;
    padding: 8px 0 8px 8px;
  }
  .term :global(.xterm-viewport) {
    background: var(--terminal-bg) !important;
  }
  .input {
    display: flex;
    align-items: center;
    gap: 8px;
    border-top: 2px solid var(--border);
    padding: 8px;
    background: var(--surface);
  }
  .prompt {
    color: var(--accent);
    font-weight: 700;
    padding: 0 4px;
  }
  .input input {
    flex: 1;
    height: 32px;
    font-family: var(--font-mono);
    font-size: 13px;
    border-color: transparent;
    background: transparent;
    padding: 0 4px;
  }
  .input input:focus {
    border-color: transparent;
  }
  .err {
    padding: 4px 12px 8px;
    color: var(--danger);
    font-size: 12px;
    background: var(--surface);
  }
</style>
