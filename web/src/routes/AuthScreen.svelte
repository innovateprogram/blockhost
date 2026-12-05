<script lang="ts">
  import { onMount } from "svelte";
  import { api } from "../lib/api";
  import { app, enter } from "../lib/state.svelte";

  const setup = $derived(!app.auth?.setupDone);

  let password = $state("");
  let confirm = $state("");
  let hostname = $state("");
  let timezone = $state("");
  let code = $state("");
  let timezones = $state<string[]>([]);
  let busy = $state(false);
  let error = $state("");
  let warnings = $state<string[]>([]);

  onMount(async () => {
    if (!setup) return;
    hostname = (app.auth?.hostname || "blockhost").toLowerCase().replace(/[^a-z0-9-]/g, "-").replace(/^-+|-+$/g, "").slice(0, 63) || "blockhost";
    timezone = app.auth?.timezone || "UTC";
    try {
      timezones = await api.setupTimezones();
      if (!timezones.includes(timezone)) {
        const guess = Intl.DateTimeFormat().resolvedOptions().timeZone;
        timezone = timezones.includes(guess) ? guess : "UTC";
      }
    } catch {}
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    error = "";
    if (setup && password !== confirm) {
      error = "The passwords do not match.";
      return;
    }
    busy = true;
    try {
      if (setup) {
        const res = await api.setup({ password, hostname, timezone, code });
        warnings = res.warnings;
        if (warnings.length === 0) await enter();
      } else {
        await api.login(password);
        await enter();
      }
    } catch (err) {
      error = (err as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<div class="screen">
  <div class="brand">
    <span class="logo" aria-hidden="true"><i></i><i></i><i></i><i></i></span>
    <span class="mono">BLOCKHOST</span>
  </div>

  {#if warnings.length}
    <div class="panel card">
      <h1>Setup complete</h1>
      <p class="muted">Your password is set. Some system settings could not be applied:</p>
      {#each warnings as w}<div class="warn-box">{w}</div>{/each}
      <button class="btn primary" onclick={enter}>Continue</button>
    </div>
  {:else}
    <form class="panel card" onsubmit={submit}>
      {#if setup}
        <h1>Welcome</h1>
        <p class="muted">Set up this BlockHost server. The admin password protects the control panel and the desktop app.</p>
        {#if app.auth?.needsCode}
          <label class="field">
            <span>Setup code</span>
            <input type="text" bind:value={code} placeholder="XXXX-XXXX" autocomplete="off" spellcheck="false" class="mono" required />
            <small class="muted">Shown on the server's screen and in the daemon log.</small>
          </label>
        {/if}
        <label class="field">
          <span>Server name</span>
          <input type="text" bind:value={hostname} maxlength="63" pattern="[a-z0-9]([a-z0-9-]*[a-z0-9])?" required />
          <small class="muted">Lowercase letters, digits and dashes. Reachable as {hostname || "name"}.local on your network.</small>
        </label>
        <label class="field">
          <span>Timezone</span>
          <select bind:value={timezone}>
            {#each timezones.length ? timezones : [timezone] as tz}<option value={tz}>{tz}</option>{/each}
          </select>
        </label>
        <label class="field">
          <span>Admin password</span>
          <input type="password" bind:value={password} minlength="8" autocomplete="new-password" required />
        </label>
        <label class="field">
          <span>Confirm password</span>
          <input type="password" bind:value={confirm} minlength="8" autocomplete="new-password" required />
        </label>
      {:else}
        <h1>Log in</h1>
        <p class="muted mono host">{app.auth?.hostname}</p>
        <label class="field">
          <span>Admin password</span>
          <input type="password" bind:value={password} autocomplete="current-password" required />
        </label>
      {/if}
      {#if error}<div class="error-box">{error}</div>{/if}
      <button class="btn primary" type="submit" disabled={busy}>
        {busy ? "Please wait..." : setup ? "Finish setup" : "Log in"}
      </button>
    </form>
  {/if}
</div>

<style>
  .screen {
    min-height: 100vh;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 24px;
    padding: 24px;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 12px;
    font-weight: 700;
    font-size: 18px;
    letter-spacing: 0.08em;
  }
  .logo {
    display: grid;
    grid-template-columns: 10px 10px;
    gap: 2px;
  }
  .logo i {
    width: 10px;
    height: 10px;
    background: var(--accent);
  }
  .logo i:nth-child(2) {
    background: var(--text);
  }
  .logo i:nth-child(3) {
    background: var(--muted);
  }
  .card {
    width: min(440px, 100%);
    padding: 32px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  .card p {
    margin: -8px 0 0;
  }
  .host {
    font-size: 13px;
  }
  small {
    font-size: 12px;
  }
  .warn-box {
    border: 2px solid var(--warn);
    padding: 12px 16px;
    font-size: 13px;
  }
  .btn {
    align-self: stretch;
  }
</style>
