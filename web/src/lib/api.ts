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
  createdAt: string;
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

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    let msg = res.statusText;
    try {
      const data = await res.json();
      if (data && typeof data.error === "string") msg = data.error;
    } catch {}
    throw new ApiError(res.status, msg);
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

export const api = {
  servers: () => request<Server[]>("GET", "/api/servers"),
  server: (id: string) => request<Server>("GET", `/api/servers/${id}`),
  create: (req: CreateRequest) => request<Server>("POST", "/api/servers", req),
  action: (id: string, action: "start" | "stop" | "restart" | "kill" | "install") =>
    request<Server>("POST", `/api/servers/${id}/${action}`),
  remove: (id: string) => request<void>("DELETE", `/api/servers/${id}`),
  stats: () => request<HostStats>("GET", "/api/stats"),
  hostHistory: (minutes: number) =>
    request<{ step: number; points: HostPoint[] }>("GET", `/api/stats/history?minutes=${minutes}`),
  serverHistory: (id: string, minutes: number) =>
    request<{ step: number; points: ServerPoint[] }>("GET", `/api/servers/${id}/history?minutes=${minutes}`),
  versions: (type: ServerType) => request<Version[]>("GET", `/api/versions/${type}`),
  system: () => request<{ memTotal: number; hostname: string; version: string }>("GET", "/api/system"),
};

export function consoleURL(id: string): string {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${location.host}/api/servers/${id}/console`;
}
