import { api, setUnauthorizedHandler, type AuthState, type HostStats, type Server } from "./api";

export type ServerTab = "console" | "files" | "backups" | "plugins" | "settings";

export type Route =
  | { name: "dashboard" }
  | { name: "new" }
  | { name: "terminal" }
  | { name: "tasks" }
  | { name: "settings" }
  | { name: "server"; id: string; tab: ServerTab };

const tabs: ServerTab[] = ["console", "files", "backups", "plugins", "settings"];

function parseRoute(): Route {
  const h = location.hash.replace(/^#\/?/, "");
  const parts = h.split("/").filter(Boolean);
  if (parts[0] === "new") return { name: "new" };
  if (parts[0] === "terminal") return { name: "terminal" };
  if (parts[0] === "tasks") return { name: "tasks" };
  if (parts[0] === "settings") return { name: "settings" };
  if (parts[0] === "servers" && parts[1]) {
    const tab = tabs.includes(parts[2] as ServerTab) ? (parts[2] as ServerTab) : "console";
    return { name: "server", id: parts[1], tab };
  }
  return { name: "dashboard" };
}

export const app = $state({
  route: parseRoute(),
  auth: null as AuthState | null,
  servers: [] as Server[],
  serversLoaded: false,
  stats: null as HostStats | null,
  offline: false,
  theme: (document.documentElement.dataset.theme || "dark") as "dark" | "light",
});

window.addEventListener("hashchange", () => {
  const prev = app.route;
  app.route = parseRoute();
  if (!(prev.name === "server" && app.route.name === "server" && prev.id === app.route.id)) window.scrollTo(0, 0);
});

export function navigate(path: string) {
  location.hash = path;
}

function applyTheme(t: "dark" | "light") {
  app.theme = t;
  document.documentElement.dataset.theme = t;
  localStorage.setItem("blockhost.theme", t);
}

export function toggleTheme() {
  applyTheme(app.theme === "dark" ? "light" : "dark");
  if (app.auth?.authenticated) api.setPrefs({ theme: app.theme }).catch(() => {});
}

export function upsertServer(s: Server) {
  const i = app.servers.findIndex((x) => x.id === s.id);
  if (i >= 0) app.servers[i] = s;
  else app.servers.push(s);
}

export function removeServer(id: string) {
  app.servers = app.servers.filter((s) => s.id !== id);
}

async function refresh() {
  try {
    const [servers, stats] = await Promise.all([api.servers(), api.stats()]);
    app.servers = servers;
    app.stats = stats;
    app.serversLoaded = true;
    app.offline = false;
  } catch (e) {
    if ((e as { status?: number }).status === undefined) app.offline = true;
  }
}

let timer: number | undefined;

function startPolling() {
  if (timer !== undefined) return;
  refresh();
  timer = window.setInterval(() => {
    if (document.visibilityState === "visible") refresh();
  }, 5000);
}

function stopPolling() {
  window.clearInterval(timer);
  timer = undefined;
}

export async function loadAuth() {
  try {
    app.auth = await api.authState();
    app.offline = false;
  } catch {
    app.offline = true;
    window.setTimeout(loadAuth, 3000);
    return;
  }
  if (app.auth.authenticated) await enter();
}

export async function enter() {
  if (app.auth) {
    app.auth.authenticated = true;
    app.auth.setupDone = true;
  }
  try {
    const p = await api.prefs();
    applyTheme(p.theme);
  } catch {}
  startPolling();
}

export async function logout() {
  try {
    await api.logout();
  } catch {}
  signedOut();
}

function signedOut() {
  stopPolling();
  app.servers = [];
  app.serversLoaded = false;
  app.stats = null;
  if (app.auth) app.auth.authenticated = false;
}

setUnauthorizedHandler(signedOut);
