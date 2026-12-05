<script lang="ts">
  import { onMount } from "svelte";
  import { api, type SystemSettings, type Token } from "../lib/api";
  import { logout } from "../lib/state.svelte";
  import Toggle from "../lib/components/Toggle.svelte";
  import Modal from "../lib/components/Modal.svelte";
  import JobLog from "../lib/components/JobLog.svelte";

  let sys = $state<SystemSettings | null>(null);
  let timezones = $state<string[]>([]);
  let tokens = $state<Token[]>([]);
  let hostname = $state("");
  let timezone = $state("");
  let msg = $state<Record<string, { ok: boolean; text: string }>>({});

  let pwCurrent = $state("");
  let pwNew = $state("");
  let pwConfirm = $state("");

  let sambaPrompt = $state(false);
  let sambaPassword = $state("");
  let power = $state<"reboot" | "shutdown" | null>(null);
  let poweringOff = $state("");
  let updateJob = $state<string | null>(null);
  let revoke = $state<Token | null>(null);

  const readOnly = $derived(!!sys && (!sys.root || !sys.systemd));

  function say(key: string, ok: boolean, text: string) {
    msg = { ...msg, [key]: { ok, text } };
  }

  async function load() {
    try {
      sys = await api.systemSettings();
      hostname = sys.hostname;
      timezone = sys.timezone;
      tokens = await api.tokens();
    } catch (e) {
      say("load", false, (e as Error).message);
    }
  }

  onMount(() => {
    load();
    api.timezones().then((t) => (timezones = t)).catch(() => {});
  });

  async function run(key: string, fn: () => Promise<unknown>, okText: string) {
    msg = { ...msg, [key]: { ok: true, text: "" } };
    try {
      const res = await fn();
      if (res && typeof res === "object" && "hostname" in res) sys = res as SystemSettings;
      say(key, true, okText);
    } catch (e) {
      say(key, false, (e as Error).message);
    }
  }

  async function changePassword(e: SubmitEvent) {
    e.preventDefault();
    if (pwNew !== pwConfirm) {
      say("pw", false, "The new passwords do not match.");
      return;
    }
    await run("pw", () => api.changePassword(pwCurrent, pwNew), "Password changed. Other browser sessions were logged out.");
    if (msg.pw?.ok) pwCurrent = pwNew = pwConfirm = "";
  }

  async function toggleSamba(on: boolean) {
    if (on) {
      sambaPassword = "";
      sambaPrompt = true;
      return;
    }
    await run("samba", () => api.setSamba(false, ""), "File sharing turned off.");
  }

  async function enableSamba() {
    sambaPrompt = false;
    await run("samba", () => api.setSamba(true, sambaPassword), "File sharing turned on.");
    sambaPassword = "";
  }

  async function startUpdate() {
    try {
      const j = await api.systemUpdate();
      updateJob = j.id;
    } catch (e) {
      say("update", false, (e as Error).message);
    }
  }

  async function doPower() {
    const action = power!;
    power = null;
    try {
      await api.power(action);
      poweringOff = action === "reboot" ? "Restarting. This page reconnects when the server is back." : "Shutting down. You can close this page.";
    } catch (e) {
      say("power", false, (e as Error).message);
    }
  }

  async function doRevoke() {
    const t = revoke!;
    revoke = null;
    try {
      await api.revokeToken(t.id);
      tokens = tokens.filter((x) => x.id !== t.id);
    } catch (e) {
      say("tokens", false, (e as Error).message);
    }
  }

  function when(ts: number) {
    return new Date(ts * 1000).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  }
</script>

