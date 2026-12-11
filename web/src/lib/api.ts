export type ServerType = "vanilla" | "paper" | "fabric";

export type ServerState =
  | "installing"
  | "install_failed"
  | "stopped"
  | "starting"
  | "running"
  | "stopping"
  | "crashed";

export interface Server {
  id: string;
  name: string;
  type: ServerType;
  version: string;
  ramMB: number;
  port: number;
  javaMajor: number;
  state: ServerState;
  error?: string;
  startedAt?: string;
  cpu: number;
  mem: number;
  players: string[];
  playerCount: number;
  maxPlayers: number;
  tps: number | null;
  task?: string;
  createdAt: string;
  public: boolean;
}

export interface Plugin {
  file: string;
  size: number;
  enabled: boolean;
  projectId?: string;
  slug?: string;
  title?: string;
  icon?: string;
  version?: string;
  latest?: string;
  managed?: boolean;
}

export interface PluginList {
  available: boolean;
  kind: "plugin" | "mod";
  dir: string;
  reason?: string;
  items: Plugin[];
  lookupError?: string;
  minecraft: string;
}

export interface PluginHit {
  project_id: string;
  slug: string;
  title: string;
  description: string;
  author: string;
  icon_url: string;
  downloads: number;
  installed: boolean;
}

export interface CrossplayStatus {
  available: boolean;
  enabled: boolean;
  installed: boolean;
  port: number;
  reason?: string;
  needsRestart: boolean;
}

export interface PublicStatus {
  hostname?: string;
  bedrock?: number;
  bedrockOK?: boolean;
  enabled: boolean;
  state: "off" | "working" | "open" | "failed";
  port: number;
  localIP: string;
  externalIP: string;
  shared: boolean;
  error?: string;
  checked?: string;
}

export interface HostStats {
  cpu: number;
  cores: number;
  cpuModel: string;
  memUsed: number;
  memTotal: number;
  diskUsed: number;
  diskTotal: number;
  netRx: number;
  netTx: number;
  temp: number | null;
  uptime: number;
  hostname: string;
  os: string;
  kernel: string;
}

export interface HostPoint {
  ts: number;
  cpu: number;
  memUsed: number;
  memTotal: number;
  netRx: number;
  netTx: number;
  temp: number | null;
}

export interface ServerPoint {
  ts: number;
  cpu: number;
  mem: number;
  players: number;
  tps: number | null;
}

export interface Version {
  id: string;
  stable: boolean;
}

export interface CreateRequest {
  name: string;
  type: ServerType;
  version: string;
  ramMB: number;
  port: number;
  eula: boolean;
}

export interface AuthState {
  setupDone: boolean;
  authenticated: boolean;
  needsCode: boolean;
  hostname: string;
  timezone: string;
  version: string;
}

export interface FileEntry {
  name: string;
  dir: boolean;
  size: number;
  modified: string;
  link?: boolean;
}

export interface Backup {
  name: string;
  size: number;
  created: string;
}

export interface Schedule {
  enabled: boolean;
  intervalHours: number;
  keep: number;
}

export interface Job {
  id: string;
  kind: string;
  target?: string;
  title: string;
  status: "running" | "done" | "failed";
  error?: string;
  lines: string[];
  next: number;
  started: string;
  finished?: string;
}

export interface Property {
  key: string;
  value: string;
  managed: boolean;
}

export interface Player {
  uuid: string;
  name: string;
  level?: number;
}

export interface Token {
  id: string;
  kind: string;
  name: string;
  created: number;
  lastUsed: number;
}

export interface Service {
  available: boolean;
  enabled: boolean;
}

export interface OffsiteStatus {
  kind: "off" | "usb" | "share";
  device?: string;
  share?: string;
  username?: string;
  hasPassword: boolean;
  keep: number;
  busy: boolean;
  lastCopy?: string;
  lastFile?: string;
  lastError?: string;
  errorAt?: string;
}

export interface OffsiteDrive {
  uuid: string;
  label: string;
  size: number;
  fstype: string;
  model: string;
  name: string;
}

export interface OffsiteView {
  status: OffsiteStatus;
  drives: OffsiteDrive[];
}

export interface DDNSField {
  key: "domain" | "username" | "token" | "zone" | "url";
  label: string;
  placeholder?: string;
  secret?: boolean;
}

export interface DDNSProvider {
  id: string;
  name: string;
  help: string;
  fields: DDNSField[] | null;
}

export interface DDNSStatus {
  provider: string;
  domain?: string;
  username?: string;
  zone?: string;
  url?: string;
  hasToken: boolean;
  address?: string;
  ip?: string;
  state: "off" | "working" | "ok" | "failed";
  message?: string;
  error?: string;
  updated?: string;
  checked?: string;
}

