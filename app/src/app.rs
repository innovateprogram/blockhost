use std::collections::{HashMap, HashSet};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use serde_json::{Value, json};
use slint::{ComponentHandle, Model, ModelRc, SharedString, VecModel, Weak};
use tokio::runtime::Handle;
use tokio::sync::mpsc::UnboundedSender;
use tokio::task::AbortHandle;

use crate::api::{ApiError, Client, Res, enc};
use crate::chart::{self, Chart, Fmt};
use crate::model::*;
use crate::store::{Saved, Store};
use crate::term::Term;
use crate::view;
use crate::*;

pub const LOCAL_KEY: &str = "local";
const IDLE_AFTER: Duration = Duration::from_secs(600);

pub enum ConsoleMsg {
    Backlog(Vec<String>),
    Line(String),
}

#[derive(Default)]
pub struct St {
    pub app_release: Option<crate::selfupdate::AppRelease>,
    pub app_beta: bool,
    pub app_checking: bool,
    pub tasks: Vec<Task>,
    pub task_logs: HashSet<String>,
    pub task_log_text: HashMap<String, String>,
    pub task_edit: crate::tasks::TaskEdit,
    pub ddns: crate::ddns::DdnsForm,
    pub plugins: crate::plugins::PluginState,
    pub offsite: crate::offsite::OffsiteForm,
    pub client: Option<Client>,
    pub key: String,
    pub name: String,
    pub token_id: String,
    pub setup_done: bool,
    pub servers: Vec<Server>,
    pub loaded: bool,
    pub stats: Option<HostStats>,
    pub busy: HashSet<String>,
    pub page: String,
    pub tab: String,
    pub sid: String,
    pub pending: String,
    pub range: i64,
    pub mem_total: i64,
    pub versions: Vec<Version>,
    pub shown_versions: Vec<String>,
    pub versions_seq: u64,
    pub files_path: String,
    pub files: Vec<FileEntry>,
    pub selected: HashSet<String>,
    pub uploads: Vec<(String, u64, u64, String, bool)>,
    pub editor_path: String,
    pub editor_text: String,
    pub editor_orig: String,
    pub modal_target: Vec<String>,
    pub sched: Schedule,
    pub saved_sched: Schedule,
    pub backup_target: String,
    pub props: Vec<Property>,
    pub values: HashMap<String, String>,
    pub original: HashMap<String, String>,
    pub sys: Option<SystemSettings>,
    pub timezones: Vec<String>,
    pub tokens: Vec<Token>,
    pub revoke: String,
    pub power: String,
    pub pending_pin: Option<(String, String, String, bool)>,
    pub found: Vec<crate::discovery::Found>,
    pub prev_states: HashMap<String, String>,
    pub wifi_nets: Vec<WifiNetwork>,
    pub last_activity: Option<Instant>,
    pub toast_seq: u64,
    pub via: String,
    pub goal: String,
    pub entered: bool,
    pub last_beat: Option<std::time::SystemTime>,
}

pub struct Ctl {
    pub rt: Handle,
    pub weak: Weak<AppWindow>,
    pub kiosk: bool,
    pub direct: Option<String>,
    pub st: Mutex<St>,
    pub store: Mutex<Store>,
    pub charts: Mutex<HashMap<String, Chart>>,
    pub epoch: AtomicU64,
    pub page_tasks: Mutex<Vec<AbortHandle>>,
    pub conn_tasks: Mutex<Vec<AbortHandle>>,
    pub idle: AtomicBool,
    pub console_in: Mutex<Vec<ConsoleMsg>>,
    pub console_tx: Mutex<Option<UnboundedSender<String>>>,
    pub term: Mutex<Term>,
    pub term_dirty: AtomicBool,
    pub term_tx: Mutex<Option<UnboundedSender<Vec<u8>>>>,
    pub upload_tx: Mutex<Option<UnboundedSender<(String, String, std::path::PathBuf)>>>,
    pub task_wake: Arc<tokio::sync::Notify>,
    pub kick: Arc<tokio::sync::Notify>,
    pub routing: AtomicBool,
    pub system_dark: AtomicBool,
}

pub type C = Arc<Ctl>;


pub fn msg(ok: bool, text: impl Into<SharedString>) -> Msg {
    Msg { ok, text: text.into() }
}

pub fn strings(v: Vec<String>) -> ModelRc<SharedString> {
    ModelRc::new(VecModel::from(v.into_iter().map(SharedString::from).collect::<Vec<_>>()))
}

pub fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

impl Ctl {
    pub fn ui(&self, f: impl FnOnce(&AppWindow) + Send + 'static) {
        let _ = self.weak.upgrade_in_event_loop(move |ui| f(&ui));
    }

    pub fn spawn<F>(&self, f: F) -> AbortHandle
    where
        F: std::future::Future<Output = ()> + Send + 'static,
    {
        self.rt.spawn(f).abort_handle()
    }

    pub fn page_spawn<F>(&self, f: F)
    where
        F: std::future::Future<Output = ()> + Send + 'static,
    {
        let h = self.spawn(f);
        self.page_tasks.lock().unwrap().push(h);
    }

    pub fn conn_spawn<F>(&self, f: F)
    where
        F: std::future::Future<Output = ()> + Send + 'static,
    {
        let h = self.spawn(f);
        self.conn_tasks.lock().unwrap().push(h);
    }

    pub fn stop_page(&self) {
        for h in self.page_tasks.lock().unwrap().drain(..) {
            h.abort();
        }
        *self.console_tx.lock().unwrap() = None;
        *self.term_tx.lock().unwrap() = None;
    }

    pub fn stop_conn(&self) {
        self.stop_page();
        for h in self.conn_tasks.lock().unwrap().drain(..) {
            h.abort();
        }
        self.epoch.fetch_add(1, Ordering::SeqCst);
        let mut st = self.st.lock().unwrap();
        st.entered = false;
        st.last_beat = None;
    }

    pub fn client(&self) -> Option<Client> {
        self.st.lock().unwrap().client.clone()
    }

    pub fn sid(&self) -> String {
        self.st.lock().unwrap().sid.clone()
    }

    pub fn sv_path(&self) -> String {
        format!("/api/servers/{}", self.sid())
    }

