import { api, type HostStats, type Server } from "./api";

export type Route = { name: "dashboard" } | { name: "new" } | { name: "server"; id: string };

function parseRoute(): Route {
  const h = location.hash.replace(/^#\/?/, "");
  const parts = h.split("/").filter(Boolean);
  if (parts[0] === "new") return { name: "new" };
  if (parts[0] === "servers" && parts[1]) return { name: "server", id: parts[1] };
  return { name: "dashboard" };
}

export const app = $state({
  route: parseRoute(),
  servers: [] as Server[],
  serversLoaded: false,
  stats: null as HostStats | null,
  offline: false,
  theme: (document.documentElement.dataset.theme || "dark") as "dark" | "light",
});

window.addEventListener("hashchange", () => {
  app.route = parseRoute();
  window.scrollTo(0, 0);
});

export function navigate(path: string) {
  location.hash = path;
}

export function toggleTheme() {
  app.theme = app.theme === "dark" ? "light" : "dark";
  document.documentElement.dataset.theme = app.theme;
  localStorage.setItem("blockhost.theme", app.theme);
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
  } catch {
    app.offline = true;
  }
}

let timer: number | undefined;

export function startPolling() {
  if (timer !== undefined) return;
  refresh();
  timer = window.setInterval(refresh, 2000);
}