export interface DDNSView {
  status: DDNSStatus;
  providers: DDNSProvider[];
}

export interface TaskStep {
  kind: "command" | "shell" | "wait" | "start" | "stop" | "restart" | "backup";
  server?: string;
  command?: string;
  seconds?: number;
}

export interface TaskSchedule {
  kind: "daily" | "interval" | "manual";
  time?: string;
  days?: number[];
  every?: number;
}

export interface TaskInput {
  name: string;
  enabled: boolean;
  keepGoing: boolean;
  schedule: TaskSchedule;
  steps: TaskStep[];
}

export interface TaskRun {
  started: string;
  finished?: string;
  status: "running" | "done" | "failed" | "stopped";
  error?: string;
  trigger: string;
  log: string[];
}

export interface Task extends TaskInput {
  id: string;
  created: string;
  lastRun?: TaskRun;
  next?: string;
  running: boolean;
}

export interface BlockHostRelease {
  version: string;
  tag: string;
  notes: string;
  url: string;
  published: string;
  prerelease: boolean;
}

export interface UpdateStatus {
  current: string;
  latest?: BlockHostRelease;
  available: boolean;
  beta: boolean;
  canApply: boolean;
  checked?: string;
  error?: string;
  setup?: SetupStatus;
}

export interface SetupStatus {
  total: number;
  done: number;
  pending?: string[];
  running?: string;
  error?: string;
}

export interface TailscaleStatus {
  installed: boolean;
  enabled: boolean;
  state: "off" | "starting" | "login" | "running" | "stopped";
  authURL?: string;
  ip?: string;
  name?: string;
  account?: string;
  error?: string;
}

export interface SystemSettings {
  hostname: string;
  timezone: string;
  root: boolean;
  systemd: boolean;
  ssh: Service;
  sshPort: number;
  samba: Service;
  sambaUser: string;
  rebootRequired: boolean;
  fingerprint: string;
  version: string;
  dataDir: string;
  display: "screen" | "headless";
  screen: { state: string; log: string };
  serverMode: "systemd" | "process";
  browser: boolean;
}

export interface WifiNetwork {
  ssid: string;
  signal: number;
  security: "open" | "wpa" | "sae" | "wep" | "enterprise";
  saved: boolean;
  connected: boolean;
}

export interface WifiStatus {
  available: boolean;
  interface: string;
  state: "off" | "disconnected" | "connecting" | "connected";
  ssid: string;
  signal: number;
  addresses: string[];
  saved: string[];
}

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

let onUnauthorized: () => void = () => {};

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    let msg = res.statusText;
    try {
      const data = await res.json();
      if (data && typeof data.error === "string") msg = data.error;
    } catch {}
    if (res.status === 401 && !path.startsWith("/api/auth/")) onUnauthorized();
    throw new ApiError(res.status, msg);
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

const enc = encodeURIComponent;
const sv = (id: string) => `/api/servers/${id}`;