{#snippet note(key: string)}
  {#if msg[key]?.text}
    <div class={msg[key].ok ? "ok mono" : "error-box"}>{msg[key].text}</div>
  {/if}
{/snippet}

<h1>Settings</h1>

{#if poweringOff}
  <div class="warn-box top">{poweringOff}</div>
{/if}
{#if readOnly}
  <div class="warn-box top">
    The daemon is not running as root{sys && !sys.systemd ? " or systemd is missing" : ""}, so system settings below are read-only. On BlockHost OS they work normally.
  </div>
{/if}
{@render note("load")}

<div class="grid">
  <div class="col">
    <section class="panel section">
      <h2>System</h2>
      <label class="field">
        <span>Server name</span>
        <div class="inline">
          <input type="text" bind:value={hostname} maxlength="63" disabled={readOnly} />
          <button class="btn" disabled={readOnly || !sys || hostname === sys.hostname} onclick={() => run("host", () => api.setHostname(hostname), "Server name changed.")}>Save</button>
        </div>
      </label>
      {@render note("host")}
      <label class="field">
        <span>Timezone</span>
        <div class="inline">
          <select bind:value={timezone} disabled={readOnly}>
            {#each timezones.length ? timezones : [timezone] as tz}<option value={tz}>{tz}</option>{/each}
          </select>
          <button class="btn" disabled={readOnly || !sys || timezone === sys.timezone} onclick={() => run("tz", () => api.setTimezone(timezone), "Timezone changed.")}>Save</button>
        </div>
      </label>
      {@render note("tz")}
    </section>

    <section class="panel section">
      <h2>Display</h2>
      <p class="muted small">
        What this machine shows on its own monitor. Until the BlockHost screen app arrives, both modes show the
        address and setup code on the text console.
      </p>
      <div class="seg" role="radiogroup" aria-label="Display mode">
        {#each [["screen", "With screen"], ["headless", "Headless"]] as [value, label]}
          <button
            class="seg-btn mono"
            class:on={sys?.display === value}
            role="radio"
            aria-checked={sys?.display === value}
            disabled={readOnly}
            onclick={() =>
              sys?.display !== value &&
              run("display", () => api.setDisplay(value as "screen" | "headless"), `Display set to ${label}.`)}
          >
            {label}
          </button>
        {/each}
      </div>
      {@render note("display")}
    </section>

    <section class="panel section">
      <h2>Services</h2>
      <div class="svc">
        <div>
          <b>SSH</b>
          <p class="muted">Remote shell on port 22. Log in as <span class="mono">blockhost</span> with the admin password.</p>
        </div>
        <Toggle
          checked={!!sys?.ssh.enabled}
          disabled={readOnly || !sys?.ssh.available}
          label="SSH"
          onchange={(v) => run("ssh", () => api.setSSH(v), v ? "SSH turned on." : "SSH turned off.")}
        />
      </div>
      {#if sys && !sys.ssh.available}<p class="muted small">OpenSSH server is not installed.</p>{/if}
      {@render note("ssh")}
      <div class="svc">
        <div>
          <b>Windows file sharing</b>
          <p class="muted">Shows the server folders in Windows Explorer as <span class="mono">\\{sys?.hostname ?? "server"}\minecraft</span>. Log in as <span class="mono">{sys?.sambaUser}</span> with the admin password.</p>
        </div>
        <Toggle
          checked={!!sys?.samba.enabled}
          disabled={readOnly || !sys?.samba.available}
          label="Windows file sharing"
          onchange={toggleSamba}
        />
      </div>
      {#if sys && !sys.samba.available}<p class="muted small">Samba is not installed.</p>{/if}
      {@render note("samba")}
    </section>

    <section class="panel section">
      <div class="section-title">
        <h2>Updates</h2>
        {#if sys?.rebootRequired}<span class="warn mono">Reboot required</span>{/if}
      </div>
      <p class="muted small">Installs the latest Debian and BlockHost packages. Minecraft servers keep running.</p>
      <div><button class="btn" disabled={readOnly || !!updateJob} onclick={startUpdate}>Check and install updates</button></div>
      {@render note("update")}
      {#if updateJob}<JobLog jobId={updateJob} ondone={() => load()} />{/if}
    </section>

    <section class="panel section">
      <h2>Power</h2>
      <p class="muted small">Running Minecraft servers are stopped and saved first.</p>
      <div class="row-gap">
        <button class="btn" disabled={readOnly} onclick={() => (power = "reboot")}>Restart</button>
        <button class="btn danger" disabled={readOnly} onclick={() => (power = "shutdown")}>Shut down</button>
      </div>
      {@render note("power")}
    </section>
  </div>

  <div class="col">
    <section class="panel section">
      <h2>Admin password</h2>
      <form class="form" onsubmit={changePassword}>
        <label class="field"><span>Current password</span><input type="password" bind:value={pwCurrent} autocomplete="current-password" required /></label>
        <label class="field"><span>New password</span><input type="password" bind:value={pwNew} minlength="8" autocomplete="new-password" required /></label>
        <label class="field"><span>Confirm new password</span><input type="password" bind:value={pwConfirm} minlength="8" autocomplete="new-password" required /></label>
        {@render note("pw")}
        <div class="row-gap">
          <button class="btn primary" type="submit">Change password</button>
          <button class="btn ghost" type="button" onclick={logout}>Log out</button>
        </div>
      </form>
    </section>

    <section class="panel section">
      <h2>Paired devices</h2>
      <p class="muted small">Desktop apps that signed in with the admin password. Remove one to sign it out.</p>
      {#if tokens.length === 0}
        <p class="muted small">No devices are paired.</p>
      {:else}
        <ul class="devices">
          {#each tokens as t (t.id)}
            <li>
              <div>
                <b>{t.name}</b>
                <span class="muted mono">Paired {when(t.created)} · last seen {when(t.lastUsed)}</span>
              </div>
              <button class="btn small ghost danger" onclick={() => (revoke = t)}>Remove</button>
            </li>
          {/each}
        </ul>
      {/if}
      {@render note("tokens")}
    </section>

    <section class="panel section">
      <h2>About</h2>
      <dl>
        <dt>Version</dt><dd class="mono">{sys?.version}</dd>
        <dt>Data folder</dt><dd class="mono">{sys?.dataDir}</dd>
        <dt>Certificate</dt><dd class="mono fp">{sys?.fingerprint || "HTTPS disabled"}</dd>
      </dl>
    </section>
  </div>
</div>

{#if sambaPrompt}
  <Modal title="Turn on file sharing" onclose={() => (sambaPrompt = false)}>
    <p class="small">Enter the admin password. It also becomes the password for the <span class="mono">{sys?.sambaUser}</span> share login.</p>
    <label class="field"><span>Admin password</span><input type="password" bind:value={sambaPassword} onkeydown={(e) => e.key === "Enter" && enableSamba()} /></label>
    {#snippet actions()}
      <button class="btn" onclick={() => (sambaPrompt = false)}>Cancel</button>
      <button class="btn primary" disabled={!sambaPassword} onclick={enableSamba}>Turn on</button>
    {/snippet}
  </Modal>
{/if}

{#if power}
  <Modal title={power === "reboot" ? "Restart server" : "Shut down server"} onclose={() => (power = null)}>
    <p class="small">{power === "reboot" ? "Restart the machine now?" : "Turn the machine off now? You will need physical access to turn it back on."}</p>
    {#snippet actions()}
      <button class="btn" onclick={() => (power = null)}>Cancel</button>
      <button class="btn danger" onclick={doPower}>{power === "reboot" ? "Restart" : "Shut down"}</button>
    {/snippet}
  </Modal>
{/if}

{#if revoke}
  <Modal title="Remove device" onclose={() => (revoke = null)}>
    <p class="small">Sign out <b>{revoke.name}</b>? It will need the admin password to pair again.</p>
    {#snippet actions()}
      <button class="btn" onclick={() => (revoke = null)}>Cancel</button>
      <button class="btn danger" onclick={doRevoke}>Remove</button>
    {/snippet}
  </Modal>
{/if}

<style>
  h1 {
    margin-bottom: 16px;
  }
  .top {
    margin-bottom: 16px;
  }
  .grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px;
    align-items: start;
  }
  .col {
    display: flex;
    flex-direction: column;
    gap: 16px;
    min-width: 0;
  }
  .inline {
    display: flex;
    gap: 8px;
  }
  .small,
  .svc p {
    font-size: 13px;
    margin: 0;
  }
  .svc {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 16px;
  }
  .svc b {
    font-size: 14px;
  }
  .ok {
    color: var(--accent);
    font-size: 12px;
  }
  .warn {
    color: var(--warn);
    font-size: 12px;
    font-weight: 700;
  }
  .form {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .devices {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .devices li {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    padding: 8px 12px;
    border: 2px solid var(--border);
  }
  .devices div {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .devices span {
    font-size: 11px;
  }
  dl {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 8px 16px;
    margin: 0;
    font-size: 13px;
  }
  dt {
    font-family: var(--font-mono);
    font-size: 11px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.08em;
    color: var(--muted);
  }
  dd {
    margin: 0;
    word-break: break-all;
  }
  .fp {
    font-size: 11px;
  }
  @media (max-width: 1000px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
  .seg {
    display: inline-flex;
    border: 2px solid var(--border);
  }
  .seg-btn {
    background: transparent;
    color: var(--muted);
    border: 0;
    padding: 8px 16px;
    font-size: 12px;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    cursor: pointer;
  }
  .seg-btn + .seg-btn {
    border-left: 2px solid var(--border);
  }
  .seg-btn.on {
    background: var(--accent);
    color: var(--accent-text);
  }
  .seg-btn:disabled {
    cursor: not-allowed;
  }
</style>