    pub fn fail(self: &C, e: &ApiError) {
        if e.status == Some(401) {
            self.signed_out();
        } else if e.offline() {
            self.ui(|ui| ui.global::<Shell>().set_offline(true));
            self.reroute();
        }
    }

    pub fn toast(self: &C, text: String) {
        let seq = {
            let mut st = self.st.lock().unwrap();
            st.toast_seq += 1;
            st.toast_seq
        };
        self.ui(move |ui| ui.global::<Shell>().set_toast(text.into()));
        let c = self.clone();
        self.spawn(async move {
            tokio::time::sleep(Duration::from_secs(6)).await;
            if c.st.lock().unwrap().toast_seq == seq {
                c.ui(|ui| ui.global::<Shell>().set_toast(SharedString::new()));
            }
        });
    }

    pub fn start(self: &C) {
        self.app_update_check();
        if self.kiosk || self.direct.is_some() {
            let url = self.direct.clone().unwrap_or_else(|| "http://127.0.0.1".into());
            let key = if self.kiosk { LOCAL_KEY.to_string() } else { url.clone() };
            let token = self.store.lock().unwrap().get(&key).map(|s| (s.token.clone(), s.token_id.clone()));
            let client = Client::local(&url).with_token(token.as_ref().map(|t| t.0.clone()).filter(|t| !t.is_empty()));
            {
                let mut st = self.st.lock().unwrap();
                st.client = Some(client);
                st.key = key;
                st.token_id = token.map(|t| t.1).unwrap_or_default();
            }
            self.boot();
        } else {
            let last = self.store.lock().unwrap().data.last.clone();
            let has = self.store.lock().unwrap().get(&last).map(|s| !s.token.is_empty() && !s.fingerprint.is_empty()).unwrap_or(false);
            self.show_connect();
            if has {
                self.connect(last);
            }
        }
    }

    pub fn boot(self: &C) {
        let c = self.clone();
        let g = self.epoch.load(Ordering::SeqCst);
        self.ui(|ui| {
            let sh = ui.global::<Shell>();
            sh.set_screen("boot".into());
            sh.set_boot_text("Starting BlockHost...".into());
        });
        self.conn_spawn(async move {
            let Some(client) = c.client() else { return };
            let mut tries = 0;
            let state = loop {
                match client.auth_state().await {
                    Ok(s) => break s,
                    Err(e) => {
                        tries += 1;
                        if !c.kiosk && c.direct.is_none() {
                            let msg = format!("Could not reach the server: {e}");
                            c.ui(move |ui| {
                                let cn = ui.global::<Connect>();
                                cn.set_busy(false);
                                cn.set_error(msg.into());
                            });
                            c.show_connect();
                            return;
                        }
                        if tries > 3 {
                            c.ui(|ui| ui.global::<Shell>().set_boot_text("Waiting for the BlockHost daemon...".into()));
                        }
                        tokio::time::sleep(Duration::from_secs(2)).await;
                        if c.epoch.load(Ordering::SeqCst) != g {
                            return;
                        }
                    }
                }
            };
            c.st.lock().unwrap().setup_done = state.setup_done;
            let host = state.hostname.clone();
            c.ui(move |ui| ui.global::<Shell>().set_hostname(host.into()));
            if c.kiosk && (!state.setup_done || state.authenticated) {
                if let Ok(n) = client.get::<NetworkStatus>("/api/network").await {
                    if !n.online && n.wifi {
                        c.show_wifi_screen(state.clone());
                        return;
                    }
                }
            }
            c.after_network(state);
        });
    }

    pub fn after_network(self: &C, state: AuthState) {
        if state.setup_done && state.authenticated {
            self.enter();
        } else {
            self.show_auth(state);
        }
    }

    pub fn show_auth(self: &C, state: AuthState) {
        let setup = !state.setup_done;
        let host = state.hostname.clone();
        let tz = state.timezone.clone();
        self.ui(move |ui| {
            let a = ui.global::<Auth>();
            a.set_setup(setup);
            a.set_needs_code(state.needs_code);
            a.set_host(host.clone().into());
            a.set_password(SharedString::new());
            a.set_confirm(SharedString::new());
            a.set_code(SharedString::new());
            a.set_error(SharedString::new());
            a.set_busy(false);
            a.set_warnings(strings(Vec::new()));
            let mut hn: String = host
                .to_lowercase()
                .chars()
                .map(|c| if c.is_ascii_alphanumeric() || c == '-' { c } else { '-' })
                .collect::<String>()
                .trim_matches('-')
                .chars()
                .take(63)
                .collect();
            if hn.is_empty() {
                hn = "blockhost".into();
            }
            a.set_hostname_input(hn.into());
            ui.global::<Shell>().set_screen("auth".into());
        });
        if setup {
            let c = self.clone();
            self.conn_spawn(async move {
                let Some(client) = c.client() else { return };
                if let Ok(list) = client.get::<Vec<String>>("/api/setup/timezones").await {
                    let tz = if list.contains(&tz) { tz } else { "UTC".into() };
                    let idx = list.iter().position(|t| *t == tz).map(|i| i as i32).unwrap_or(-1);
                    c.ui(move |ui| {
                        let a = ui.global::<Auth>();
                        a.set_timezones(strings(list));
                        a.set_tz_index(idx);
                    });
                }
            });
        }
    }

    fn device_name(&self) -> String {
        if crate::platform::phone() {
            return "BlockHost on iPhone".into();
        }
        let host = gethostname::gethostname().to_string_lossy().to_string();
        if self.kiosk { "This screen".into() } else { format!("BlockHost app on {host}") }
    }

