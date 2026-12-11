use serde::{Deserialize, Serialize};

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct Server {
    pub id: String,
    pub name: String,
    #[serde(rename = "type")]
    pub kind: String,
    pub version: String,
    #[serde(rename = "ramMB")]
    pub ram_mb: i64,
    pub port: i64,
    pub java_major: i64,
    pub state: String,
    pub error: String,
    pub started_at: Option<String>,
    pub cpu: f64,
    pub mem: f64,
    pub players: Option<Vec<String>>,
    pub player_count: i64,
    pub max_players: i64,
    pub tps: Option<f64>,
    pub task: String,
    pub public: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct PublicStatus {
    pub enabled: bool,
    pub state: String,
    pub port: i64,
    #[serde(rename = "localIP")]
    pub local_ip: String,
    #[serde(rename = "externalIP")]
    pub external_ip: String,
    pub hostname: String,
    pub bedrock: i64,
    #[serde(rename = "bedrockOK")]
    pub bedrock_ok: bool,
    pub shared: bool,
    pub error: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct ScreenStatus {
    pub state: String,
    pub log: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct HostStats {
    pub cpu: f64,
    pub cores: i64,
    pub mem_used: f64,
    pub mem_total: f64,
    pub disk_used: f64,
    pub disk_total: f64,
    pub net_rx: f64,
    pub net_tx: f64,
    pub temp: Option<f64>,
    pub uptime: f64,
    pub hostname: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct HostPoint {
    pub ts: i64,
    pub cpu: Option<f64>,
    pub mem_used: f64,
    pub mem_total: f64,
    pub net_rx: Option<f64>,
    pub net_tx: Option<f64>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct ServerPoint {
    pub ts: i64,
    pub cpu: Option<f64>,
    pub mem: Option<f64>,
    pub players: Option<f64>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct History<P> {
    pub points: Vec<P>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Version {
    pub id: String,
    pub stable: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct AuthState {
    pub setup_done: bool,
    pub authenticated: bool,
    pub needs_code: bool,
    pub hostname: String,
    pub timezone: String,
    pub version: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct CrossplayStatus {
    pub available: bool,
    pub enabled: bool,
    pub installed: bool,
    pub port: i64,
    pub reason: String,
    pub needs_restart: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct DdnsField {
    pub key: String,
    pub label: String,
    pub placeholder: String,
    pub secret: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct DdnsProvider {
    pub id: String,
    pub name: String,
    pub help: String,
    pub fields: Option<Vec<DdnsField>>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct DdnsStatus {
    pub provider: String,
    pub domain: String,
    pub username: String,
    pub zone: String,
    pub url: String,
    pub has_token: bool,
    pub address: String,
    pub ip: String,
    pub state: String,
    pub message: String,
    pub error: String,
    pub updated: Option<String>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct DdnsView {
    pub status: DdnsStatus,
    pub providers: Vec<DdnsProvider>,
}

#[derive(Serialize, Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct TaskStep {
    pub kind: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub server: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub command: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub seconds: i64,
}

fn is_zero(v: &i64) -> bool {
    *v == 0
}

#[derive(Serialize, Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct TaskSchedule {
    pub kind: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub time: String,
    pub days: Vec<i32>,
    #[serde(skip_serializing_if = "is_zero")]
    pub every: i64,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct TaskRun {
    pub started: String,
    pub finished: Option<String>,
    pub status: String,
    pub error: String,
    pub log: Vec<String>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct Task {
    pub id: String,
    pub name: String,
    pub enabled: bool,
    pub keep_going: bool,
    pub schedule: TaskSchedule,
    pub steps: Vec<TaskStep>,
    pub last_run: Option<TaskRun>,
    pub next: Option<String>,
    pub running: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct BlockHostRelease {
    pub version: String,
    pub url: String,
    pub prerelease: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct UpdateStatus {
    pub current: String,
    pub latest: Option<BlockHostRelease>,
    pub available: bool,
    pub beta: bool,
    pub can_apply: bool,
    pub checked: Option<String>,
    pub error: String,
    pub setup: Option<SetupStatus>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct SetupStatus {
    pub total: i32,
    pub done: i32,
    pub pending: Vec<String>,
    pub running: String,
    pub error: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct TailscaleStatus {
    pub installed: bool,
    pub enabled: bool,
    pub state: String,
    #[serde(rename = "authURL")]
    pub auth_url: String,
    pub ip: String,
    pub name: String,
    pub account: String,
    pub error: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct Discover {
    pub service: String,
    pub version: String,
    pub hostname: String,
    pub setup_done: bool,
    pub fingerprint: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct FileEntry {
    pub name: String,
    pub dir: bool,
    pub size: i64,
    pub modified: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct FileList {
    pub path: String,
    pub entries: Vec<FileEntry>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Backup {
    pub name: String,
    pub size: i64,
    pub created: String,
}

#[derive(Deserialize, Serialize, Clone, Debug, Default, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Schedule {
    pub enabled: bool,
    pub interval_hours: i64,
    pub keep: i64,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Job {
    pub id: String,
    pub kind: String,
    pub title: String,
    pub status: String,
    pub error: String,
    pub lines: Vec<String>,
    pub next: i64,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Property {
    pub key: String,
    pub value: String,
    pub managed: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Player {
    pub uuid: String,
    pub name: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct Token {
    pub id: String,
    pub kind: String,
    pub name: String,
    pub created: i64,
    pub last_used: i64,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Service {
    pub available: bool,
    pub enabled: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct SystemSettings {
    pub hostname: String,
    pub timezone: String,
    pub root: bool,
    pub systemd: bool,
    pub ssh: Service,
    pub ssh_port: i64,
    pub samba: Service,
    pub samba_user: String,
    pub reboot_required: bool,
    pub fingerprint: String,
    pub version: String,
    pub data_dir: String,
    pub display: String,
    pub screen: ScreenStatus,
    pub browser: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct SystemInfo {
    pub mem_total: f64,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct NetInterface {
    pub name: String,
    pub kind: String,
    pub addresses: Vec<String>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct NetworkStatus {
    pub online: bool,
    pub wifi: bool,
    pub interfaces: Vec<NetInterface>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct WifiStatus {
    pub available: bool,
    pub state: String,
    pub ssid: String,
    pub signal: i64,
    pub addresses: Vec<String>,
    pub saved: Vec<String>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct WifiNetwork {
    pub ssid: String,
    pub signal: i64,
    pub security: String,
    pub saved: bool,
    pub connected: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Paired {
    pub token: String,
    pub id: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct SetupResult {
    pub warnings: Vec<String>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Prefs {
    pub theme: String,
}
