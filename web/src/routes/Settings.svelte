<script lang="ts">
  import { onMount } from "svelte";
  import { bytes } from "../lib/format";
  import TzPicker from "../lib/components/TzPicker.svelte";
  import { api, type SystemSettings, type DDNSView, type OffsiteView, type TailscaleStatus, type Token, type UpdateStatus, type WifiNetwork, type WifiStatus } from "../lib/api";
  import { logout } from "../lib/state.svelte";
  import Toggle from "../lib/components/Toggle.svelte";
  import Modal from "../lib/components/Modal.svelte";
  import JobLog from "../lib/components/JobLog.svelte";

  let sys = $state<SystemSettings | null>(null);
  let timezones = $state<string[]>([]);
  let tokens = $state<Token[]>([]);
  let hostname = $state("");
  let timezone = $state("");
  let sshPort = $state(22);
  let off = $state<OffsiteView | null>(null);
  let offForm = $state({ kind: "off", device: "", share: "", username: "", password: "", keep: 0 });
  let offBusy = $state(false);
  let dd = $state<DDNSView | null>(null);
  let ddForm = $state<Record<string, string>>({ provider: "" });
  let ddBusy = $state(false);
  const ddProvider = $derived(dd?.providers.find((p) => p.id === ddForm.provider));
  let bh = $state<UpdateStatus | null>(null);
  let bhJob = $state<string | null>(null);
  let bhBusy = $state(false);
  let ts = $state<TailscaleStatus | null>(null);
  let tsBusy = $state(false);
  let tsTimer: ReturnType<typeof setTimeout> | undefined;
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

  let wifi = $state<WifiStatus | null>(null);
  let networks = $state<WifiNetwork[]>([]);
  let scanning = $state(false);
  let wifiPrompt = $state<{ ssid: string; password: string; hidden: boolean } | null>(null);
  let wifiBusy = $state(false);

  async function loadWifi() {
    try {
      wifi = await api.wifi();
    } catch {}
  }

  async function scanWifi() {
    scanning = true;
    try {
      networks = await api.wifiScan();
    } catch (e) {
      say("wifi", false, (e as Error).message);
    } finally {
      scanning = false;
    }
  }

  function chooseWifi(n: WifiNetwork) {
    if (n.security === "open" || n.saved) connectWifi(n.ssid, "", false);
    else wifiPrompt = { ssid: n.ssid, password: "", hidden: false };
  }

  async function connectWifi(ssid: string, password: string, hidden: boolean) {
    wifiBusy = true;
    msg = { ...msg, wifi: { ok: true, text: "" } };
    try {
      wifi = await api.wifiConnect(ssid, password, hidden);
      wifiPrompt = null;
      say("wifi", true, `Connected to ${ssid}.`);
      scanWifi();
    } catch (e) {
      say("wifi", false, (e as Error).message);
      loadWifi();
    } finally {
      wifiBusy = false;
    }
  }

  async function forgetWifi(ssid: string) {
    try {
      wifi = await api.wifiForget(ssid);
    } catch (e) {
      say("wifi", false, (e as Error).message);
    }
  }

  function bars(signal: number) {
    return signal >= 75 ? 4 : signal >= 50 ? 3 : signal >= 25 ? 2 : 1;
  }

  const secLabel: Record<string, string> = { open: "Open", wpa: "WPA2", sae: "WPA3", wep: "WEP", enterprise: "Enterprise" };

  const readOnly = $derived(!!sys && (!sys.root || !sys.systemd));

  function say(key: string, ok: boolean, text: string) {
    msg = { ...msg, [key]: { ok, text } };
  }

  async function load() {
    try {
      sys = await api.systemSettings();
      hostname = sys.hostname;
      timezone = sys.timezone;
      sshPort = sys.sshPort;
      tokens = await api.tokens();
    } catch (e) {
      say("load", false, (e as Error).message);
    }
  }

  function fillOffsite(v: OffsiteView) {
    off = v;
    const s = v.status;
    offForm = { kind: s.kind, device: s.device ?? "", share: (s.share ?? "").replaceAll("/", "\\"), username: s.username ?? "", password: "", keep: s.keep };
  }

  async function loadOffsite() {
    try {
      fillOffsite(await api.offsite());
    } catch {}
  }

  async function offsiteSave() {
    offBusy = true;
    msg = { ...msg, offsite: { ok: true, text: "" } };
    try {
      fillOffsite(await api.setOffsite({ ...offForm }));
      if (offForm.kind === "off") say("offsite", true, "Backup copies turned off.");
      else {
        const t = await api.testOffsite();
        say("offsite", true, `Saved. Copies go to ${t.where}` + (t.total ? ` (${bytes(t.free)} free).` : "."));
      }
    } catch (e) {
      say("offsite", false, (e as Error).message);
    }
    offBusy = false;
  }

  function fillDDNS(v: DDNSView) {
    dd = v;
    const s = v.status;
    ddForm = { provider: s.provider, domain: s.domain ?? "", username: s.username ?? "", zone: s.zone ?? "", url: s.url ?? "", token: "" };
  }

  async function loadDDNS() {
    try {
      fillDDNS(await api.ddns());
    } catch {}
  }

  async function ddnsAction(key: "save" | "update" | "off") {
    ddBusy = true;
    msg = { ...msg, ddns: { ok: true, text: "" } };
    try {
      if (key === "update") fillDDNS(await api.updateDDNS());
      else if (key === "off") {
        fillDDNS(await api.setDDNS({ provider: "" }));
        say("ddns", true, "Dynamic DNS turned off.");
      } else {
        fillDDNS(await api.setDDNS({ ...ddForm, provider: ddForm.provider }));
        if (dd?.status.state === "ok") say("ddns", true, "Saved and updated.");
      }
    } catch (e) {
      say("ddns", false, (e as Error).message);
    }
    ddBusy = false;
  }

  async function loadUpdate() {
    try {
      bh = await api.blockhostUpdate();
      if (!bh.checked) bh = await api.blockhostCheck();
    } catch {}
  }

  async function updateAction(key: "check" | "beta-on" | "beta-off" | "apply") {
    bhBusy = true;
    msg = { ...msg, blockhost: { ok: true, text: "" } };
    try {
      if (key === "apply") {
        bhJob = (await api.blockhostApply()).id;
      } else {
        bh = key === "check" ? await api.blockhostCheck() : await api.blockhostBeta(key === "beta-on");
      }
    } catch (e) {
      say("blockhost", false, (e as Error).message);
    }
    bhBusy = false;
  }

  async function loadTailscale() {
    clearTimeout(tsTimer);
    let wait = 15000;
    try {
      ts = await api.tailscale();
      if (ts.enabled && ts.state !== "running") wait = 2000;
    } catch {
      wait = 30000;
    }
    tsTimer = setTimeout(loadTailscale, wait);
  }

  async function tailscaleAction(key: "on" | "off" | "logout") {
    tsBusy = true;
    msg = { ...msg, tailscale: { ok: true, text: "" } };
    try {
      ts = key === "logout" ? await api.tailscaleLogout() : await api.setTailscale(key === "on");
      if (key !== "on") say("tailscale", true, key === "off" ? "Tailscale turned off." : "Signed out of Tailscale.");
      loadTailscale();
    } catch (e) {
      say("tailscale", false, (e as Error).message);
    }
    tsBusy = false;
  }

  onMount(() => {
    load();
    loadWifi();
    loadTailscale();
    loadUpdate();
    loadDDNS();
    loadOffsite();
    api.timezones().then((t) => (timezones = t)).catch(() => {});
    return () => clearTimeout(tsTimer);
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
          <TzPicker list={timezones} bind:value={timezone} disabled={readOnly} />
          <button class="btn" disabled={readOnly || !sys || timezone === sys.timezone} onclick={() => run("tz", () => api.setTimezone(timezone), "Timezone changed.")}>Save</button>
        </div>
      </label>
      {@render note("tz")}
    </section>

    <section class="panel section">
      <div class="section-title">
        <h2>Wi-Fi</h2>
        {#if wifi?.available}
          <button class="btn small" disabled={scanning || wifiBusy || readOnly} onclick={scanWifi}>{scanning ? "Scanning..." : "Scan"}</button>
        {/if}
      </div>
      {#if wifi && !wifi.available}
        <p class="muted small">No Wi-Fi adapter found. This server uses a network cable.</p>
      {:else if wifi}
        <div class="wifi-state">
          <i class:on={wifi.state === "connected"} class:busy={wifi.state === "connecting"}></i>
          <span>{wifi.state === "connected" ? `Connected to ${wifi.ssid}` : wifi.state === "connecting" ? "Connecting..." : "Not connected"}</span>
          <span class="muted mono small">{wifi.addresses[0] ?? ""}</span>
        </div>
        {#if networks.length}
          <ul class="wifi-list">
            {#each networks as n (n.ssid)}
              <li>
                <button disabled={wifiBusy || readOnly} onclick={() => chooseWifi(n)}>
                  <span class="sig" aria-label="Signal {n.signal}%">{#each [1, 2, 3, 4] as b}<i class:on={b <= bars(n.signal)} style="height:{b * 4}px"></i>{/each}</span>
                  <span class="ssid">{n.ssid}</span>
                  <span class="muted mono small">{n.connected ? "CONNECTED" : n.saved ? "SAVED" : secLabel[n.security]}</span>
                </button>
              </li>
            {/each}
          </ul>
        {/if}
        {#if wifi.saved.length}
          <span class="field-label">Saved networks</span>
          <ul class="saved">
            {#each wifi.saved as ssid}
              <li><span>{ssid}</span><button class="btn small ghost danger" disabled={readOnly} onclick={() => forgetWifi(ssid)}>Forget</button></li>
            {/each}
          </ul>
        {/if}
        <div><button class="btn small ghost" disabled={readOnly || wifiBusy} onclick={() => (wifiPrompt = { ssid: "", password: "", hidden: true })}>Hidden network</button></div>
      {/if}
      {@render note("wifi")}
    </section>

    <section class="panel section">
      <h2>Display</h2>
      <p class="muted small">
        What this machine shows on its own monitor. With screen runs the BlockHost app full-screen. Headless shows a
        text console with the address and setup code.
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
      {#if sys?.display === "screen" && sys.screen.state === "active"}
        <p class="muted small">The screen app is running.</p>
      {:else if sys?.display === "screen" && sys.screen.state !== "unknown"}
        <div class="warn-box">
          The screen app is not running ({sys.screen.state}). The log below shows why.
          {#if sys.screen.log}<pre class="log mono">{sys.screen.log}</pre>{/if}
        </div>
        <div>
          <button class="btn small" disabled={readOnly} onclick={() => run("display", () => api.setDisplay("screen"), "Screen app restarted.")}>Restart screen app</button>
        </div>
      {/if}
      {@render note("display")}
    </section>

    <section class="panel section">
      <h2>Services</h2>
      <div class="svc">
        <div>
          <b>Browser access</b>
          <p class="muted">Serves this web panel to any browser on your network. Off by default; the BlockHost app does not need it. Turning it off closes this page for other computers.</p>
        </div>
        <Toggle
          checked={!!sys?.browser}
          disabled={readOnly}
          label="Browser access"
          onchange={(v) => run("browser", () => api.setBrowser(v), v ? "Browser access turned on." : "Browser access turned off.")}
        />
      </div>
      {@render note("browser")}
      <div class="svc">
        <div>
          <b>SSH</b>
          <p class="muted">Remote shell on port {sys?.sshPort ?? 22}. Log in as <span class="mono">blockhost</span> with the admin password.</p>
        </div>
        <Toggle
          checked={!!sys?.ssh.enabled}
          disabled={readOnly || !sys?.ssh.available}
          label="SSH"
          onchange={(v) => run("ssh", () => api.setSSH(v, sshPort), v ? `SSH turned on, port ${sshPort}.` : "SSH turned off.")}
        />
      </div>
      {#if sys?.ssh.available}
        <label class="field">
          <span>SSH port</span>
          <div class="inline port">
            <input type="number" min="1" max="65535" bind:value={sshPort} disabled={readOnly} />
            <button
              class="btn"
              disabled={readOnly || !sys || sshPort === sys.sshPort || !(sshPort >= 1 && sshPort <= 65535)}
              onclick={() => run("ssh", () => api.setSSH(!!sys?.ssh.enabled, sshPort), `SSH port set to ${sshPort}.`)}>Save</button
            >
          </div>
        </label>
      {/if}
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
      <h2>Remote access</h2>
      <div class="svc">
        <div>
          <b>Tailscale</b>
          <p class="muted">Use the BlockHost app away from home through your own private Tailscale network. Nothing is opened to the internet. Install Tailscale on your PC and sign in with the same account.</p>
        </div>
        <Toggle
          checked={!!ts?.enabled}
          disabled={readOnly || !ts?.installed || tsBusy}
          label="Tailscale"
          onchange={(v) => tailscaleAction(v ? "on" : "off")}
        />
      </div>
      {#if ts && !ts.installed}
        <p class="muted small">Tailscale is not installed on this server. Reinstall it from a newer BlockHost OS ISO to use it.</p>
      {:else if ts?.enabled && (tsBusy || ts.state === "starting" || (ts.state === "login" && !ts.authURL))}
        <p class="muted small mono">Starting Tailscale...</p>
      {:else if ts?.enabled && ts.state === "login"}
        <p class="muted small">Sign in to add this server to your Tailscale network. The link works on any device.</p>
        <p class="mono small link">{ts.authURL}</p>
        <div><a class="btn small" href={ts.authURL} target="_blank" rel="noopener noreferrer">Open sign-in page</a></div>
      {:else if ts?.enabled && ts.state === "running"}
        <div class="share">
          <span class="field-label">Tailscale address</span>
          <span class="mono addr">{ts.ip}</span>
          {#if ts.name}<span class="mono small muted">{ts.name}</span>{/if}
        </div>
        <p class="muted small">{ts.account ? `Signed in as ${ts.account}. ` : ""}The BlockHost app remembers this address and uses it when it cannot reach the server at home.</p>
        <div><button class="btn small" disabled={readOnly} onclick={() => tailscaleAction("logout")}>Sign out</button></div>
      {:else if ts?.enabled && ts.state === "stopped"}
        <p class="muted small">Tailscale is connected to your account but paused. Turn it off and on again to resume.</p>
      {/if}
      {#if ts?.error}<div class="error-box">{ts.error}</div>{/if}
      {@render note("tailscale")}

      <div class="svc">
        <div>
          <b>Dynamic DNS</b>
          <p class="muted">Gives your home internet connection a name like <span class="mono">myserver.duckdns.org</span> that follows your IP when it changes. Use it as the address for players with Internet access turned on.</p>
        </div>
      </div>
      <label class="field">
        <span>Provider</span>
        <select bind:value={ddForm.provider} disabled={ddBusy}>
          <option value="">Off</option>
          {#each dd?.providers ?? [] as p}<option value={p.id}>{p.name}</option>{/each}
        </select>
      </label>
      {#if ddProvider}
        <p class="muted small">{ddProvider.help}</p>
        {#each ddProvider.fields ?? [] as f}
          <label class="field">
            <span>{f.label}</span>
            {#if f.secret}
              <input type="password" autocomplete="off" bind:value={ddForm[f.key]} placeholder={dd?.status.provider === ddForm.provider && dd?.status.hasToken ? "Saved (leave empty to keep)" : (f.placeholder ?? "")} />
            {:else}
              <input type="text" bind:value={ddForm[f.key]} placeholder={f.placeholder ?? ""} />
            {/if}
          </label>
        {/each}
      {/if}
      <div class="row-gap">
        {#if ddForm.provider}<button class="btn" disabled={ddBusy} onclick={() => ddnsAction("save")}>{ddBusy ? "Saving..." : "Save"}</button>{/if}
        {#if dd && dd.status.provider && dd.status.provider === ddForm.provider}<button class="btn small" disabled={ddBusy} onclick={() => ddnsAction("update")}>Update now</button>{/if}
        {#if dd?.status.provider && !ddForm.provider}<button class="btn" disabled={ddBusy} onclick={() => ddnsAction("off")}>Turn off</button>{/if}
      </div>
      {#if dd && dd.status.provider && dd.status.provider === ddForm.provider}
        {#if dd.status.state === "ok" && dd.status.address}
          <div class="share">
            <span class="field-label">Your address</span>
            <span class="mono addr">{dd.status.address}</span>
            <span class="mono small muted">Points to {dd.status.ip}{dd.status.updated ? ` · updated ${new Date(dd.status.updated).toLocaleString()}` : ""}</span>
          </div>
          {#if dd.status.message}<p class="muted small">{dd.status.message}</p>{/if}
        {:else if dd.status.state === "working"}
          <p class="muted small mono">Updating...</p>
        {/if}
        {#if dd.status.error}<div class="error-box">{dd.status.error}</div>{/if}
      {/if}
      {@render note("ddns")}
    </section>

    <section class="panel section">
      <h2>Backup copies</h2>
      <p class="muted small">After every backup, BlockHost copies it to a USB drive plugged into this server or to a shared folder on one of your PCs, so a broken disk does not take your worlds with it.</p>
      <label class="field">
        <span>Copy backups to</span>
        <select bind:value={offForm.kind} disabled={readOnly || offBusy}>
          <option value="off">Nowhere (keep them on this server only)</option>
          <option value="usb">A USB drive on this server</option>
          <option value="share">A shared folder on a PC</option>
        </select>
      </label>
      {#if offForm.kind === "usb"}
        <label class="field">
          <span>USB drive</span>
          <select bind:value={offForm.device} disabled={readOnly || offBusy}>
            <option value="">Choose a drive</option>
            {#each off?.drives ?? [] as d}<option value={d.uuid}>{d.label || d.model || d.name} · {bytes(d.size)} · {d.fstype}</option>{/each}
            {#if offForm.device && !off?.drives.some((d) => d.uuid === offForm.device)}<option value={offForm.device}>Saved drive (not plugged in)</option>{/if}
          </select>
        </label>
        <div class="row-gap"><button class="btn small" disabled={offBusy} onclick={loadOffsite}>Refresh list</button></div>
        <p class="muted small">Leave the drive plugged in. It is only opened while a copy is made. Drives formatted as exFAT, FAT32, NTFS or ext4 work.</p>
      {:else if offForm.kind === "share"}
        <label class="field">
          <span>Shared folder</span>
          <input type="text" bind:value={offForm.share} placeholder={"\\\\DESKTOP-PC\\Backups"} disabled={readOnly || offBusy} />
        </label>
        <label class="field">
          <span>User name on that PC</span>
          <input type="text" bind:value={offForm.username} autocomplete="off" disabled={readOnly || offBusy} />
        </label>
        <label class="field">
          <span>Password</span>
          <input type="password" bind:value={offForm.password} autocomplete="off" placeholder={off?.status.kind === "share" && off.status.hasPassword ? "Saved (leave empty to keep)" : ""} disabled={readOnly || offBusy} />
        </label>
        <p class="muted small">On Windows: right-click a folder, choose Properties, then Sharing, then Share, and add your account. Use your Windows user name and password (for a Microsoft account, its email and password).</p>
      {/if}
      {#if offForm.kind !== "off"}
        <label class="field">
          <span>Keep there</span>
          <select bind:value={offForm.keep} disabled={readOnly || offBusy}>
            <option value={0}>All copies</option>
            {#each [3, 5, 7, 10, 14, 30] as n}<option value={n}>Newest {n} per server</option>{/each}
          </select>
        </label>
      {/if}
      <div class="row-gap">
        <button class="btn" disabled={readOnly || offBusy} onclick={offsiteSave}>{offBusy ? "Checking..." : offForm.kind === "off" ? "Save" : "Save and test"}</button>
      </div>
      {#if off && off.status.kind !== "off" && off.status.kind === offForm.kind}
        {#if off.status.lastCopy}<p class="muted small mono">Last copy: {off.status.lastFile} · {new Date(off.status.lastCopy).toLocaleString()}</p>{/if}
        {#if off.status.lastError}<div class="error-box">Last copy failed{off.status.errorAt ? ` (${new Date(off.status.errorAt).toLocaleString()})` : ""}: {off.status.lastError}</div>{/if}
      {/if}
      {@render note("offsite")}
    </section>

    <section class="panel section">
      <div class="section-title">
        <h2>Updates</h2>
        {#if sys?.rebootRequired}<span class="warn mono">Reboot required</span>{/if}
      </div>
      <div class="svc">
        <div>
          <b>BlockHost {bh?.current ?? ""}</b>
          <p class="muted">
            {#if !bh}Checking for updates...{:else if bh.available && bh.latest}Version <span class="mono">{bh.latest.version}</span> is available{bh.latest.prerelease ? " (test version)" : ""}.{:else if bh.latest}Up to date.{:else}Not checked yet.{/if}
            Minecraft servers keep running during the update.
          </p>
        </div>
      </div>
      {#if bh?.error}<div class="error-box">{bh.error}</div>{/if}
      {#if bh?.setup?.error}
        <div class="error-box">A system setup step failed and will be retried in 30 minutes. {bh.setup.error}</div>
      {:else if bh?.setup?.pending?.length}
        <p class="muted small">Finishing system setup ({bh.setup.pending.length} left): {bh.setup.running || bh.setup.pending[0]}...</p>
      {/if}
      <div class="row-gap">
        {#if bh?.available && bh.latest}
          <button class="btn primary" disabled={readOnly || bhBusy || !!bhJob || !bh.canApply} onclick={() => updateAction("apply")}>Update to {bh.latest.version}</button>
        {/if}
        <button class="btn small" disabled={bhBusy} onclick={() => updateAction("check")}>Check now</button>
        {#if bh?.latest}<a class="btn small" href={bh.latest.url} target="_blank" rel="noopener noreferrer">Release notes</a>{/if}
      </div>
      {#if bh && !bh.canApply}<p class="muted small">Updating BlockHost from here works on BlockHost OS.</p>{/if}
      <div class="svc">
        <div>
          <b>Test versions</b>
          <p class="muted">Also offer pre-release versions. They get new features first but may have bugs.</p>
        </div>
        <Toggle checked={!!bh?.beta} disabled={readOnly || bhBusy} label="Test versions" onchange={(v) => updateAction(v ? "beta-on" : "beta-off")} />
      </div>
      {@render note("blockhost")}
      {#if bhJob}<JobLog jobId={bhJob} ondone={() => say("blockhost", true, "Update finished. Reload this page in a few seconds to use the new version.")} />{/if}
      <b>Debian packages</b>
      <p class="muted small">Installs the latest Debian security and bug-fix updates. Minecraft servers keep running.</p>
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

{#if wifiPrompt}
  <Modal title={wifiPrompt.hidden ? "Hidden network" : `Connect to ${wifiPrompt.ssid}`} onclose={() => !wifiBusy && (wifiPrompt = null)}>
    {#if wifiPrompt.hidden}
      <label class="field"><span>Network name</span><input type="text" bind:value={wifiPrompt.ssid} /></label>
    {/if}
    <label class="field"
      ><span>Password</span><input
        type="password"
        bind:value={wifiPrompt.password}
        disabled={wifiBusy}
        onkeydown={(e) => e.key === "Enter" && wifiPrompt && connectWifi(wifiPrompt.ssid, wifiPrompt.password, wifiPrompt.hidden)}
      /></label
    >
    {#if wifiPrompt.hidden}<p class="muted small">Leave the password empty for an open network.</p>{/if}
    {#if msg.wifi && !msg.wifi.ok && msg.wifi.text}<div class="error-box">{msg.wifi.text}</div>{/if}
    {#snippet actions()}
      <button class="btn" disabled={wifiBusy} onclick={() => (wifiPrompt = null)}>Cancel</button>
      <button
        class="btn primary"
        disabled={wifiBusy || !wifiPrompt?.ssid}
        onclick={() => wifiPrompt && connectWifi(wifiPrompt.ssid, wifiPrompt.password, wifiPrompt.hidden)}>{wifiBusy ? "Connecting..." : "Connect"}</button
      >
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
  .wifi-state {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .wifi-state span:nth-child(2) {
    flex: 1;
  }
  .wifi-state i {
    width: 12px;
    height: 12px;
    border: 2px solid var(--muted);
  }
  .wifi-state i.on {
    background: var(--accent);
    border-color: var(--accent);
  }
  .wifi-state i.busy {
    border-color: var(--warn);
  }
  .wifi-list,
  .saved {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 2px solid var(--border);
  }
  .wifi-list li + li,
  .saved li + li {
    border-top: 1px solid var(--border);
  }
  .wifi-list button {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    padding: 10px 12px;
    background: none;
    border: 0;
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .wifi-list button:hover:not(:disabled) {
    background: var(--surface-2);
  }
  .wifi-list .ssid {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sig {
    display: flex;
    align-items: flex-end;
    gap: 2px;
    height: 16px;
  }
  .sig i {
    width: 4px;
    background: var(--border-strong);
  }
  .sig i.on {
    background: var(--accent);
  }
  .saved li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 4px 4px 12px;
  }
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
  .inline.port input {
    max-width: 140px;
  }
  .log {
    margin: 8px 0 0;
    font-size: 11px;
    white-space: pre-wrap;
    word-break: break-word;
    max-height: 180px;
    overflow: auto;
    color: var(--text);
  }
  .small,
  .svc p {
    font-size: 13px;
    margin: 0;
  }
  .share {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 12px;
    border: 2px solid var(--accent);
  }
  .addr {
    font-size: 18px;
    font-weight: 700;
    word-break: break-all;
  }
  .link {
    word-break: break-all;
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