    pub fn auth_submit(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let a = ui.global::<Auth>();
        let setup = a.get_setup();
        let password = a.get_password().to_string();
        let confirm = a.get_confirm().to_string();
        let hostname = a.get_hostname_input().to_string();
        let code = a.get_code().to_string();
        let tzs: Vec<String> = a.get_timezones().iter().map(|s| s.to_string()).collect();
        let tz = tzs.get(a.get_tz_index().max(0) as usize).cloned().unwrap_or_default();
        if setup && password != confirm {
            a.set_error("The passwords do not match.".into());
            return;
        }
        a.set_error(SharedString::new());
        a.set_busy(true);
        let c = self.clone();
        let name = self.device_name();
        self.conn_spawn(async move {
            let Some(client) = c.client() else { return };
            let mut warnings: Vec<String> = Vec::new();
            if setup {
                let r: Result<SetupResult, _> =
                    client.post("/api/setup", &json!({"password": password, "hostname": hostname, "timezone": tz, "code": code})).await;
                match r {
                    Ok(r) => warnings = r.warnings,
                    Err(e) => {
                        let m = e.msg.clone();
                        c.ui(move |ui| {
                            let a = ui.global::<Auth>();
                            a.set_busy(false);
                            a.set_error(m.into());
                        });
                        return;
                    }
                }
            }
            match client.post::<Paired, _>("/api/auth/pair", &json!({"password": password, "name": name})).await {
                Ok(p) => {
                    c.save_token(&p.token, &p.id);
                    c.ui(|ui| {
                        let a = ui.global::<Auth>();
                        a.set_password(SharedString::new());
                        a.set_confirm(SharedString::new());
                        a.set_busy(false);
                    });
                    if warnings.is_empty() {
                        c.enter();
                    } else {
                        c.ui(move |ui| ui.global::<Auth>().set_warnings(strings(warnings)));
                    }
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| {
                        let a = ui.global::<Auth>();
                        a.set_busy(false);
                        a.set_error(m.into());
                    });
                }
            }
        });
    }

    fn save_token(self: &C, token: &str, id: &str) {
        let (key, name) = {
            let mut st = self.st.lock().unwrap();
            st.client = st.client.take().map(|c| c.with_token(Some(token.to_string())));
            st.token_id = id.to_string();
            (st.key.clone(), st.name.clone())
        };
        let mut store = self.store.lock().unwrap();
        let mut e = store.get(&key).cloned().unwrap_or(Saved { id: key.clone(), address: key.clone(), name, ..Default::default() });
        e.token = token.to_string();
        e.token_id = id.to_string();
        store.data.last = key.clone();
        store.upsert(e);
    }

    pub fn signed_out(self: &C) {
        self.stop_conn();
        let key = {
            let mut st = self.st.lock().unwrap();
            st.client = st.client.take().map(|c| c.with_token(None));
            st.servers.clear();
            st.loaded = false;
            st.stats = None;
            st.token_id.clear();
            st.key.clone()
        };
        {
            let mut store = self.store.lock().unwrap();
            if let Some(e) = store.get_mut(&key) {
                e.token.clear();
                e.token_id.clear();
            }
            store.save();
        }
        self.ui(|ui| {
            let sh = ui.global::<Shell>();
            sh.set_offline(false);
            sh.set_idle(false);
            ui.global::<Dash>().set_loaded(false);
            ui.global::<Dash>().set_servers(model(Vec::new()));
        });
        self.boot();
    }

    pub fn enter(self: &C) {
        let c = self.clone();
        let g = self.epoch.load(Ordering::SeqCst);
        self.st.lock().unwrap().last_activity = Some(Instant::now());
        self.idle.store(false, Ordering::SeqCst);
        self.conn_spawn(async move {
            let Some(client) = c.client() else { return };
            if let Ok(p) = client.get::<Prefs>("/api/prefs").await {
                let dark = p.theme != "light";
                if !crate::platform::phone() {
                    c.ui(move |ui| ui.global::<Theme>().set_dark(dark));
                }
            }
            if let Ok(sys) = client.get::<SystemInfo>("/api/system").await {
                c.st.lock().unwrap().mem_total = (sys.mem_total / 1048576.0) as i64;
            }
            if let Ok(t) = client.get::<TailscaleStatus>("/api/system/tailscale").await {
                c.learn_remote(&t);
            }
            if crate::platform::phone() && c.direct.is_none() {
                c.learn_home().await;
            }
            c.ui(|ui| {
                let sh = ui.global::<Shell>();
                sh.set_idle(false);
                sh.set_screen("main".into());
            });
            c.navigate("dashboard");
            let goal = {
                let mut st = c.st.lock().unwrap();
                st.entered = true;
                std::mem::take(&mut st.goal)
            };
            if !goal.is_empty() {
                c.open_link(&goal);
            }
            loop {
                if c.epoch.load(Ordering::SeqCst) != g {
                    return;
                }
                if !c.idle.load(Ordering::SeqCst) {
                    c.refresh().await;
                }
                tokio::time::sleep(Duration::from_secs(5)).await;
            }
        });
        let c = self.clone();
        self.conn_spawn(async move {
            loop {
                tokio::time::sleep(Duration::from_secs(1)).await;
                c.tick().await;
            }
        });
    }

    fn woke_up(self: &C) -> bool {
        let now = std::time::SystemTime::now();
        let last = self.st.lock().unwrap().last_beat.replace(now);
        last.and_then(|l| now.duration_since(l).ok()).map(|d| d > Duration::from_secs(6)).unwrap_or(false)
    }

    async fn tick(self: &C) {
        if crate::platform::phone() && self.woke_up() {
            self.reroute();
        }
        if self.kiosk && !self.idle.load(Ordering::SeqCst) {
            let last = self.st.lock().unwrap().last_activity;
            if last.map(|l| l.elapsed() > IDLE_AFTER).unwrap_or(false) {
                self.idle.store(true, Ordering::SeqCst);
                self.ui(|ui| ui.global::<Shell>().set_idle(true));
                return;
            }
        }
        if self.idle.load(Ordering::SeqCst) {
            return;
        }
        let (page, sid, transitional) = {
            let st = self.st.lock().unwrap();
            let t = st.servers.iter().find(|s| s.id == st.sid).map(|s| matches!(s.state.as_str(), "starting" | "stopping" | "installing")).unwrap_or(false);
            (st.page.clone(), st.sid.clone(), t)
        };
        if page == "server" {
            if transitional {
                if let Some(client) = self.client() {
                    if let Ok(s) = client.get::<Server>(&format!("/api/servers/{sid}")).await {
                        self.upsert(s);
                    }
                }
            }
            self.push_servers();
        }
    }

    pub fn activity(self: &C) {
        self.st.lock().unwrap().last_activity = Some(Instant::now());
        if self.idle.swap(false, Ordering::SeqCst) {
            self.ui(|ui| ui.global::<Shell>().set_idle(false));
            let c = self.clone();
            self.spawn(async move { c.refresh().await });
        }
    }

    pub async fn refresh(self: &C) {
        if !crate::platform::phone() {
            self.refresh_once().await;
        } else if tokio::time::timeout(Duration::from_secs(8), self.refresh_once()).await.is_err() {
            self.fail(&ApiError::net("the server did not answer"));
        }
    }

    pub async fn refresh_once(self: &C) {
        let Some(client) = self.client() else { return };
        let (servers, stats) = tokio::join!(client.get::<Vec<Server>>("/api/servers"), client.get::<HostStats>("/api/stats"));
        match (servers, stats) {
            (Ok(servers), Ok(stats)) => {
                let crashed: Vec<Server> = {
                    let mut st = self.st.lock().unwrap();
                    let mut out = Vec::new();
                    for sv in &servers {
                        let prev = st.prev_states.get(&sv.id).cloned();
                        if sv.state == "crashed" && prev.is_some() && prev.as_deref() != Some("crashed") {
                            out.push(sv.clone());
                        }
                    }
                    st.prev_states = servers.iter().map(|s| (s.id.clone(), s.state.clone())).collect();
                    st.servers = servers;
                    st.stats = Some(stats);
                    st.loaded = true;
                    out
                };
                for sv in crashed {
                    let body = if sv.error.is_empty() { "The server stopped unexpectedly.".to_string() } else { sv.error.clone() };
                    self.toast(format!("{} crashed", sv.name));
                    crate::platform::notify(&format!("{} crashed", sv.name), &body);
                }
                self.ui(|ui| ui.global::<Shell>().set_offline(false));
                self.push_servers();
                self.push_host();
            }
            (Err(e), _) | (_, Err(e)) => self.fail(&e),
        }
    }

    pub fn upsert(&self, s: Server) {
        let mut st = self.st.lock().unwrap();
        st.prev_states.insert(s.id.clone(), s.state.clone());
        if let Some(e) = st.servers.iter_mut().find(|x| x.id == s.id) {
            *e = s;
        } else {
            st.servers.push(s);
        }
    }

    pub fn push_servers(&self) {
        let (servers, busy, sid, loaded) = {
            let st = self.st.lock().unwrap();
            (st.servers.clone(), st.busy.clone(), st.sid.clone(), st.loaded)
        };
        let now = chrono::Utc::now();
        self.ui(move |ui| {
            let items: Vec<ServerItem> = servers.iter().map(|s| view::server_item(s, busy.contains(&s.id), now)).collect();
            let running = servers.iter().filter(|s| s.state == "running").count();
            let d = ui.global::<Dash>();
            d.set_running_text(format!("{} / {} running", running, servers.len()).into());
            d.set_loaded(loaded);
            let cur = d.get_servers();
            if cur.row_count() == items.len() {
                for (i, it) in items.iter().enumerate() {
                    if cur.row_data(i).as_ref() != Some(it) {
                        cur.set_row_data(i, it.clone());
                    }
                }
            } else {
                d.set_servers(model(items.clone()));
            }
            let sv = ui.global::<Srv>();
            if let Some(i) = servers.iter().position(|s| s.id == sid) {
                if sv.get_server() != items[i] {
                    sv.set_server(items[i].clone());
                }
                sv.set_found(true);
            } else {
                sv.set_found(!loaded);
            }
        });
    }

    fn push_host(&self) {
        let Some(stats) = self.st.lock().unwrap().stats.clone() else { return };
        self.ui(move |ui| {
            ui.global::<Dash>().set_host(view::host_view(&stats));
            ui.global::<Shell>().set_hostname(stats.hostname.clone().into());
        });
    }

    pub fn set_chart(&self, id: &str, ch: Chart) {
        let b = ch.build();
        self.charts.lock().unwrap().insert(id.to_string(), ch);
        let id = id.to_string();
        self.ui(move |ui| {
            let dark = ui.global::<Theme>().get_dark();
            let v = view::chart_view(&b, dark);
            match id.as_str() {
                "host-cpu" => ui.global::<Dash>().set_cpu_chart(v),
                "host-mem" => ui.global::<Dash>().set_mem_chart(v),
                "host-net" => ui.global::<Dash>().set_net_chart(v),
                "sv-cpu" => ui.global::<Srv>().set_cpu_chart(v),
                "sv-mem" => ui.global::<Srv>().set_mem_chart(v),
                "sv-players" => ui.global::<Srv>().set_players_chart(v),
                _ => {}
            }
        });
    }

    pub fn rebuild_charts(&self) {
        let all: Vec<(String, Chart)> = self.charts.lock().unwrap().iter().map(|(k, v)| (k.clone(), v.clone())).collect();
        for (k, v) in all {
            self.set_chart(&k, v);
        }
    }

    pub fn hover(&self, id: &str, x: f32) -> HoverInfo {
        let h = self.charts.lock().unwrap().get(id).map(|c| c.hover(x));
        let dark = self.weak.upgrade().map(|u| u.global::<Theme>().get_dark()).unwrap_or(true);
        match h {
            Some(h) => view::hover_info(h, dark),
            None => HoverInfo::default(),
        }
    }

    pub fn navigate(self: &C, page: &str) {
        self.activity();
        self.stop_page();
        {
            let mut st = self.st.lock().unwrap();
            st.page = page.to_string();
            if page != "server" {
                st.sid.clear();
            }
        }
        let p = page.to_string();
        self.ui(move |ui| {
            ui.global::<Shell>().set_page(p.into());
        });
        match page {
            "dashboard" => self.open_dashboard(),
            "new" => self.open_new(),
            "terminal" => self.open_terminal(),
            "tasks" => self.open_tasks(),
            "settings" => self.open_settings(),
            _ => {}
        }
    }

    fn open_dashboard(self: &C) {
        self.push_servers();
        self.push_host();
        let c = self.clone();
        self.page_spawn(async move {
            loop {
                if !c.idle.load(Ordering::SeqCst) {
                    c.load_host_history().await;
                }
                tokio::time::sleep(Duration::from_secs(15)).await;
            }
        });
    }

    pub async fn load_host_history(self: &C) {
        let Some(client) = self.client() else { return };
        let minutes = [60, 360, 1440, 10080][self.st.lock().unwrap().range.clamp(0, 3) as usize];
        let Ok(h) = client.get::<History<HostPoint>>(&format!("/api/stats/history?minutes={minutes}")).await else { return };
        let ts: Vec<i64> = h.points.iter().map(|p| p.ts).collect();
        let cpu = h.points.iter().map(|p| p.cpu).collect();
        let mem = h.points.iter().map(|p| if p.mem_total > 0.0 { Some(p.mem_used / p.mem_total * 100.0) } else { None }).collect();
        self.set_chart(
            "host-cpu",
            Chart { ts: ts.clone(), series: vec![chart::Series { label: "CPU".into(), color: 1, values: cpu }], max: Some(100.0), fmt: Fmt::Pct },
        );
        self.set_chart(
            "host-mem",
            Chart { ts: ts.clone(), series: vec![chart::Series { label: "Memory".into(), color: 1, values: mem }], max: Some(100.0), fmt: Fmt::Pct },
        );
        self.set_chart(
            "host-net",
            Chart {
                ts,
                series: vec![
                    chart::Series { label: "In".into(), color: 1, values: h.points.iter().map(|p| p.net_rx).collect() },
                    chart::Series { label: "Out".into(), color: 2, values: h.points.iter().map(|p| p.net_tx).collect() },
                ],
                max: None,
                fmt: Fmt::Rate,
            },
        );
    }

    pub fn set_range(self: &C, i: i32) {
        self.st.lock().unwrap().range = i as i64;
        self.ui(move |ui| ui.global::<Dash>().set_range(i));
        let c = self.clone();
        self.page_spawn(async move { c.load_host_history().await });
    }

    pub fn dash_act(self: &C, id: String, action: String) {
        self.activity();
        let Some(client) = self.client() else { return };
        let name = {
            let mut st = self.st.lock().unwrap();
            if st.busy.contains(&id) {
                return;
            }
            st.busy.insert(id.clone());
            let next = if action == "start" { "starting" } else { "stopping" };
            let mut name = String::new();
            if let Some(s) = st.servers.iter_mut().find(|s| s.id == id) {
                s.state = next.into();
                name = s.name.clone();
            }
            name
        };
        self.ui(|ui| ui.global::<Dash>().set_action_error(SharedString::new()));
        self.push_servers();
        let c = self.clone();
        self.spawn(async move {
            match client.post_empty::<Server>(&format!("/api/servers/{id}/{action}")).await {
                Ok(s) => c.upsert(s),
                Err(e) => {
                    let m = format!("{name}: {}", e.msg);
                    c.ui(move |ui| ui.global::<Dash>().set_action_error(m.into()));
                    if let Ok(s) = client.get::<Server>(&format!("/api/servers/{id}")).await {
                        c.upsert(s);
                    }
                }
            }
            c.st.lock().unwrap().busy.remove(&id);
            c.push_servers();
        });
    }

    pub fn open_server(self: &C, id: String, tab: String) {
        let same = {
            let st = self.st.lock().unwrap();
            st.page == "server" && st.sid == id && st.tab == tab
        };
        if same {
            return;
        }
        self.activity();
        self.stop_page();
        {
            let mut st = self.st.lock().unwrap();
            st.page = "server".into();
            st.sid = id.clone();
            st.tab = tab.clone();
            st.pending.clear();
        }
        let t = tab.clone();
        self.ui(move |ui| {
            let sh = ui.global::<Shell>();
            sh.set_page("server".into());
            sh.set_tab(t.into());
            let sv = ui.global::<Srv>();
            sv.set_error(SharedString::new());
            sv.set_pending(SharedString::new());
            sv.set_confirm_delete(false);
        });
        self.push_servers();
        let c = self.clone();
        self.page_spawn(async move {
            loop {
                if !c.idle.load(Ordering::SeqCst) {
                    c.load_server_history().await;
                }
                tokio::time::sleep(Duration::from_secs(15)).await;
            }
        });
        match tab.as_str() {
            "files" => self.files_load(String::new()),
            "backups" => self.backups_open(),
            "plugins" => self.plugins_open(),
            "settings" => self.srvset_open(),
            _ => self.console_open(),
        }
    }

    async fn load_server_history(self: &C) {
        let Some(client) = self.client() else { return };
        let sid = self.sid();
        let ram = self.st.lock().unwrap().servers.iter().find(|s| s.id == sid).map(|s| s.ram_mb).unwrap_or(1024);
        let Ok(h) = client.get::<History<ServerPoint>>(&format!("/api/servers/{sid}/history?minutes=60")).await else { return };
        let ts: Vec<i64> = h.points.iter().map(|p| p.ts).collect();
        let one = |label: &str, values: Vec<Option<f64>>, max: Option<f64>, f: Fmt| Chart {
            ts: ts.clone(),
            series: vec![chart::Series { label: label.into(), color: 1, values }],
            max,
            fmt: f,
        };
        self.set_chart("sv-cpu", one("CPU", h.points.iter().map(|p| p.cpu).collect(), None, Fmt::Pct));
        self.set_chart(
            "sv-mem",
            one("Memory", h.points.iter().map(|p| p.mem).collect(), Some(ram as f64 * 1048576.0 * 1.2), Fmt::Bytes),
        );
        self.set_chart("sv-players", one("Players", h.points.iter().map(|p| p.players).collect(), None, Fmt::Count));
    }

    pub fn srv_act(self: &C, action: String) {
        self.activity();
        let Some(client) = self.client() else { return };
        let sid = {
            let mut st = self.st.lock().unwrap();
            if !st.pending.is_empty() && action != "kill" {
                return;
            }
            st.pending = action.clone();
            let next = match action.as_str() {
                "start" => Some("starting"),
                "stop" | "restart" | "kill" => Some("stopping"),
                "install" => Some("installing"),
                _ => None,
            };
            let sid = st.sid.clone();
            if let Some(n) = next {
                if let Some(s) = st.servers.iter_mut().find(|s| s.id == sid) {
                    s.state = n.into();
                }
            }
            sid
        };
        let a = action.clone();
        self.ui(move |ui| {
            let sv = ui.global::<Srv>();
            sv.set_pending(a.into());
            sv.set_error(SharedString::new());
        });
        self.push_servers();
        let c = self.clone();
        self.spawn(async move {
            match client.post_empty::<Server>(&format!("/api/servers/{sid}/{action}")).await {
                Ok(s) => c.upsert(s),
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Srv>().set_error(m.into()));
                    if let Ok(s) = client.get::<Server>(&format!("/api/servers/{sid}")).await {
                        c.upsert(s);
                    }
                    c.fail(&e);
                }
            }
            c.st.lock().unwrap().pending.clear();
            c.ui(|ui| ui.global::<Srv>().set_pending(SharedString::new()));
            c.push_servers();
        });
    }

    pub fn delete_server(self: &C, backups: bool) {
        let Some(client) = self.client() else { return };
        let sid = self.sid();
        self.ui(|ui| ui.global::<Srv>().set_pending("delete".into()));
        let c = self.clone();
        self.spawn(async move {
            let r = client.delete(&format!("/api/servers/{sid}?backups={}", if backups { "delete" } else { "keep" })).await;
            c.ui(|ui| {
                let sv = ui.global::<Srv>();
                sv.set_pending(SharedString::new());
                sv.set_confirm_delete(false);
            });
            match r {
                Ok(_) => {
                    c.st.lock().unwrap().servers.retain(|s| s.id != sid);
                    c.ui(|ui| ui.global::<Shell>().invoke_navigate("dashboard".into()));
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Srv>().set_error(m.into()));
                }
            }
        });
    }

    pub fn console_open(self: &C) {
        let Some(client) = self.client() else { return };
        let sid = self.sid();
        self.console_in.lock().unwrap().push(ConsoleMsg::Backlog(Vec::new()));
        self.ui(|ui| {
            let sv = ui.global::<Srv>();
            sv.set_console_connected(false);
            sv.set_console_error(SharedString::new());
            sv.set_follow(true);
        });
        let (tx, mut rx) = tokio::sync::mpsc::unbounded_channel::<String>();
        *self.console_tx.lock().unwrap() = Some(tx);
        let c = self.clone();
        self.page_spawn(async move {
            loop {
                match client.websocket(&format!("/api/servers/{sid}/console")).await {
                    Ok(ws) => {
                        let (mut w, mut r) = ws.split();
                        c.ui(|ui| ui.global::<Srv>().set_console_connected(true));
                        loop {
                            tokio::select! {
                                _ = c.kick.notified() => break,
                                m = r.next() => {
                                    let Some(crate::api::WsMsg::Text(t)) = m else {
                                        if m.is_none() { break } else { continue }
                                    };
                                    let Ok(v) = serde_json::from_str::<Value>(&t) else { continue };
                                    let d = v.get("d").and_then(|d| d.as_str()).unwrap_or("").to_string();
                                    match v.get("t").and_then(|t| t.as_str()).unwrap_or("") {
                                        "backlog" => {
                                            let lines = v.get("lines").and_then(|l| l.as_array()).map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default();
                                            c.console_in.lock().unwrap().push(ConsoleMsg::Backlog(lines));
                                        }
                                        "line" => c.console_in.lock().unwrap().push(ConsoleMsg::Line(d)),
                                        "state" => {
                                            let sid2 = sid.clone();
                                            let changed = {
                                                let mut st = c.st.lock().unwrap();
                                                match st.servers.iter_mut().find(|s| s.id == sid2) {
                                                    Some(s) if s.state != d => { s.state = d.clone(); true }
                                                    _ => false,
                                                }
                                            };
                                            if changed { c.push_servers(); }
                                        }
                                        "error" => c.ui(move |ui| ui.global::<Srv>().set_console_error(d.into())),
                                        _ => {}
                                    }
                                }
                                cmd = rx.recv() => {
                                    let Some(cmd) = cmd else { return };
                                    w.text(json!({"t": "cmd", "d": cmd}).to_string()).await;
                                }
                            }
                        }
                    }
                    Err(e) => {
                        if e.status == Some(401) {
                            c.signed_out();
                            return;
                        }
                    }
                }
                c.ui(|ui| ui.global::<Srv>().set_console_connected(false));
                tokio::time::sleep(Duration::from_secs(2)).await;
            }
        });
    }

    pub fn send_command(self: &C, cmd: String) {
        self.activity();
        if let Some(tx) = self.console_tx.lock().unwrap().as_ref() {
            let _ = tx.send(cmd);
        }
    }

    pub fn theme_toggle(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let dark = !ui.global::<Theme>().get_dark();
        if crate::platform::phone() {
            self.set_appearance(if dark { 2 } else { 1 });
            return;
        }
        ui.global::<Theme>().set_dark(dark);
        view::recolor(&ui);
        self.rebuild_charts();
        self.term_dirty.store(true, Ordering::SeqCst);
        let mut store = self.store.lock().unwrap();
        store.data.theme = if dark { "dark".into() } else { "light".into() };
        store.save();
        drop(store);
        if let Some(client) = self.client() {
            if self.weak.upgrade().map(|u| u.global::<Shell>().get_screen() == "main").unwrap_or(false) {
                self.spawn(async move {
                    let _ = client.put::<Value, _>("/api/prefs", &json!({"theme": if dark { "dark" } else { "light" }})).await;
                });
            }
        }
    }

    pub fn show_connect(self: &C) {
        self.refresh_hosts();
        self.ui(|ui| {
            ui.global::<Connect>().set_step("list".into());
            ui.global::<Shell>().set_screen("connect".into());
            ui.global::<Shell>().set_connected_to(SharedString::new());
        });
        self.rescan();
    }

    pub fn refresh_hosts(&self) {
        let saved = self.store.lock().unwrap().data.servers.clone();
        let found = self.st.lock().unwrap().found.clone();
        let mut hosts: Vec<(String, String, String, String, bool, bool)> = Vec::new();
        if let Some(url) = &self.direct {
            hosts.push((url.clone(), "This computer".into(), url.clone(), "Local daemon".into(), false, true));
        }
        for s in saved.iter().filter(|s| s.address != LOCAL_KEY && !s.fingerprint.is_empty()) {
            let f = found.iter().any(|f| f.address.eq_ignore_ascii_case(&s.address));
            let detail = if s.token.is_empty() { "Not signed in".to_string() } else if f { "Found on this network".into() } else { String::new() };
            hosts.push((s.address.clone(), s.name.clone(), s.address.clone(), detail, true, f));
        }
        for f in found {
            if !hosts.iter().any(|h| h.2.eq_ignore_ascii_case(&f.address)) {
                hosts.push((f.address.clone(), f.name.clone(), f.address.clone(), f.host.clone(), false, true));
            }
        }
        self.ui(move |ui| {
            let v: Vec<HostEntry> = hosts
                .into_iter()
                .map(|h| HostEntry { id: h.0.into(), name: h.1.into(), address: h.2.into(), detail: h.3.into(), saved: h.4, found: h.5 })
                .collect();
            ui.global::<Connect>().set_hosts(model(v));
        });
    }

    pub fn rescan(self: &C) {
        self.ui(|ui| ui.global::<Connect>().set_scanning(true));
        let c = self.clone();
        self.spawn(async move {
            let found = tokio::task::spawn_blocking(|| crate::discovery::browse(3)).await.unwrap_or_default();
            c.st.lock().unwrap().found = found;
            c.refresh_hosts();
            c.ui(|ui| ui.global::<Connect>().set_scanning(false));
        });
    }

    pub fn connect(self: &C, address: String) {
        if self.direct.as_deref() == Some(address.as_str()) {
            self.start();
            return;
        }
        let address = address.trim().trim_start_matches("https://").trim_start_matches("http://").trim_end_matches('/').to_string();
        if address.is_empty() {
            return;
        }
        self.ui(|ui| {
            let cn = ui.global::<Connect>();
            cn.set_busy(true);
            cn.set_error(SharedString::new());
        });
        let c = self.clone();
        self.spawn(async move {
            let saved = c.store.lock().unwrap().get(&address).cloned();
            let remote = saved.as_ref().filter(|s| !s.fingerprint.is_empty()).map(|s| s.remote.clone()).filter(|r| !r.is_empty() && !r.eq_ignore_ascii_case(&address));
            let pin = saved.as_ref().map(|s| s.fingerprint.clone()).unwrap_or_default();
            let phone_hit = match &saved {
                Some(s) if crate::platform::phone() && !pin.is_empty() => crate::route::race(crate::route::candidates(s), &pin).await,
                _ => None,
            };
            let (via, d, fp) = match remote {
                _ if phone_hit.is_some() => phone_hit.unwrap(),
                _ if crate::platform::phone() => crate::route::first_contact(address.clone()).await,
                None => probe(address.clone()).await,
                Some(r) => {
                    let mut near = Box::pin(probe(address.clone()));
                    let mut far = Box::pin(async {
                        let x = probe(r).await;
                        if x.1.is_ok() && !x.2.eq_ignore_ascii_case(&pin) {
                            return (x.0, Err(ApiError::net("its certificate does not match the saved one")), x.2);
                        }
                        x
                    });
                    tokio::select! {
                        a = &mut near => if a.1.is_ok() { a } else { let b = far.await; if b.1.is_ok() { b } else { a } },
                        b = &mut far => if b.1.is_err() {
                            near.await
                        } else {
                            match tokio::time::timeout(Duration::from_millis(1500), &mut near).await {
                                Ok(a) if a.1.is_ok() => a,
                                _ => b,
                            }
                        },
                    }
                }
            };
            let d = match d {
                Ok(d) if d.service == "blockhost" => d,
                Ok(_) => {
                    c.connect_error(format!("{address} is not a BlockHost server."));
                    return;
                }
                Err(e) => {
                    let mut m = format!("Could not reach {address}: {}", e.msg);
                    if crate::platform::phone() {
                        let known = saved.as_ref().map(|s| !s.fingerprint.is_empty()).unwrap_or(false);
                        m.push_str(if known {
                            ". Away from home, turn on the Tailscale app. At home, check that the server is on."
                        } else if crate::route::at_home(&address) {
                            ". Be on the same Wi-Fi as the server, and check that BlockHost is on under iPhone Settings > Privacy & Security > Local Network."
                        } else {
                            ". Check the address. For a Tailscale address, turn on the Tailscale app on this phone."
                        });
                    }
                    c.connect_error(m);
                    return;
                }
            };
            if let Some(s) = &saved {
                if !s.fingerprint.is_empty() && s.fingerprint.eq_ignore_ascii_case(&fp) {
                    c.proceed(address, via, d.hostname);
                    return;
                }
            }
            let changed = saved.map(|s| !s.fingerprint.is_empty()).unwrap_or(false);
            c.st.lock().unwrap().pending_pin = Some((address.clone(), d.hostname.clone(), fp.clone(), changed));
            c.ui(move |ui| {
                let cn = ui.global::<Connect>();
                cn.set_busy(false);
                cn.set_pin_name(d.hostname.into());
                cn.set_pin_address(address.into());
                cn.set_pin_fingerprint(fp.into());
                cn.set_pin_changed(changed);
                cn.set_pin_setup(!d.setup_done);
                cn.set_step("pin".into());
                ui.global::<Shell>().set_screen("connect".into());
            });
        });
    }

    pub fn learn_remote(self: &C, t: &TailscaleStatus) {
        if self.kiosk || self.direct.is_some() {
            return;
        }
        let key = self.st.lock().unwrap().key.clone();
        let ip = if t.state == "running" { t.ip.clone() } else if t.enabled { return } else { String::new() };
        let mut store = self.store.lock().unwrap();
        if let Some(e) = store.get_mut(&key) {
            if e.remote != ip && e.address != ip {
                e.remote = ip;
                store.save();
            }
        }
    }

    fn connect_error(&self, m: String) {
        self.ui(move |ui| {
            let cn = ui.global::<Connect>();
            cn.set_busy(false);
            cn.set_error(m.into());
            cn.set_step("list".into());
            ui.global::<Shell>().set_screen("connect".into());
        });
    }

    pub fn trust(self: &C) {
        let Some((address, name, fp, changed)) = self.st.lock().unwrap().pending_pin.take() else { return };
        {
            let mut store = self.store.lock().unwrap();
            let mut e = store.get(&address).cloned().unwrap_or_default();
            e.id = address.clone();
            e.address = address.clone();
            e.name = name.clone();
            e.fingerprint = fp;
            if changed {
                e.token.clear();
                e.token_id.clear();
            }
            store.upsert(e);
        }
        self.proceed(address.clone(), address, name);
    }

    fn proceed(self: &C, address: String, via: String, hostname: String) {
        self.stop_conn();
        let saved = {
            let mut store = self.store.lock().unwrap();
            store.data.last = address.clone();
            if let Some(e) = store.get_mut(&address) {
                if !hostname.is_empty() {
                    e.name = hostname.clone();
                }
            }
            store.save();
            store.get(&address).cloned().unwrap_or_default()
        };
        let client = Client::remote(&via, Some(saved.fingerprint.clone())).with_token(Some(saved.token.clone()).filter(|t| !t.is_empty()));
        {
            let mut st = self.st.lock().unwrap();
            st.client = Some(client);
            st.key = address.clone();
            st.via = via.clone();
            st.name = saved.name.clone();
            st.token_id = saved.token_id.clone();
            st.servers.clear();
            st.prev_states.clear();
            st.loaded = false;
        }
        let shown = if via != address && crate::platform::phone() {
            format!("{} ({via})", if saved.name.is_empty() { &address } else { &saved.name })
        } else if via != address {
            format!("{} (via Tailscale)", if saved.name.is_empty() { &address } else { &saved.name })
        } else if saved.name.is_empty() || saved.name == address {
            address.clone()
        } else {
            format!("{} ({})", saved.name, address)
        };
        self.ui(move |ui| {
            ui.global::<Connect>().set_busy(false);
            ui.global::<Connect>().set_step("list".into());
            ui.global::<Shell>().set_connected_to(shown.into());
        });
        if crate::platform::phone() {
            self.push_route(true);
        }
        self.boot();
    }

    pub fn forget_host(self: &C, id: String) {
        self.store.lock().unwrap().remove(&id);
        self.refresh_hosts();
    }

    pub fn switch_server(self: &C) {
        self.stop_conn();
        {
            let mut st = self.st.lock().unwrap();
            st.client = None;
            st.servers.clear();
            st.loaded = false;
        }
        self.charts.lock().unwrap().clear();
        self.show_connect();
    }

    pub fn logout(self: &C) {
        let Some(client) = self.client() else { return };
        let tid = self.st.lock().unwrap().token_id.clone();
        let c = self.clone();
        self.spawn(async move {
            if !tid.is_empty() {
                let _ = client.delete(&format!("/api/tokens/{}", enc(&tid))).await;
            }
            c.signed_out();
        });
    }

    fn grid_row(line: &crate::Line) -> Vec<char> {
        let mut row: Vec<char> = Vec::new();
        for s in line.spans.iter() {
            let col = s.col.max(0) as usize;
            for (k, ch) in s.text.chars().enumerate() {
                if row.len() <= col + k {
                    row.resize(col + k + 1, ' ');
                }
                row[col + k] = ch;
            }
        }
        row
    }

    pub fn grid_text(lines: ModelRc<crate::Line>, r0: i32, c0: i32, r1: i32, c1: i32) -> SharedString {
        let n = lines.row_count() as i32;
        let mut out: Vec<String> = Vec::new();
        for r in r0.max(0)..=r1.min(n - 1) {
            let Some(line) = lines.row_data(r as usize) else { continue };
            let row = Self::grid_row(&line);
            let from = if r == r0 { (c0.max(0) as usize).min(row.len()) } else { 0 };
            let to = if r == r1 { (c1.max(0) as usize).min(row.len()) } else { row.len() };
            let s: String = if from < to { row[from..to].iter().collect() } else { String::new() };
            out.push(s.trim_end().to_string());
        }
        out.join("\n").into()
    }

    pub fn word_at(lines: ModelRc<crate::Line>, r: i32, c: i32) -> ModelRc<i32> {
        let row = lines.row_data(r.max(0) as usize).map(|l| Self::grid_row(&l)).unwrap_or_default();
        let c = c.max(0) as usize;
        let word = |ch: char| !ch.is_whitespace() && !"\"'()[]{}<>|,;".contains(ch);
        if c >= row.len() || !word(row[c]) {
            return ModelRc::new(VecModel::from(vec![c as i32, c as i32]));
        }
        let mut a = c;
        while a > 0 && word(row[a - 1]) {
            a -= 1;
        }
        let mut b = c;
        while b < row.len() && word(row[b]) {
            b += 1;
        }
        ModelRc::new(VecModel::from(vec![a as i32, b as i32]))
    }

    pub fn copy_text(self: &C, text: &str) {
        if text.is_empty() {
            return;
        }
        if crate::platform::set_clipboard(text) {
            self.toast("Copied to the clipboard.".to_string());
        }
    }

    pub fn search(list: ModelRc<SharedString>, query: &str) -> ModelRc<i32> {
        let norm = |s: &str| s.to_lowercase().replace(['_', '-', '/'], " ");
        let q = norm(query.trim());
        let words: Vec<&str> = q.split_whitespace().collect();
        if words.is_empty() {
            return ModelRc::new(VecModel::from(Vec::<i32>::new()));
        }
        let mut hits: Vec<(u8, usize, i32)> = Vec::new();
        for i in 0..list.row_count() {
            let Some(item) = list.row_data(i) else { continue };
            let full = norm(&item);
            if !words.iter().all(|w| full.contains(w)) {
                continue;
            }
            let last = norm(item.rsplit('/').next().unwrap_or(&item));
            let rank = if last == q {
                0
            } else if last.starts_with(&q) {
                1
            } else if full.split_whitespace().any(|part| part.starts_with(words[0])) {
                2
            } else {
                3
            };
            hits.push((rank, item.len(), i as i32));
        }
        hits.sort();
        ModelRc::new(VecModel::from(hits.into_iter().take(8).map(|h| h.2).collect::<Vec<i32>>()))
    }

    pub fn find_prefix(list: ModelRc<SharedString>, prefix: &str, from: i32) -> i32 {
        let n = list.row_count();
        if n == 0 || prefix.is_empty() {
            return -1;
        }
        let p = prefix.to_lowercase();
        for k in 0..n {
            let i = (from.max(0) as usize + k) % n;
            if list.row_data(i).map(|s| s.to_lowercase().starts_with(&p)).unwrap_or(false) {
                return i as i32;
            }
        }
        -1
    }

    pub fn open_url(self: &C, url: &str) {
        if self.kiosk {
            self.toast(format!("Read it at {}", url.trim_start_matches("https://")));
            return;
        }
        crate::platform::open_url(url);
    }

    pub fn path(&self, rel: &str) -> String {
        format!("{}{}", self.sv_path(), rel)
    }
}

async fn probe(address: String) -> (String, Res<Discover>, String) {
    let p = Client::remote(&address, None);
    let d = p.discover().await;
    let fp = p.seen_fingerprint().unwrap_or_default();
    (address, d, fp)
}