export const api = {
  authState: () => request<AuthState>("GET", "/api/auth/state"),
  setup: (body: { password: string; hostname: string; timezone: string; code: string }) =>
    request<{ warnings: string[] }>("POST", "/api/setup", body),
  setupTimezones: () => request<string[]>("GET", "/api/setup/timezones"),
  login: (password: string) => request<void>("POST", "/api/auth/login", { password }),
  logout: () => request<void>("POST", "/api/auth/logout"),
  changePassword: (current: string, next: string) => request<void>("PUT", "/api/auth/password", { current, new: next }),
  tokens: () => request<Token[]>("GET", "/api/tokens"),
  revokeToken: (id: string) => request<void>("DELETE", `/api/tokens/${enc(id)}`),
  prefs: () => request<{ theme: "dark" | "light" }>("GET", "/api/prefs"),
  setPrefs: (p: { theme: "dark" | "light" }) => request<void>("PUT", "/api/prefs", p),

  servers: () => request<Server[]>("GET", "/api/servers"),
  server: (id: string) => request<Server>("GET", sv(id)),
  create: (req: CreateRequest) => request<Server>("POST", "/api/servers", req),
  update: (id: string, req: { name?: string; ramMB?: number; port?: number }) => request<Server>("PATCH", sv(id), req),
  action: (id: string, action: "start" | "stop" | "restart" | "kill" | "install") =>
    request<Server>("POST", `${sv(id)}/${action}`),
  remove: (id: string, deleteBackups: boolean) =>
    request<void>("DELETE", `${sv(id)}?backups=${deleteBackups ? "delete" : "keep"}`),
  stats: () => request<HostStats>("GET", "/api/stats"),
  hostHistory: (minutes: number) =>
    request<{ step: number; points: HostPoint[] }>("GET", `/api/stats/history?minutes=${minutes}`),
  serverHistory: (id: string, minutes: number) =>
    request<{ step: number; points: ServerPoint[] }>("GET", `${sv(id)}/history?minutes=${minutes}`),
  versions: (type: ServerType) => request<Version[]>("GET", `/api/versions/${type}`),
  system: () => request<{ memTotal: number; hostname: string; version: string }>("GET", "/api/system"),

  properties: (id: string) => request<Property[]>("GET", `${sv(id)}/properties`),
  setProperties: (id: string, values: Record<string, string>) => request<Property[]>("PUT", `${sv(id)}/properties`, values),
  players: (id: string, list: "whitelist" | "ops") => request<Player[]>("GET", `${sv(id)}/players/${list}`),
  addPlayer: (id: string, list: "whitelist" | "ops", name: string) =>
    request<Player[]>("POST", `${sv(id)}/players/${list}`, { name }),
  removePlayer: (id: string, list: "whitelist" | "ops", name: string) =>
    request<Player[]>("DELETE", `${sv(id)}/players/${list}/${enc(name)}`),
  pregen: (id: string, radius: number) => request<Job>("POST", `${sv(id)}/pregen`, { radius }),
  cancelPregen: (id: string) => request<void>("DELETE", `${sv(id)}/pregen`),
  serverJobs: (id: string) => request<Job[]>("GET", `${sv(id)}/jobs`),
  job: (jid: string, from: number) => request<Job>("GET", `/api/jobs/${enc(jid)}?from=${from}`),

  files: (id: string, path: string) => request<{ path: string; entries: FileEntry[] }>("GET", `${sv(id)}/files?path=${enc(path)}`),
  readFile: (id: string, path: string) => request<{ content: string }>("GET", `${sv(id)}/files/content?path=${enc(path)}`),
  writeFile: (id: string, path: string, content: string) =>
    request<void>("PUT", `${sv(id)}/files/content?path=${enc(path)}`, { content }),
  mkdir: (id: string, path: string) => request<void>("POST", `${sv(id)}/files/mkdir`, { path }),
  rename: (id: string, from: string, to: string) => request<void>("POST", `${sv(id)}/files/rename`, { from, to }),
  deleteFiles: (id: string, paths: string[]) => request<void>("POST", `${sv(id)}/files/delete`, { paths }),
  extract: (id: string, path: string) => request<Job>("POST", `${sv(id)}/files/extract`, { path }),
  downloadURL: (id: string, path: string) => `${sv(id)}/files/download?path=${enc(path)}`,

  backups: (id: string) => request<Backup[]>("GET", `${sv(id)}/backups`),
  backup: (id: string) => request<Job>("POST", `${sv(id)}/backups`),
  schedule: (id: string) => request<Schedule>("GET", `${sv(id)}/backups/schedule`),
  setSchedule: (id: string, s: Schedule) => request<Schedule>("PUT", `${sv(id)}/backups/schedule`, s),
  restore: (id: string, name: string) => request<Job>("POST", `${sv(id)}/backups/${enc(name)}/restore`),
  deleteBackup: (id: string, name: string) => request<void>("DELETE", `${sv(id)}/backups/${enc(name)}`),
  backupURL: (id: string, name: string) => `${sv(id)}/backups/${enc(name)}`,

  plugins: (id: string) => request<PluginList>("GET", `/api/servers/${enc(id)}/plugins`),
  searchPlugins: (id: string, q: string, offset = 0) =>
    request<{ hits: PluginHit[]; total_hits: number }>("GET", `/api/servers/${enc(id)}/plugins/search?q=${encodeURIComponent(q)}&offset=${offset}`),
  installPlugin: (id: string, project: string) => request<Job>("POST", `/api/servers/${enc(id)}/plugins`, { project }),
  updatePlugins: (id: string, files: string[] = []) => request<Job>("POST", `/api/servers/${enc(id)}/plugins/update`, { files }),
  setPlugin: (id: string, file: string, enabled: boolean) => request<void>("PUT", `/api/servers/${enc(id)}/plugins/${enc(file)}`, { enabled }),
  removePlugin: (id: string, file: string) => request<void>("DELETE", `/api/servers/${enc(id)}/plugins/${enc(file)}`),
  crossplay: (id: string) => request<CrossplayStatus>("GET", `/api/servers/${enc(id)}/crossplay`),
  setCrossplay: (id: string, enabled: boolean) => request<Job>("PUT", `/api/servers/${enc(id)}/crossplay`, { enabled }),
  publicStatus: (id: string) => request<PublicStatus>("GET", `/api/servers/${enc(id)}/public`),
  setPublic: (id: string, enabled: boolean) => request<PublicStatus>("PUT", `/api/servers/${enc(id)}/public`, { enabled }),
  checkPublic: (id: string) => request<PublicStatus>("POST", `/api/servers/${enc(id)}/public/check`),
  systemSettings: () => request<SystemSettings>("GET", "/api/system/settings"),
  timezones: () => request<string[]>("GET", "/api/system/timezones"),
  setHostname: (hostname: string) => request<SystemSettings>("PUT", "/api/system/hostname", { hostname }),
  setTimezone: (timezone: string) => request<SystemSettings>("PUT", "/api/system/timezone", { timezone }),
  offsite: () => request<OffsiteView>("GET", "/api/system/offsite"),
  setOffsite: (c: { kind: string; device?: string; share?: string; username?: string; password?: string; keep: number }) => request<OffsiteView>("PUT", "/api/system/offsite", c),
  testOffsite: () => request<{ free: number; total: number; where: string }>("POST", "/api/system/offsite/test"),
  ddns: () => request<DDNSView>("GET", "/api/system/ddns"),
  setDDNS: (c: { provider: string; domain?: string; username?: string; token?: string; zone?: string; url?: string }) => request<DDNSView>("PUT", "/api/system/ddns", c),
  updateDDNS: () => request<DDNSView>("POST", "/api/system/ddns/update"),
  tasks: () => request<Task[]>("GET", "/api/tasks"),
  task: (id: string) => request<Task>("GET", `/api/tasks/${enc(id)}`),
  createTask: (t: TaskInput) => request<Task>("POST", "/api/tasks", t),
  updateTask: (id: string, t: TaskInput) => request<Task>("PUT", `/api/tasks/${enc(id)}`, t),
  deleteTask: (id: string) => request<void>("DELETE", `/api/tasks/${enc(id)}`),
  runTask: (id: string) => request<Task>("POST", `/api/tasks/${enc(id)}/run`),
  stopTask: (id: string) => request<Task>("POST", `/api/tasks/${enc(id)}/stop`),
  blockhostUpdate: () => request<UpdateStatus>("GET", "/api/system/blockhost-update"),
  blockhostCheck: () => request<UpdateStatus>("POST", "/api/system/blockhost-update/check"),
  blockhostBeta: (enabled: boolean) => request<UpdateStatus>("PUT", "/api/system/blockhost-update/beta", { enabled }),
  blockhostApply: () => request<Job>("POST", "/api/system/blockhost-update/apply"),
  tailscale: () => request<TailscaleStatus>("GET", "/api/system/tailscale"),
  setTailscale: (enabled: boolean) => request<TailscaleStatus>("PUT", "/api/system/tailscale", { enabled }),
  tailscaleLogout: () => request<TailscaleStatus>("POST", "/api/system/tailscale/logout"),
  setSSH: (enabled: boolean, port: number) => request<SystemSettings>("PUT", "/api/system/ssh", { enabled, port }),
  setSamba: (enabled: boolean, password: string) => request<SystemSettings>("PUT", "/api/system/samba", { enabled, password }),
  setDisplay: (mode: "screen" | "headless") => request<SystemSettings>("PUT", "/api/system/display", { mode }),
  setBrowser: (enabled: boolean) => request<SystemSettings>("PUT", "/api/system/browser", { enabled }),
  wifi: () => request<WifiStatus>("GET", "/api/network/wifi"),
  wifiScan: () => request<WifiNetwork[]>("POST", "/api/network/wifi/scan"),
  wifiConnect: (ssid: string, password: string, hidden: boolean) =>
    request<WifiStatus>("POST", "/api/network/wifi/connect", { ssid, password, hidden }),
  wifiForget: (ssid: string) => request<WifiStatus>("POST", "/api/network/wifi/forget", { ssid }),
  systemUpdate: () => request<Job>("POST", "/api/system/update"),
  power: (action: "reboot" | "shutdown") => request<void>("POST", `/api/system/${action}`),
};

const CHUNK = 8 * 1024 * 1024;

export async function uploadFile(
  id: string,
  path: string,
  file: File,
  onProgress: (sent: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  let offset = 0;
  const total = file.size;
  do {
    const chunk = file.slice(offset, Math.min(offset + CHUNK, total));
    const res = await fetch(`${sv(id)}/files/upload?path=${enc(path)}&offset=${offset}&total=${total}`, {
      method: "PUT",
      credentials: "same-origin",
      body: chunk,
      signal,
    });
    const data = await res.json().catch(() => ({}));
    if (res.status === 409 && typeof data.expected === "number") {
      offset = data.expected;
      continue;
    }
    if (!res.ok) {
      if (res.status === 401) onUnauthorized();
      throw new ApiError(res.status, data.error || res.statusText);
    }
    offset = data.received;
    onProgress(offset);
  } while (offset < total);
}

export function wsURL(path: string): string {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${location.host}${path}`;
}

export function consoleURL(id: string): string {
  return wsURL(`/api/servers/${id}/console`);
}
