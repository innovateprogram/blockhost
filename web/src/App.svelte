<script lang="ts">
  import { onMount } from "svelte";
  import { app, loadAuth, toggleTheme } from "./lib/state.svelte";
  import Dashboard from "./routes/Dashboard.svelte";
  import NewServer from "./routes/NewServer.svelte";
  import ServerPage from "./routes/ServerPage.svelte";
  import Terminal from "./routes/Terminal.svelte";
  import Settings from "./routes/Settings.svelte";
  import Tasks from "./routes/Tasks.svelte";
  import AuthScreen from "./routes/AuthScreen.svelte";

  onMount(loadAuth);
</script>

{#if !app.auth}
  <div class="boot mono muted">{app.offline ? "Waiting for the BlockHost daemon..." : "Loading..."}</div>
{:else if !app.auth.setupDone || !app.auth.authenticated}
  <AuthScreen />
{:else}

<header class="topbar">
  <a class="brand" href="#/">
    <span class="logo" aria-hidden="true"><i></i><i></i><i></i><i></i></span>
    <span class="mono">BLOCKHOST</span>
  </a>
  <nav>
    <a href="#/" class:active={app.route.name === "dashboard" || app.route.name === "new" || app.route.name === "server"}>Servers</a>
    <a href="#/tasks" class:active={app.route.name === "tasks"}>Tasks</a>
    <a href="#/terminal" class:active={app.route.name === "terminal"}>Terminal</a>
    <a href="#/settings" class:active={app.route.name === "settings"}>Settings</a>
  </nav>
  <div class="right">
    {#if app.offline}
      <span class="offline mono">DAEMON OFFLINE</span>
    {:else if app.stats}
      <span class="host mono muted">{app.stats.hostname}</span>
    {/if}
    <button class="btn small ghost" onclick={toggleTheme} aria-label="Toggle theme">
      {app.theme === "dark" ? "Light" : "Dark"}
    </button>
  </div>
</header>

<main>
  {#if app.route.name === "dashboard"}
    <Dashboard />
  {:else if app.route.name === "new"}
    <NewServer />
  {:else if app.route.name === "terminal"}
    <Terminal />
  {:else if app.route.name === "tasks"}
    <Tasks />
  {:else if app.route.name === "settings"}
    <Settings />
  {:else if app.route.name === "server"}
    {#key app.route.id}
      <ServerPage id={app.route.id} tab={app.route.tab} />
    {/key}
  {/if}
</main>
{/if}

<style>
  .boot {
    min-height: 100vh;
    display: grid;
    place-items: center;
    font-size: 13px;
  }
  .topbar {
    position: sticky;
    top: 0;
    z-index: 10;
    display: flex;
    align-items: center;
    gap: 24px;
    height: 56px;
    padding: 0 24px;
    background: var(--surface);
    border-bottom: 2px solid var(--border);
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 12px;
    text-decoration: none;
    font-weight: 700;
    font-size: 15px;
    letter-spacing: 0.08em;
  }
  .logo {
    display: grid;
    grid-template-columns: 8px 8px;
    gap: 2px;
  }
  .logo i {
    width: 8px;
    height: 8px;
    background: var(--accent);
  }
  .logo i:nth-child(2) {
    background: var(--text);
  }
  .logo i:nth-child(3) {
    background: var(--muted);
  }
  nav {
    display: flex;
    gap: 8px;
  }
  nav a {
    font-family: var(--font-mono);
    font-size: 12px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    text-decoration: none;
    color: var(--muted);
    padding: 4px 8px;
    border-bottom: 2px solid transparent;
  }
  nav a.active {
    color: var(--text);
    border-bottom-color: var(--accent);
  }
  .right {
    margin-left: auto;
    display: flex;
    align-items: center;
    gap: 16px;
  }
  .host {
    font-size: 12px;
  }
  .offline {
    font-size: 12px;
    font-weight: 700;
    color: #fff;
    background: var(--danger);
    padding: 4px 8px;
  }
  main {
    max-width: 1440px;
    margin: 0 auto;
    padding: 24px;
  }
  @media (max-width: 640px) {
    .topbar {
      padding: 0 16px;
      gap: 16px;
    }
    .host {
      display: none;
    }
    main {
      padding: 16px;
    }
  }
</style>
