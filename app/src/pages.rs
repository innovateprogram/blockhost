use std::collections::HashMap;
use std::sync::atomic::Ordering;
use std::time::Duration;

use serde_json::{Value, json};
use slint::{ComponentHandle, Model, ModelRc, SharedString, VecModel};

use crate::api::enc;
use crate::app::{C, model, msg, strings};
use crate::fmt;
use crate::model::*;
use crate::*;

#[derive(Clone, Copy, PartialEq)]
pub enum JobFor {
    Backups,
    Pregen,
    Extract,
    Update,
    BhUpdate,
    Crossplay,
    Plugins,
}

const TEXT_EXT: &[&str] = &[
    "txt", "properties", "json", "json5", "yml", "yaml", "toml", "cfg", "conf", "ini", "log", "md", "sh", "mcmeta", "csv", "xml",
    "js", "lang", "secret", "snbt", "mcfunction",
];

const FIELDS: &[(&str, &str, &str, &[&str])] = &[
    ("motd", "Message of the day", "text", &[]),
    ("max-players", "Max players", "number", &[]),
    ("gamemode", "Game mode", "select", &["survival", "creative", "adventure", "spectator"]),
    ("difficulty", "Difficulty", "select", &["peaceful", "easy", "normal", "hard"]),
    ("view-distance", "View distance", "number", &[]),
    ("simulation-distance", "Simulation distance", "number", &[]),
    ("spawn-protection", "Spawn protection radius", "number", &[]),
    ("level-seed", "World seed (new worlds only)", "text", &[]),
    ("pvp", "PvP", "bool", &[]),
    ("online-mode", "Online mode (verify accounts)", "bool", &[]),
    ("white-list", "Whitelist", "bool", &[]),
    ("enforce-whitelist", "Kick players not on the whitelist", "bool", &[]),
    ("allow-flight", "Allow flight", "bool", &[]),
    ("hardcore", "Hardcore", "bool", &[]),
];

const INTERVALS: [i64; 7] = [1, 3, 6, 12, 24, 48, 168];
const KEEPS: [i64; 7] = [0, 3, 5, 7, 10, 14, 30];
const RADII: [i64; 5] = [500, 1000, 2000, 3000, 5000];

fn join(base: &str, name: &str) -> String {
    if base.is_empty() { name.to_string() } else { format!("{base}/{name}") }
}

impl crate::app::Ctl {
    pub fn poll_job(self: &C, jid: String, title: String, target: JobFor) {
        let c = self.clone();
        let task = async move {
            let Some(client) = c.client() else { return };
            let mut next = 0i64;
            let mut log: Vec<String> = Vec::new();
            loop {
                if let Ok(j) = client.get::<Job>(&format!("/api/jobs/{}?from={next}", enc(&jid))).await {
                    next = j.next;
                    log.extend(j.lines.iter().cloned());
                    if log.len() > 2000 {
                        log.drain(..log.len() - 2000);
                    }
                    let mut text = log.join("\n");
                    if j.status == "failed" && !j.error.is_empty() && !text.contains(&j.error) {
                        text.push_str(&format!("\n{}", j.error));
                    }
                    let status = j.status.clone();
                    let t = if title.is_empty() { j.title.clone() } else { title.clone() };
                    c.ui(move |ui| match target {
                        JobFor::Backups => {
                            let b = ui.global::<Backups>();
                            b.set_has_job(true);
                            b.set_job_title(t.into());
                            b.set_job_status(status.into());
                            b.set_job_log(text.into());
                        }
                        JobFor::Pregen => {
                            let b = ui.global::<SrvSet>();
                            b.set_has_job(true);
                            b.set_job_title(t.into());
                            b.set_job_status(status.into());
                            b.set_job_log(text.into());
                        }
                        JobFor::Plugins => {
                            let b = ui.global::<Plugins>();
                            b.set_has_job(true);
                            b.set_job_title(t.into());
                            b.set_job_status(status.into());
                            b.set_job_log(text.into());
                        }
                        JobFor::Crossplay => {
                            let b = ui.global::<SrvSet>();
                            b.set_cross_has_job(true);
                            b.set_cross_job_title(t.into());
                            b.set_cross_job_status(status.into());
                            b.set_cross_job_log(text.into());
                        }
                        JobFor::Extract => {
                            let b = ui.global::<Files>();
                            b.set_job_title(t.into());
                            b.set_job_status(status.into());
                            b.set_job_log(text.into());
                        }
                        JobFor::BhUpdate => {
                            let b = ui.global::<Upd>();
                            b.set_has_job(true);
                            b.set_job_title(t.into());
                            b.set_job_status(status.into());
                            b.set_job_log(text.into());
                        }
                        JobFor::Update => {
                            let b = ui.global::<Sys>();
                            b.set_has_update_job(true);
                            b.set_job_title(t.into());
                            b.set_job_status(status.into());
                            b.set_job_log(text.into());
                        }
                    });
                    if j.status != "running" {
                        match target {
                            JobFor::Backups => c.backups_reload(),
                            JobFor::Crossplay => c.load_crossplay(),
                            JobFor::Plugins => c.plugins_reload(true),
                            JobFor::Extract => {
                                let p = c.st.lock().unwrap().files_path.clone();
                                c.files_load(p);
                            }
                            JobFor::BhUpdate if j.status == "done" => {
                                c.ui(|ui| ui.global::<Upd>().set_msg(msg(true, "BlockHost is restarting with the new version. The app reconnects by itself.")));
                            }
                            _ => {}
                        }
                        return;
                    }
                }
                tokio::time::sleep(Duration::from_secs(1)).await;
            }
        };
        if target == JobFor::Update || target == JobFor::BhUpdate {
            self.spawn(task);
        } else {
            self.page_spawn(task);
        }
    }

    pub fn open_new(self: &C) {
        let (mem, ports) = {
            let st = self.st.lock().unwrap();
            (st.mem_total.max(1024), st.servers.iter().map(|s| s.port).collect::<Vec<_>>())
        };
        let max = fmt::max_ram(mem);
        let safe = fmt::safe_ram(mem);
        let ram = 2048.min(max).min(512.max(safe / 256 * 256));
        let mut port = 25565;
        while ports.contains(&port) {
            port += 1;
        }
        self.ui(move |ui| {
            let n = ui.global::<NewSrv>();
            n.set_name("My Server".into());
            n.set_kind("paper".into());
            n.set_show_unstable(false);
            n.set_mem_total(mem as i32);
            n.set_max_ram(max as i32);
            n.set_safe_ram(safe as i32);
            n.set_ram(ram as f32);
            n.set_ram_text(fmt::mb(ram).into());
            n.set_max_text(fmt::mb(max).into());
            n.set_warn_text(fmt::ram_warn(ram, safe).into());
            n.set_port(port.to_string().into());
            n.set_eula(false);
            n.set_submitting(false);
            n.set_error(SharedString::new());
        });
        self.load_versions("paper".into());
    }

    pub fn load_versions(self: &C, kind: String) {
        let seq = {
            let mut st = self.st.lock().unwrap();
            st.versions_seq += 1;
            st.versions.clear();
            st.shown_versions.clear();
            st.versions_seq
        };
        self.ui(|ui| {
            let n = ui.global::<NewSrv>();
            n.set_loading(true);
            n.set_versions_error(SharedString::new());
            n.set_versions(strings(Vec::new()));
            n.set_version_index(-1);
        });
        let c = self.clone();
        self.page_spawn(async move {
            let Some(client) = c.client() else { return };
            let r = client.get::<Vec<Version>>(&format!("/api/versions/{kind}")).await;
            if c.st.lock().unwrap().versions_seq != seq {
                return;
            }
            match r {
                Ok(v) => {
                    c.st.lock().unwrap().versions = v;
                    c.ui(|ui| ui.global::<NewSrv>().set_loading(false));
                    c.filter_versions(None);
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| {
                        let n = ui.global::<NewSrv>();
                        n.set_loading(false);
                        n.set_versions_error(m.into());
                    });
                }
            }
        });
    }

    pub fn filter_versions(self: &C, unstable: Option<bool>) {
        let c = self.clone();
        self.ui(move |ui| {
            let n = ui.global::<NewSrv>();
            if let Some(u) = unstable {
                n.set_show_unstable(u);
            }
            let show = n.get_show_unstable();
            let current = {
                let st = c.st.lock().unwrap();
                st.shown_versions.get(n.get_version_index().max(0) as usize).cloned()
            };
            let (shown, first_stable) = {
                let st = c.st.lock().unwrap();
                let shown: Vec<String> = st.versions.iter().filter(|v| show || v.stable).map(|v| v.id.clone()).collect();
                let fs = st.versions.iter().find(|v| v.stable).map(|v| v.id.clone());
                (shown, fs)
            };
            let want = current.filter(|v| shown.contains(v)).or(first_stable).or_else(|| shown.first().cloned());
            let idx = want.and_then(|w| shown.iter().position(|s| *s == w)).map(|i| i as i32).unwrap_or(-1);
            c.st.lock().unwrap().shown_versions = shown.clone();
            n.set_versions(strings(shown));
            n.set_version_index(idx);
        });
    }

    pub fn new_ram(self: &C, v: f32) {
        self.ui(move |ui| {
            let n = ui.global::<NewSrv>();
            let r = v.round() as i64;
            n.set_ram_text(fmt::mb(r).into());
            n.set_warn_text(fmt::ram_warn(r, n.get_safe_ram() as i64).into());
        });
    }

    pub fn create_server(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let n = ui.global::<NewSrv>();
        let version = self.st.lock().unwrap().shown_versions.get(n.get_version_index().max(0) as usize).cloned().unwrap_or_default();
        let body = json!({
            "name": n.get_name().to_string(),
            "type": n.get_kind().to_string(),
            "version": version,
            "ramMB": (n.get_ram().round() as i64 / 256 * 256).max(512),
            "port": n.get_port().trim().parse::<i64>().unwrap_or(0),
            "eula": n.get_eula(),
        });
        n.set_error(SharedString::new());
        n.set_submitting(true);
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            match client.post::<Server, _>("/api/servers", &body).await {
                Ok(s) => {
                    let id = s.id.clone();
                    c.upsert(s);
                    c.ui(move |ui| {
                        ui.global::<NewSrv>().set_submitting(false);
                        ui.global::<Shell>().invoke_open_server(id.into(), "console".into());
                    });
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| {
                        let n = ui.global::<NewSrv>();
                        n.set_submitting(false);
                        n.set_error(m.into());
                    });
                }
            }
        });
    }

    pub fn files_load(self: &C, path: String) {
        let Some(client) = self.client() else { return };
        let url = self.path(&format!("/files?path={}", enc(&path)));
        self.ui(|ui| {
            let f = ui.global::<Files>();
            f.set_loading(true);
            f.set_error(SharedString::new());
        });
        let c = self.clone();
        self.page_spawn(async move {
            match client.get::<FileList>(&url).await {
                Ok(l) => {
                    {
                        let mut st = c.st.lock().unwrap();
                        st.files_path = l.path.clone();
                        st.files = l.entries;
                        st.selected.clear();
                    }
                    c.push_files();
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Files>().set_error(m.into()));
                    c.fail(&e);
                }
            }
            c.ui(|ui| ui.global::<Files>().set_loading(false));
        });
    }

    pub fn push_files(&self) {
        let (path, entries, sel, uploads) = {
            let st = self.st.lock().unwrap();
            (st.files_path.clone(), st.files.clone(), st.selected.clone(), st.uploads.clone())
        };
        let can = crate::platform::CAN_TRANSFER && !self.kiosk;
        self.ui(move |ui| {
            let f = ui.global::<Files>();
            f.set_path(path.clone().into());
            let crumbs: Vec<String> = if path.is_empty() { Vec::new() } else { path.split('/').map(String::from).collect() };
            f.set_crumbs(strings(crumbs));
            let items: Vec<FileItem> = entries
                .iter()
                .map(|e| FileItem {
                    name: e.name.clone().into(),
                    dir: e.dir,
                    size: if e.dir { SharedString::new() } else { fmt::bytes(e.size as f64, 1).into() },
                    modified: fmt::short_date(&e.modified).into(),
                    zip: !e.dir && e.name.to_lowercase().ends_with(".zip"),
                    selected: sel.contains(&e.name),
                })
                .collect();
            f.set_entries(model(items));
            f.set_selected_count(sel.len() as i32);
            f.set_can_upload(can);
            let ups: Vec<UploadItem> = uploads
                .iter()
                .map(|(name, sent, total, err, done)| UploadItem {
                    name: name.clone().into(),
                    progress: if *total > 0 { *sent as f32 / *total as f32 } else { 1.0 },
                    text: if *done { "Done".into() } else { format!("{} / {}", fmt::bytes(*sent as f64, 1), fmt::bytes(*total as f64, 1)).into() },
                    error: err.clone().into(),
                })
                .collect();
            f.set_uploads(model(ups));
        });
    }

    pub fn files_cb(self: &C, what: &str, i: i32) {
        self.activity();
        let (path, entry) = {
            let st = self.st.lock().unwrap();
            (st.files_path.clone(), st.files.get(i.max(0) as usize).cloned())
        };
        match what {
            "go" => {
                let parts: Vec<&str> = if path.is_empty() { Vec::new() } else { path.split('/').collect() };
                let p = parts[..(i.max(0) as usize).min(parts.len())].join("/");
                self.files_load(p);
            }
            "up" => {
                let p = path.rsplit_once('/').map(|(a, _)| a.to_string()).unwrap_or_default();
                self.files_load(p);
            }
            _ => {}
        }
        let Some(e) = entry else { return };
        let full = join(&path, &e.name);
        match what {
            "open" => {
                if e.dir {
                    self.files_load(full);
                } else {
                    let ext = e.name.rsplit_once('.').map(|(_, x)| x.to_lowercase()).unwrap_or_default();
                    if TEXT_EXT.contains(&ext.as_str()) && e.size <= 2 * 1024 * 1024 {
                        self.edit(full);
                    } else if crate::platform::CAN_TRANSFER && !self.kiosk {
                        self.download(self.path(&format!("/files/download?path={}", enc(&full))), e.name.clone());
                    } else {
                        self.ui(|ui| ui.global::<Files>().set_error("This file can't be opened here. Download it with the BlockHost app on your computer.".into()));
                    }
                }
            }
            "toggle" => {
                {
                    let mut st = self.st.lock().unwrap();
                    if !st.selected.remove(&e.name) {
                        st.selected.insert(e.name.clone());
                    }
                }
                self.push_files();
            }
            "download" => self.download(self.path(&format!("/files/download?path={}", enc(&full))), e.name.clone()),
            "extract" => {
                let Some(client) = self.client() else { return };
                let url = self.path("/files/extract");
                let c = self.clone();
                self.ui(|ui| {
                    let f = ui.global::<Files>();
                    f.set_job_title("Extract".into());
                    f.set_job_status("running".into());
                    f.set_job_log(SharedString::new());
                });
                self.spawn(async move {
                    match client.post::<Job, _>(&url, &json!({"path": full})).await {
                        Ok(j) => {
                            c.ui(|ui| ui.global::<Files>().set_modal("extract".into()));
                            c.poll_job(j.id, "Extract".into(), JobFor::Extract);
                        }
                        Err(e) => {
                            let m = e.msg.clone();
                            c.ui(move |ui| ui.global::<Files>().set_error(m.into()));
                        }
                    }
                });
            }
            "rename" => {
                self.st.lock().unwrap().modal_target = vec![full];
                let n = e.name.clone();
                self.ui(move |ui| {
                    let f = ui.global::<Files>();
                    f.set_modal_input(n.into());
                    f.set_modal_error(SharedString::new());
                    f.set_modal("rename".into());
                });
            }
            "delete" => self.ask_delete(vec![full]),
            _ => {}
        }
    }

    fn ask_delete(self: &C, paths: Vec<String>) {
        let text = if paths.len() == 1 {
            format!("Permanently delete {}? Folders are deleted with everything inside them.", paths[0])
        } else {
            format!("Permanently delete {} items? Folders are deleted with everything inside them.", paths.len())
        };
        self.st.lock().unwrap().modal_target = paths;
        self.ui(move |ui| {
            let f = ui.global::<Files>();
            f.set_modal_text(text.into());
            f.set_modal("delete".into());
        });
    }

    pub fn ask_delete_selected(self: &C) {
        let paths: Vec<String> = {
            let st = self.st.lock().unwrap();
            let mut v: Vec<String> = st.selected.iter().map(|n| join(&st.files_path, n)).collect();
            v.sort();
            v
        };
        if !paths.is_empty() {
            self.ask_delete(paths);
        }
    }

    pub fn ask_mkdir(self: &C) {
        self.ui(|ui| {
            let f = ui.global::<Files>();
            f.set_modal_input(SharedString::new());
            f.set_modal_error(SharedString::new());
            f.set_modal("mkdir".into());
        });
    }

    fn edit(self: &C, path: String) {
        let Some(client) = self.client() else { return };
        let url = self.path(&format!("/files/content?path={}", enc(&path)));
        let c = self.clone();
        self.spawn(async move {
            match client.get::<Value>(&url).await {
                Ok(v) => {
                    let content = v.get("content").and_then(|c| c.as_str()).unwrap_or("").to_string();
                    {
                        let mut st = c.st.lock().unwrap();
                        st.editor_path = path.clone();
                        st.editor_text = content.clone();
                        st.editor_orig = content.clone();
                    }
                    c.ui(move |ui| {
                        let f = ui.global::<Files>();
                        f.set_editor_path(path.into());
                        f.set_editor_text(content.into());
                        f.set_editor_dirty(false);
                        f.set_editor_saving(false);
                        f.set_modal_error(SharedString::new());
                        f.set_modal("editor".into());
                    });
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Files>().set_error(m.into()));
                }
            }
        });
    }

    pub fn editor_edited(self: &C, text: String) {
        let dirty = {
            let mut st = self.st.lock().unwrap();
            st.editor_text = text;
            st.editor_text != st.editor_orig
        };
        if let Some(ui) = self.weak.upgrade() {
            ui.global::<Files>().set_editor_dirty(dirty);
        }
    }

    pub fn save_editor(self: &C) {
        let Some(client) = self.client() else { return };
        let (path, text) = {
            let st = self.st.lock().unwrap();
            (st.editor_path.clone(), st.editor_text.clone())
        };
        let url = self.path(&format!("/files/content?path={}", enc(&path)));
        self.ui(|ui| ui.global::<Files>().set_editor_saving(true));
        let c = self.clone();
        self.spawn(async move {
            let r = client.put::<Value, _>(&url, &json!({"content": text})).await;
            match r {
                Ok(_) => {
                    let dirty = {
                        let mut st = c.st.lock().unwrap();
                        st.editor_orig = text;
                        st.editor_text != st.editor_orig
                    };
                    c.ui(move |ui| {
                        let f = ui.global::<Files>();
                        f.set_editor_saving(false);
                        f.set_editor_dirty(dirty);
                        f.set_modal_error(SharedString::new());
                    });
                    let p = c.st.lock().unwrap().files_path.clone();
                    c.files_load(p);
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| {
                        let f = ui.global::<Files>();
                        f.set_editor_saving(false);
                        f.set_modal_error(m.into());
                    });
                }
            }
        });
    }

    pub fn close_modal(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let f = ui.global::<Files>();
        if f.get_modal() == "editor" && f.get_editor_dirty() {
            f.set_modal("discard".into());
        } else {
            f.set_modal(SharedString::new());
        }
    }

    pub fn files_confirm(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let f = ui.global::<Files>();
        let modal = f.get_modal().to_string();
        let input = f.get_modal_input().trim().to_string();
        let Some(client) = self.client() else { return };
        let (path, targets) = {
            let st = self.st.lock().unwrap();
            (st.files_path.clone(), st.modal_target.clone())
        };
        let c = self.clone();
        let base = self.sv_path();
        self.spawn(async move {
            let r = match modal.as_str() {
                "rename" => {
                    client
                        .post::<Value, _>(&format!("{base}/files/rename"), &json!({"from": targets.first().cloned().unwrap_or_default(), "to": join(&path, &input)}))
                        .await
                }
                "mkdir" => client.post::<Value, _>(&format!("{base}/files/mkdir"), &json!({"path": join(&path, &input)})).await,
                "delete" => client.post::<Value, _>(&format!("{base}/files/delete"), &json!({"paths": targets})).await,
                _ => return,
            };
            match r {
                Ok(_) => {
                    c.ui(|ui| ui.global::<Files>().set_modal(SharedString::new()));
                    c.files_load(path);
                }
                Err(e) => {
                    let m = e.msg.clone();
                    let del = modal == "delete";
                    c.ui(move |ui| {
                        let f = ui.global::<Files>();
                        if del {
                            f.set_modal(SharedString::new());
                            f.set_error(m.into());
                        } else {
                            f.set_modal_error(m.into());
                        }
                    });
                }
            }
        });
    }

    pub fn download(self: &C, url: String, name: String) {
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            let Some(dest) = crate::platform::save_dialog(&name).await else { return };
            c.toast(format!("Downloading {name}..."));
            let c2 = c.clone();
            let n2 = name.clone();
            let mut last = std::time::Instant::now();
            let r = client
                .download(&url, &dest, move |b| {
                    if last.elapsed() > Duration::from_millis(500) {
                        last = std::time::Instant::now();
                        let t = format!("Downloading {n2}... {}", fmt::bytes(b as f64, 1));
                        c2.ui(move |ui| ui.global::<Shell>().set_toast(t.into()));
                    }
                })
                .await;
            crate::platform::finish_save(&dest, r.is_ok());
            match r {
                Ok(_) if crate::platform::phone() => c.toast(format!("{name} is ready. Choose where to keep it.")),
                Ok(n) => c.toast(format!("Saved {name} ({})", fmt::bytes(n as f64, 1))),
                Err(e) => c.toast(format!("Download failed: {}", e.msg)),
            }
        });
    }

    pub fn upload_pick(self: &C) {
        let c = self.clone();
        self.spawn(async move {
            for p in crate::platform::open_dialog().await {
                c.queue_upload(p);
            }
        });
    }

    pub fn queue_upload(self: &C, file: std::path::PathBuf) {
        let (sid, dir) = {
            let st = self.st.lock().unwrap();
            if st.page != "server" || st.tab != "files" {
                return;
            }
            (st.sid.clone(), st.files_path.clone())
        };
        if file.is_dir() {
            self.ui(|ui| ui.global::<Files>().set_error("Folders can't be uploaded. Zip the folder, upload it and extract it here.".into()));
            return;
        }
        let tx = {
            let mut guard = self.upload_tx.lock().unwrap();
            if guard.is_none() {
                let (tx, mut rx) = tokio::sync::mpsc::unbounded_channel::<(String, String, std::path::PathBuf)>();
                let c = self.clone();
                self.spawn(async move {
                    while let Some((sid, dir, file)) = rx.recv().await {
                        crate::platform::keep_awake(true);
                        c.upload_one(sid, dir, file).await;
                        crate::platform::keep_awake(false);
                    }
                });
                *guard = Some(tx);
            }
            guard.as_ref().unwrap().clone()
        };
        let name = file.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_default();
        let total = std::fs::metadata(&file).map(|m| m.len()).unwrap_or(0);
        self.st.lock().unwrap().uploads.push((name, 0, total, String::new(), false));
        self.push_files();
        let _ = tx.send((sid, dir, file));
    }

    async fn upload_one(self: &C, sid: String, dir: String, file: std::path::PathBuf) {
        use tokio::io::{AsyncReadExt, AsyncSeekExt};
        let Some(client) = self.client() else { return };
        let name = file.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_default();
        let set = |c: &C, sent: u64, err: String, done: bool| {
            let mut st = c.st.lock().unwrap();
            if let Some(u) = st.uploads.iter_mut().find(|u| u.0 == name && !u.4 && u.3.is_empty()) {
                u.1 = sent;
                u.3 = err;
                u.4 = done;
            }
        };
        let remote = join(&dir, &name);
        let url = format!("/api/servers/{sid}/files/upload?path={}", enc(&remote));
        let result: Result<(), String> = async {
            let mut f = tokio::fs::File::open(&file).await.map_err(|e| e.to_string())?;
            let total = f.metadata().await.map_err(|e| e.to_string())?.len();
            let mut offset = 0u64;
            loop {
                let n = (total - offset).min(8 * 1024 * 1024) as usize;
                let mut buf = vec![0u8; n];
                f.seek(std::io::SeekFrom::Start(offset)).await.map_err(|e| e.to_string())?;
                f.read_exact(&mut buf).await.map_err(|e| e.to_string())?;
                let v = client.upload_chunk(&url, offset, total, buf).await.map_err(|e| e.msg)?;
                offset = v.get("received").and_then(|r| r.as_u64()).unwrap_or(offset + n as u64);
                set(self, offset, String::new(), false);
                self.push_files();
                if offset >= total {
                    return Ok(());
                }
            }
        }
        .await;
        match result {
            Ok(()) => set(self, u64::MAX, String::new(), true),
            Err(e) => set(self, 0, e, false),
        }
        {
            let mut st = self.st.lock().unwrap();
            for u in st.uploads.iter_mut().filter(|u| u.4 && u.1 == u64::MAX) {
                u.1 = u.2;
            }
        }
        let (cur, cur_sid) = {
            let st = self.st.lock().unwrap();
            (st.files_path.clone(), st.sid.clone())
        };
        if cur == dir && cur_sid == sid {
            self.files_load(cur);
        }
        let c = self.clone();
        self.spawn(async move {
            tokio::time::sleep(Duration::from_secs(3)).await;
            c.st.lock().unwrap().uploads.retain(|u| !u.4);
            c.push_files();
        });
    }

    #[cfg(windows)]
    pub fn set_dragging(&self, on: bool) {
        self.ui(move |ui| ui.global::<Files>().set_dragging(on));
    }

    pub fn backups_open(self: &C) {
        self.st.lock().unwrap().saved_sched = Schedule { enabled: false, interval_hours: -1, keep: -1 };
        self.ui(|ui| {
            let b = ui.global::<Backups>();
            b.set_has_job(false);
            b.set_error(SharedString::new());
            b.set_modal(SharedString::new());
            b.set_items(model(Vec::new()));
        });
        self.backups_reload();
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            if let Ok(jobs) = client.get::<Vec<Job>>(&format!("{base}/jobs")).await {
                if let Some(j) = jobs.into_iter().find(|j| j.status == "running" && (j.kind == "backup" || j.kind == "restore")) {
                    c.poll_job(j.id, j.title, JobFor::Backups);
                }
            }
        });
    }

    pub fn backups_reload(self: &C) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            let (bu, su) = (format!("{base}/backups"), format!("{base}/backups/schedule"));
            let (b, s) = tokio::join!(client.get::<Vec<Backup>>(&bu), client.get::<Schedule>(&su));
            match (b, s) {
                (Ok(b), Ok(s)) => {
                    {
                        let mut st = c.st.lock().unwrap();
                        let dirty = st.sched != st.saved_sched;
                        if !dirty || st.saved_sched.interval_hours < 0 {
                            st.sched = s.clone();
                            st.saved_sched = s;
                        }
                    }
                    c.ui(move |ui| {
                        let items: Vec<BackupItem> = b
                            .iter()
                            .map(|x| BackupItem { name: x.name.clone().into(), label: fmt::backup_label(&x.name).into(), size: fmt::bytes(x.size as f64, 1).into() })
                            .collect();
                        ui.global::<Backups>().set_items(model(items));
                    });
                    c.push_sched();
                }
                (Err(e), _) | (_, Err(e)) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Backups>().set_error(m.into()));
                }
            }
        });
    }

    fn push_sched(&self) {
        let (s, dirty) = {
            let st = self.st.lock().unwrap();
            (st.sched.clone(), st.sched != st.saved_sched)
        };
        self.ui(move |ui| {
            let b = ui.global::<Backups>();
            b.set_sched_enabled(s.enabled);
            b.set_interval_index(INTERVALS.iter().position(|v| *v == s.interval_hours).map(|i| i as i32).unwrap_or(4));
            b.set_keep_index(KEEPS.iter().position(|v| *v == s.keep).map(|i| i as i32).unwrap_or(0));
            b.set_dirty(dirty);
        });
    }

    pub fn sched_set(self: &C, what: &str, v: i32) {
        {
            let mut st = self.st.lock().unwrap();
            match what {
                "enabled" => st.sched.enabled = v != 0,
                "interval" => st.sched.interval_hours = INTERVALS[v.clamp(0, 6) as usize],
                _ => st.sched.keep = KEEPS[v.clamp(0, 6) as usize],
            }
        }
        self.push_sched();
    }

    pub fn save_schedule(self: &C) {
        let Some(client) = self.client() else { return };
        let s = self.st.lock().unwrap().sched.clone();
        let base = self.sv_path();
        self.ui(|ui| {
            ui.global::<Backups>().set_saving(true);
            ui.global::<Backups>().set_error(SharedString::new());
        });
        let c = self.clone();
        self.spawn(async move {
            match client.put::<Schedule, _>(&format!("{base}/backups/schedule"), &s).await {
                Ok(s) => {
                    let mut st = c.st.lock().unwrap();
                    st.sched = s.clone();
                    st.saved_sched = s;
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Backups>().set_error(m.into()));
                }
            }
            c.ui(|ui| ui.global::<Backups>().set_saving(false));
            c.push_sched();
        });
    }

    pub fn backup_now(self: &C) {
        self.activity();
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        self.ui(|ui| ui.global::<Backups>().set_error(SharedString::new()));
        let c = self.clone();
        self.spawn(async move {
            match client.post_empty::<Job>(&format!("{base}/backups")).await {
                Ok(j) => c.poll_job(j.id, "Backup".into(), JobFor::Backups),
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Backups>().set_error(m.into()));
                }
            }
        });
    }

    pub fn backup_ask(self: &C, what: &str, name: String) {
        self.st.lock().unwrap().backup_target = name.clone();
        let label = fmt::backup_label(&name);
        let w = what.to_string();
        self.ui(move |ui| {
            let b = ui.global::<Backups>();
            b.set_modal_label(label.into());
            b.set_modal(w.into());
        });
    }

    pub fn backup_confirm(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let modal = ui.global::<Backups>().get_modal().to_string();
        ui.global::<Backups>().set_modal(SharedString::new());
        let Some(client) = self.client() else { return };
        let name = self.st.lock().unwrap().backup_target.clone();
        let base = self.sv_path();
        let c = self.clone();
        self.spawn(async move {
            let url = format!("{base}/backups/{}", enc(&name));
            if modal == "restore" {
                match client.post_empty::<Job>(&format!("{url}/restore")).await {
                    Ok(j) => c.poll_job(j.id, "Restore".into(), JobFor::Backups),
                    Err(e) => {
                        let m = e.msg.clone();
                        c.ui(move |ui| ui.global::<Backups>().set_error(m.into()));
                    }
                }
            } else {
                match client.delete(&url).await {
                    Ok(_) => c.backups_reload(),
                    Err(e) => {
                        let m = e.msg.clone();
                        c.ui(move |ui| ui.global::<Backups>().set_error(m.into()));
                    }
                }
            }
        });
    }

    pub fn backup_download(self: &C, name: String) {
        let url = self.path(&format!("/backups/{}", enc(&name)));
        self.download(url, name);
    }

    pub fn srvset_open(self: &C) {
        let (sv, mem) = {
            let st = self.st.lock().unwrap();
            (st.servers.iter().find(|s| s.id == st.sid).cloned(), st.mem_total.max(1024))
        };
        let Some(sv) = sv else { return };
        let max = fmt::max_ram(mem);
        let safe = fmt::safe_ram(mem);
        self.ui(move |ui| {
            let g = ui.global::<SrvSet>();
            g.set_name(sv.name.clone().into());
            g.set_ram(sv.ram_mb as f32);
            g.set_max_ram(max.max(sv.ram_mb) as i32);
            g.set_ram_text(fmt::mb(sv.ram_mb).into());
            g.set_warn_text(fmt::ram_warn(sv.ram_mb, safe).into());
            g.set_port(sv.port.to_string().into());
            g.set_general_dirty(false);
            g.set_general_saved(false);
            g.set_general_error(SharedString::new());
            g.set_props_error(SharedString::new());
            g.set_props_saved(false);
            g.set_list_error(SharedString::new());
            g.set_pregen_error(SharedString::new());
            g.set_has_job(false);
            g.set_show_all(false);
            g.set_new_wl(SharedString::new());
            g.set_new_op(SharedString::new());
        });
        self.load_props();
        self.load_lists();
        self.ui(|ui| {
            let g = ui.global::<SrvSet>();
            g.set_pub_loaded(false);
            g.set_pub_busy(false);
            g.set_pub_state(SharedString::new());
            g.set_pub_error(SharedString::new());
            g.set_cross_loaded(false);
            g.set_cross_enabled(false);
            g.set_cross_error(SharedString::new());
            g.set_cross_has_job(false);
        });
        self.load_public();
        self.load_crossplay();
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            if let Ok(jobs) = client.get::<Vec<Job>>(&format!("{base}/jobs")).await {
                for j in jobs.into_iter().filter(|j| j.status == "running") {
                    match j.kind.as_str() {
                        "pregen" => c.poll_job(j.id, j.title, JobFor::Pregen),
                        "crossplay" => c.poll_job(j.id, j.title, JobFor::Crossplay),
                        _ => {}
                    }
                }
            }
        });
    }

    fn load_public(self: &C) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            loop {
                match client.get::<PublicStatus>(&format!("{base}/public")).await {
                    Ok(p) => {
                        let working = p.state == "working";
                        c.push_public(p);
                        if !working {
                            break;
                        }
                    }
                    Err(e) => {
                        let m = e.msg;
                        c.ui(move |ui| ui.global::<SrvSet>().set_pub_error(m.into()));
                        break;
                    }
                }
                tokio::time::sleep(Duration::from_secs(3)).await;
            }
        });
    }

    fn push_public(&self, p: PublicStatus) {
        self.ui(move |ui| {
            let g = ui.global::<SrvSet>();
            let host = if p.hostname.is_empty() { p.external_ip.clone() } else { p.hostname.clone() };
            let host_only = if p.shared { String::new() } else { host.clone() };
            let address = if host.is_empty() {
                "Port open".to_string()
            } else if p.port == 25565 {
                host
            } else {
                format!("{host}:{}", p.port)
            };
            let local = if p.local_ip.is_empty() { "this server".to_string() } else { p.local_ip.clone() };
            g.set_pub_loaded(true);
            g.set_pub_enabled(p.enabled);
            g.set_pub_state(p.state.clone().into());
            g.set_pub_address(address.into());
            g.set_pub_external(p.external_ip.clone().into());
            g.set_pub_shared(p.shared);
            g.set_pub_note(p.error.clone().into());
            g.set_pub_bedrock_ok(p.bedrock_ok);
            g.set_pub_local(local.clone().into());
            let shown = if p.state == "open" && !host_only.is_empty() { host_only.clone() } else if p.local_ip.is_empty() { "this server".to_string() } else { p.local_ip.clone() };
            g.set_cross_address(shown.into());
            g.set_pub_manual(format!("To do it by hand, open your router's settings and forward TCP port {} to {}.", p.port, local).into());
        });
    }

    pub fn public_action(self: &C, enable: Option<bool>) {
        self.activity();
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.ui(|ui| {
            let g = ui.global::<SrvSet>();
            g.set_pub_busy(true);
            g.set_pub_error(SharedString::new());
        });
        self.page_spawn(async move {
            let r = match enable {
                Some(on) => client.put::<PublicStatus, _>(&format!("{base}/public"), &json!({"enabled": on})).await,
                None => client.post_empty::<PublicStatus>(&format!("{base}/public/check")).await,
            };
            match r {
                Ok(p) => c.push_public(p),
                Err(e) => {
                    let m = e.msg;
                    c.ui(move |ui| ui.global::<SrvSet>().set_pub_error(m.into()));
                }
            }
            c.ui(|ui| ui.global::<SrvSet>().set_pub_busy(false));
        });
    }

    fn load_props(self: &C) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            match client.get::<Vec<Property>>(&format!("{base}/properties")).await {
                Ok(p) => {
                    {
                        let mut st = c.st.lock().unwrap();
                        st.values = p.iter().filter(|x| !x.managed).map(|x| (x.key.clone(), x.value.clone())).collect();
                        st.original = st.values.clone();
                        st.props = p;
                    }
                    c.push_props();
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<SrvSet>().set_props_error(m.into()));
                }
            }
        });
    }

    fn push_props(&self) {
        let (props, values) = {
            let st = self.st.lock().unwrap();
            (st.props.clone(), st.values.clone())
        };
        self.ui(move |ui| {
            let fields: Vec<PropField> = FIELDS.iter().map(|f| prop_field(f, &values)).collect();
            let mut rows: Vec<FieldRow> = Vec::new();
            let mut pend: Vec<PropField> = Vec::new();
            for f in &fields {
                if f.wide {
                    rows.push(FieldRow { a: f.clone(), b: PropField::default(), has_b: false });
                } else {
                    pend.push(f.clone());
                    if pend.len() == 2 {
                        rows.push(FieldRow { a: pend[0].clone(), b: pend[1].clone(), has_b: true });
                        pend.clear();
                    }
                }
            }
            if let Some(a) = pend.pop() {
                rows.push(FieldRow { a, b: PropField::default(), has_b: false });
            }
            let others: Vec<PropRow> = props
                .iter()
                .filter(|p| !FIELDS.iter().any(|f| f.0 == p.key))
                .map(|p| PropRow {
                    key: p.key.clone().into(),
                    value: values.get(&p.key).cloned().unwrap_or(p.value.clone()).into(),
                    managed: p.managed,
                    shown: if p.key == "rcon.password" { "hidden".into() } else { p.value.clone().into() },
                })
                .collect();
            let g = ui.global::<SrvSet>();
            g.set_fields(model(fields));
            g.set_field_rows(model(rows));
            g.set_others(model(others));
            g.set_changed_count(0);
        });
    }

    pub fn set_field(self: &C, key: String, value: String) {
        let (count, kind) = {
            let mut st = self.st.lock().unwrap();
            st.values.insert(key.clone(), value.clone());
            let count = st.values.iter().filter(|(k, v)| st.original.get(*k) != Some(*v)).count();
            (count, FIELDS.iter().find(|f| f.0 == key).map(|f| f.2).unwrap_or("text"))
        };
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<SrvSet>();
        g.set_changed_count(count as i32);
        g.set_props_saved(false);
        if kind == "bool" || kind == "select" {
            let values: HashMap<String, String> = self.st.lock().unwrap().values.clone();
            let fields = g.get_fields();
            for i in 0..fields.row_count() {
                if fields.row_data(i).map(|f| f.key == key.as_str()).unwrap_or(false) {
                    let f = FIELDS.iter().find(|f| f.0 == key).unwrap();
                    fields.set_row_data(i, prop_field(f, &values));
                }
            }
            let rows = g.get_field_rows();
            for i in 0..rows.row_count() {
                if let Some(mut r) = rows.row_data(i) {
                    let f = FIELDS.iter().find(|f| f.0 == key).unwrap();
                    if r.a.key == key.as_str() {
                        r.a = prop_field(f, &values);
                        rows.set_row_data(i, r);
                    } else if r.has_b && r.b.key == key.as_str() {
                        r.b = prop_field(f, &values);
                        rows.set_row_data(i, r);
                    }
                }
            }
        }
    }

    pub fn reset_props(self: &C) {
        {
            let mut st = self.st.lock().unwrap();
            st.values = st.original.clone();
        }
        self.push_props();
    }

    pub fn save_props(self: &C) {
        let Some(client) = self.client() else { return };
        let body: HashMap<String, String> = {
            let st = self.st.lock().unwrap();
            st.values.iter().filter(|(k, v)| st.original.get(*k) != Some(*v)).map(|(k, v)| (k.clone(), v.clone())).collect()
        };
        let base = self.sv_path();
        self.ui(|ui| ui.global::<SrvSet>().set_props_error(SharedString::new()));
        let c = self.clone();
        self.spawn(async move {
            match client.put::<Vec<Property>, _>(&format!("{base}/properties"), &body).await {
                Ok(_) => {
                    c.load_props();
                    c.ui(|ui| ui.global::<SrvSet>().set_props_saved(true));
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<SrvSet>().set_props_error(m.into()));
                }
            }
        });
    }

    pub fn general_edited(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<SrvSet>();
        let (sv, mem) = {
            let st = self.st.lock().unwrap();
            (st.servers.iter().find(|s| s.id == st.sid).cloned(), st.mem_total.max(1024))
        };
        let Some(sv) = sv else { return };
        let ram = (g.get_ram().round() as i64 / 256 * 256).max(512);
        g.set_ram_text(fmt::mb(ram).into());
        g.set_warn_text(fmt::ram_warn(ram, fmt::safe_ram(mem)).into());
        let port = g.get_port().trim().parse::<i64>().unwrap_or(-1);
        g.set_general_dirty(g.get_name() != sv.name.as_str() || ram != sv.ram_mb || port != sv.port);
        g.set_general_saved(false);
    }

    pub fn save_general(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<SrvSet>();
        let Some(sv) = ({
            let st = self.st.lock().unwrap();
            st.servers.iter().find(|s| s.id == st.sid).cloned()
        }) else {
            return;
        };
        let mut body = serde_json::Map::new();
        let name = g.get_name().to_string();
        let ram = (g.get_ram().round() as i64 / 256 * 256).max(512);
        let port = g.get_port().trim().parse::<i64>().unwrap_or(0);
        if name != sv.name {
            body.insert("name".into(), json!(name));
        }
        if ram != sv.ram_mb {
            body.insert("ramMB".into(), json!(ram));
        }
        if port != sv.port {
            body.insert("port".into(), json!(port));
        }
        g.set_general_error(SharedString::new());
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.spawn(async move {
            match client.patch::<Server, _>(&base, &Value::Object(body)).await {
                Ok(s) => {
                    c.upsert(s);
                    c.push_servers();
                    c.ui(|ui| {
                        let g = ui.global::<SrvSet>();
                        g.set_general_saved(true);
                        g.set_general_dirty(false);
                    });
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<SrvSet>().set_general_error(m.into()));
                }
            }
        });
    }

    fn load_lists(self: &C) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            let (wu, ou) = (format!("{base}/players/whitelist"), format!("{base}/players/ops"));
            let (w, o) = tokio::join!(client.get::<Vec<Player>>(&wu), client.get::<Vec<Player>>(&ou));
            match (w, o) {
                (Ok(w), Ok(o)) => c.ui(move |ui| {
                    let g = ui.global::<SrvSet>();
                    g.set_whitelist(players(&w));
                    g.set_ops(players(&o));
                }),
                (Err(e), _) | (_, Err(e)) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<SrvSet>().set_list_error(m.into()));
                }
            }
        });
    }

    pub fn change_player(self: &C, list: String, name: String, add: bool) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        self.ui(|ui| {
            let g = ui.global::<SrvSet>();
            g.set_list_error(SharedString::new());
            g.set_list_busy(true);
        });
        let c = self.clone();
        self.spawn(async move {
            let r = if add {
                client.post::<Vec<Player>, _>(&format!("{base}/players/{list}"), &json!({"name": name.trim()})).await
            } else {
                client.call::<Vec<Player>>(reqwest::Method::DELETE, &format!("{base}/players/{list}/{}", enc(&name)), None).await
            };
            c.ui(move |ui| {
                let g = ui.global::<SrvSet>();
                g.set_list_busy(false);
                match r {
                    Ok(p) => {
                        if list == "whitelist" {
                            g.set_whitelist(players(&p));
                            if add {
                                g.set_new_wl(SharedString::new());
                            }
                        } else {
                            g.set_ops(players(&p));
                            if add {
                                g.set_new_op(SharedString::new());
                            }
                        }
                    }
                    Err(e) => g.set_list_error(e.msg.into()),
                }
            });
        });
    }

    pub fn load_crossplay(self: &C) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            match client.get::<CrossplayStatus>(&format!("{base}/crossplay")).await {
                Ok(x) => c.ui(move |ui| {
                    let g = ui.global::<SrvSet>();
                    g.set_cross_loaded(true);
                    g.set_cross_available(x.available);
                    g.set_cross_enabled(x.enabled);
                    g.set_cross_port(x.port as i32);
                    g.set_cross_reason(x.reason.into());
                    g.set_cross_restart(x.needs_restart);
                }),
                Err(e) => {
                    let m = e.msg;
                    c.ui(move |ui| ui.global::<SrvSet>().set_cross_error(m.into()));
                }
            }
        });
    }

    pub fn set_crossplay(self: &C, on: bool) {
        self.activity();
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.ui(|ui| ui.global::<SrvSet>().set_cross_error(SharedString::new()));
        self.spawn(async move {
            match client.put::<Job, _>(&format!("{base}/crossplay"), &json!({"enabled": on})).await {
                Ok(j) => c.poll_job(j.id, j.title, JobFor::Crossplay),
                Err(e) => {
                    let m = e.msg;
                    c.ui(move |ui| {
                        let g = ui.global::<SrvSet>();
                        g.set_cross_error(m.into());
                        g.set_cross_enabled(!on);
                    });
                }
            }
        });
    }

    pub fn pregen(self: &C, cancel: bool) {
        let Some(ui) = self.weak.upgrade() else { return };
        let radius = RADII[ui.global::<SrvSet>().get_radius_index().clamp(0, 4) as usize];
        ui.global::<SrvSet>().set_pregen_error(SharedString::new());
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.spawn(async move {
            let r = if cancel {
                client.delete(&format!("{base}/pregen")).await.map(|_| None)
            } else {
                client.post::<Job, _>(&format!("{base}/pregen"), &json!({"radius": radius})).await.map(Some)
            };
            match r {
                Ok(Some(j)) => c.poll_job(j.id, "Pre-generate".into(), JobFor::Pregen),
                Ok(None) => {}
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<SrvSet>().set_pregen_error(m.into()));
                }
            }
        });
    }

    pub fn open_settings(self: &C) {
        self.ui(|ui| {
            let s = ui.global::<Sys>();
            for f in [
                Sys::set_msg_load,
                Sys::set_msg_host,
                Sys::set_msg_tz,
                Sys::set_msg_display,
                Sys::set_msg_browser,
                Sys::set_msg_ssh,
                Sys::set_msg_samba,
                Sys::set_msg_update,
                Sys::set_msg_power,
                Sys::set_msg_pw,
                Sys::set_msg_tokens,
                Sys::set_msg_wifi,
            ] {
                f(&s, msg(true, ""));
            }
            s.set_modal(SharedString::new());
            let w = ui.global::<Wifi>();
            w.set_error(SharedString::new());
            w.set_ok_text(SharedString::new());
            crate::ddns::clear(ui);
        });
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.page_spawn(async move {
            match client.get::<SystemSettings>("/api/system/settings").await {
                Ok(s) => {
                    c.st.lock().unwrap().sys = Some(s);
                    c.push_sys(true);
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Sys>().set_msg_load(msg(false, m)));
                    c.fail(&e);
                }
            }
            if let Ok(t) = client.get::<Vec<String>>("/api/system/timezones").await {
                c.st.lock().unwrap().timezones = t;
                c.push_sys(true);
            }
            c.load_tokens().await;
            c.load_update().await;
            c.load_ddns().await;
            c.load_offsite().await;
        });
        if crate::platform::phone() {
            self.alerts_reset();
            self.push_route(true);
            let c = self.clone();
            self.page_spawn(async move { c.load_alerts().await });
        }
        self.ui(|ui| ui.global::<Wifi>().set_networks(model(Vec::<WifiItem>::new())));
        self.wifi_refresh(false);
        self.ui(|ui| {
            let t = ui.global::<Ts>();
            t.set_loaded(false);
            t.set_busy(false);
            t.set_error(SharedString::new());
            t.set_msg(msg(true, ""));
        });
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.page_spawn(async move {
            loop {
                let wait = match client.get::<TailscaleStatus>("/api/system/tailscale").await {
                    Ok(t) => {
                        let fast = t.enabled && t.state != "running";
                        c.push_ts(t);
                        if fast { 2 } else { 15 }
                    }
                    Err(_) => 30,
                };
                tokio::time::sleep(std::time::Duration::from_secs(wait)).await;
            }
        });
    }

    async fn load_update(self: &C) {
        let Some(client) = self.client() else { return };
        let mut r = client.get::<UpdateStatus>("/api/system/blockhost-update").await;
        if matches!(&r, Ok(u) if u.checked.is_none()) {
            r = client.post_empty::<UpdateStatus>("/api/system/blockhost-update/check").await;
        }
        if let Ok(u) = r {
            self.push_update(u);
        }
    }

    fn push_update(self: &C, u: UpdateStatus) {
        let was = std::mem::replace(&mut self.st.lock().unwrap().app_beta, u.beta);
        if u.beta && !was {
            self.app_check_now(false);
        }
        self.ui(move |ui| {
            let g = ui.global::<Upd>();
            g.set_loaded(true);
            g.set_current(u.current.into());
            let l = u.latest.unwrap_or_default();
            g.set_latest(l.version.into());
            g.set_url(l.url.into());
            g.set_prerelease(l.prerelease);
            g.set_available(u.available);
            g.set_beta(u.beta);
            g.set_can_apply(u.can_apply);
            g.set_error(u.error.into());
            let su = u.setup.unwrap_or_default();
            let left = su.pending.len();
            let now = if su.running.is_empty() { su.pending.first().cloned().unwrap_or_default() } else { su.running };
            let text = if left == 0 || !su.error.is_empty() { String::new() } else { format!("Finishing system setup ({left} left): {now}...") };
            g.set_setup_text(text.into());
            g.set_setup_error(if su.error.is_empty() { String::new() } else { format!("A system setup step failed and will be retried in 30 minutes. {}", su.error) }.into());
        });
    }

    pub fn update_action(self: &C, what: &'static str) {
        self.activity();
        let Some(client) = self.client() else { return };
        self.ui(|ui| {
            let g = ui.global::<Upd>();
            g.set_busy(true);
            g.set_msg(msg(true, ""));
        });
        let c = self.clone();
        self.spawn(async move {
            let r = match what {
                "apply" => match client.post_empty::<Job>("/api/system/blockhost-update/apply").await {
                    Ok(j) => {
                        c.poll_job(j.id, "BlockHost update".into(), JobFor::BhUpdate);
                        Ok(None)
                    }
                    Err(e) => Err(e),
                },
                "beta-on" | "beta-off" => client.put::<UpdateStatus, _>("/api/system/blockhost-update/beta", &json!({"enabled": what == "beta-on"})).await.map(Some),
                _ => {
                    c.app_check_now(true);
                    client.post_empty::<UpdateStatus>("/api/system/blockhost-update/check").await.map(Some)
                }
            };
            match r {
                Ok(Some(u)) => c.push_update(u),
                Ok(None) => {}
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Upd>().set_msg(msg(false, m)));
                }
            }
            c.ui(|ui| ui.global::<Upd>().set_busy(false));
        });
    }

    pub fn update_notes(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let url = ui.global::<Upd>().get_url().to_string();
        if !url.is_empty() {
            self.open_url(&url);
        }
    }

    pub fn app_update_check(self: &C) {
        if !crate::selfupdate::supported() || self.kiosk || self.direct.is_some() {
            return;
        }
        self.ui(|ui| {
            let g = ui.global::<Upd>();
            g.set_app_supported(true);
            g.set_app_current(crate::selfupdate::current().into());
        });
        let c = self.clone();
        self.spawn(async move {
            loop {
                c.app_check_now(false);
                tokio::time::sleep(Duration::from_secs(3 * 3600)).await;
            }
        });
    }

    pub fn app_check_now(self: &C, manual: bool) {
        if !crate::selfupdate::supported() || self.kiosk || self.direct.is_some() {
            return;
        }
        let beta = {
            let mut st = self.st.lock().unwrap();
            if st.app_checking {
                return;
            }
            st.app_checking = true;
            st.app_beta
        };
        self.ui(|ui| {
            let g = ui.global::<Upd>();
            g.set_app_checking(true);
            g.set_app_error(SharedString::new());
        });
        let c = self.clone();
        self.spawn(async move {
            let r = crate::selfupdate::check(beta).await;
            c.st.lock().unwrap().app_checking = false;
            match r {
                Ok(Some(rel)) => {
                    let v = rel.version.clone();
                    let first = {
                        let mut st = c.st.lock().unwrap();
                        let first = st.app_release.as_ref().map(|r| r.version != v).unwrap_or(true);
                        st.app_release = Some(rel);
                        first
                    };
                    let shown = v.clone();
                    c.ui(move |ui| {
                        let g = ui.global::<Upd>();
                        g.set_app_checking(false);
                        g.set_app_checked(true);
                        g.set_app_latest(shown.into());
                    });
                    if first && !manual {
                        let place = if crate::platform::phone() { "See Settings > This app." } else { "Update it in Settings > Updates." };
                        c.toast(format!("BlockHost app {v} is available. {place}"));
                    }
                }
                Ok(None) => {
                    c.st.lock().unwrap().app_release = None;
                    c.ui(|ui| {
                        let g = ui.global::<Upd>();
                        g.set_app_checking(false);
                        g.set_app_checked(true);
                        g.set_app_latest(SharedString::new());
                    });
                }
                Err(e) => c.ui(move |ui| {
                    let g = ui.global::<Upd>();
                    g.set_app_checking(false);
                    if manual {
                        g.set_app_error(format!("Could not check for app updates: {e}").into());
                    }
                }),
            }
        });
    }

    pub fn app_update(self: &C) {
        let Some(rel) = self.st.lock().unwrap().app_release.clone() else { return };
        if crate::platform::phone() {
            self.open_url(&format!("https://github.com/innovateprogram/blockhost/releases/tag/v{}", rel.version));
            return;
        }
        self.ui(|ui| {
            let g = ui.global::<Upd>();
            g.set_app_busy(true);
            g.set_app_error(SharedString::new());
            g.set_app_status("Downloading...".into());
        });
        let c = self.clone();
        self.spawn(async move {
            let cp = c.clone();
            let r = crate::selfupdate::download(&rel, move |got, total| {
                let t = if total > 0 { format!("Downloading... {}%", got * 100 / total) } else { format!("Downloading... {} MB", got >> 20) };
                cp.ui(move |ui| ui.global::<Upd>().set_app_status(t.into()));
            })
            .await
            .and_then(|p| crate::selfupdate::run_installer(&p));
            match r {
                Ok(()) => {
                    c.ui(|ui| ui.global::<Upd>().set_app_status("Installing...".into()));
                    tokio::time::sleep(Duration::from_millis(500)).await;
                    let _ = slint::invoke_from_event_loop(|| {
                        let _ = slint::quit_event_loop();
                    });
                }
                Err(e) => c.ui(move |ui| {
                    let g = ui.global::<Upd>();
                    g.set_app_busy(false);
                    g.set_app_error(format!("Could not update the app: {e}").into());
                }),
            }
        });
    }

    fn push_ts(self: &C, t: TailscaleStatus) {
        self.learn_remote(&t);
        if crate::platform::phone() {
            self.push_route(false);
        }
        self.ui(move |ui| {
            let g = ui.global::<Ts>();
            g.set_loaded(true);
            g.set_installed(t.installed);
            g.set_enabled(t.enabled);
            g.set_state(t.state.into());
            g.set_auth_url(t.auth_url.into());
            g.set_ip(t.ip.into());
            g.set_name(t.name.into());
            g.set_account(t.account.into());
            g.set_error(t.error.into());
        });
    }

    pub fn ts_action(self: &C, what: &'static str) {
        self.activity();
        let Some(client) = self.client() else { return };
        self.ui(|ui| {
            let g = ui.global::<Ts>();
            g.set_busy(true);
            g.set_msg(msg(true, ""));
        });
        let c = self.clone();
        self.spawn(async move {
            let r = match what {
                "on" => client.put::<TailscaleStatus, _>("/api/system/tailscale", &json!({"enabled": true})).await,
                "off" => client.put::<TailscaleStatus, _>("/api/system/tailscale", &json!({"enabled": false})).await,
                _ => client.post_empty::<TailscaleStatus>("/api/system/tailscale/logout").await,
            };
            match r {
                Ok(t) => {
                    let done = match what {
                        "off" => "Tailscale turned off.",
                        "logout" => "Signed out of Tailscale.",
                        _ => "",
                    };
                    c.push_ts(t);
                    c.ui(move |ui| ui.global::<Ts>().set_msg(msg(true, done)));
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Ts>().set_msg(msg(false, m)));
                }
            }
            c.ui(|ui| ui.global::<Ts>().set_busy(false));
        });
    }

    pub fn ts_open_link(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let url = ui.global::<Ts>().get_auth_url().to_string();
        if !url.is_empty() {
            self.open_url(&url);
        }
    }

    async fn load_tokens(self: &C) {
        let Some(client) = self.client() else { return };
        if let Ok(t) = client.get::<Vec<Token>>("/api/tokens").await {
            c_tokens(self, t);
        }
    }

    pub fn push_sys(&self, reset: bool) {
        let (sys, tzs) = {
            let st = self.st.lock().unwrap();
            (st.sys.clone(), st.timezones.clone())
        };
        let Some(sys) = sys else { return };
        self.ui(move |ui| {
            let s = ui.global::<Sys>();
            let ro = !sys.root || !sys.systemd;
            s.set_loaded(true);
            s.set_read_only(ro);
            s.set_read_only_text(
                format!(
                    "The daemon is not running as root{}, so system settings below are read-only. On BlockHost OS they work normally.",
                    if !sys.systemd { " or systemd is missing" } else { "" }
                )
                .into(),
            );
            if reset {
                s.set_hostname(sys.hostname.clone().into());
            }
            s.set_saved_hostname(sys.hostname.clone().into());
            let mut list = tzs.clone();
            if !list.contains(&sys.timezone) && !sys.timezone.is_empty() {
                list.insert(0, sys.timezone.clone());
            }
            let idx = list.iter().position(|t| *t == sys.timezone).map(|i| i as i32).unwrap_or(-1);
            if reset || s.get_timezones().row_count() != list.len() {
                s.set_timezones(strings(list));
                s.set_tz_index(idx);
            }
            s.set_saved_tz_index(idx);
            s.set_display(sys.display.clone().into());
            s.set_browser(sys.browser);
            s.set_ssh_enabled(sys.ssh.enabled);
            s.set_ssh_available(sys.ssh.available);
            let port = if sys.ssh_port > 0 { sys.ssh_port as i32 } else { 22 };
            if reset || s.get_ssh_port() != port || s.get_ssh_port_text().is_empty() {
                s.set_ssh_port_text(port.to_string().into());
            }
            s.set_ssh_port(port);
            s.set_screen_state(sys.screen.state.clone().into());
            s.set_screen_log(sys.screen.log.clone().into());
            s.set_samba_enabled(sys.samba.enabled);
            s.set_samba_available(sys.samba.available);
            s.set_samba_user(sys.samba_user.clone().into());
            s.set_share_path(format!("\\\\{}\\minecraft", sys.hostname).into());
            s.set_reboot_required(sys.reboot_required);
            s.set_version(sys.version.clone().into());
            s.set_data_dir(sys.data_dir.clone().into());
            s.set_fingerprint(sys.fingerprint.clone().into());
        });
    }

    pub fn sys_run(self: &C, key: &'static str, method: reqwest::Method, path: String, body: Option<Value>, ok: String) {
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            let r = client.call::<Value>(method, &path, body).await;
            let m = match r {
                Ok(v) => {
                    if let Ok(s) = serde_json::from_value::<SystemSettings>(v.clone()) {
                        if !s.hostname.is_empty() {
                            c.st.lock().unwrap().sys = Some(s);
                            c.push_sys(key == "host");
                        }
                    }
                    msg(true, ok)
                }
                Err(e) => msg(false, e.msg),
            };
            c.ui(move |ui| {
                let s = ui.global::<Sys>();
                match key {
                    "host" => s.set_msg_host(m),
                    "tz" => s.set_msg_tz(m),
                    "display" => s.set_msg_display(m),
                    "browser" => s.set_msg_browser(m),
                    "ssh" => s.set_msg_ssh(m),
                    "samba" => s.set_msg_samba(m),
                    "pw" => {
                        if m.ok {
                            s.set_pw_current(SharedString::new());
                            s.set_pw_new(SharedString::new());
                            s.set_pw_confirm(SharedString::new());
                        }
                        s.set_msg_pw(m)
                    }
                    _ => {}
                }
            });
        });
    }

    pub fn sys_cb(self: &C, what: &str, arg: String) {
        self.activity();
        let Some(ui) = self.weak.upgrade() else { return };
        let s = ui.global::<Sys>();
        use reqwest::Method;
        match what {
            "hostname" => self.sys_run("host", Method::PUT, "/api/system/hostname".into(), Some(json!({"hostname": s.get_hostname().to_string()})), "Server name changed.".into()),
            "timezone" => {
                let tz = s.get_timezones().row_data(s.get_tz_index().max(0) as usize).map(|t| t.to_string()).unwrap_or_default();
                self.sys_run("tz", Method::PUT, "/api/system/timezone".into(), Some(json!({"timezone": tz})), "Timezone changed.".into())
            }
            "display" => {
                let label = if arg == "screen" { "With screen" } else { "Headless" };
                self.sys_run("display", Method::PUT, "/api/system/display".into(), Some(json!({"mode": arg})), format!("Display set to {label}."))
            }
            "browser" => {
                let on = arg == "on";
                self.sys_run(
                    "browser",
                    Method::PUT,
                    "/api/system/browser".into(),
                    Some(json!({"enabled": on})),
                    if on { "Browser access turned on." } else { "Browser access turned off." }.into(),
                )
            }
            "ssh" => {
                let on = arg == "on";
                let port = s.get_ssh_port();
                self.sys_run("ssh", Method::PUT, "/api/system/ssh".into(), Some(json!({"enabled": on, "port": port})), if on { format!("SSH turned on, port {port}.") } else { "SSH turned off.".into() })
            }
            "ssh-port" => match s.get_ssh_port_text().trim().parse::<i32>() {
                Ok(port) if (1..=65535).contains(&port) => {
                    let on = s.get_ssh_enabled();
                    self.sys_run("ssh", Method::PUT, "/api/system/ssh".into(), Some(json!({"enabled": on, "port": port})), format!("SSH port set to {port}."))
                }
                _ => s.set_msg_ssh(msg(false, "Enter a port between 1 and 65535.")),
            },
            "samba" => {
                if arg == "on" {
                    s.set_samba_password(SharedString::new());
                    s.set_modal("samba".into());
                } else {
                    self.sys_run("samba", Method::PUT, "/api/system/samba".into(), Some(json!({"enabled": false, "password": ""})), "File sharing turned off.".into())
                }
            }
            "samba-enable" => {
                let pw = s.get_samba_password().to_string();
                s.set_modal(SharedString::new());
                s.set_samba_password(SharedString::new());
                self.sys_run("samba", Method::PUT, "/api/system/samba".into(), Some(json!({"enabled": true, "password": pw})), "File sharing turned on.".into())
            }
            "password" => {
                if s.get_pw_new() != s.get_pw_confirm() {
                    s.set_msg_pw(msg(false, "The new passwords do not match."));
                    return;
                }
                self.sys_run(
                    "pw",
                    Method::PUT,
                    "/api/auth/password".into(),
                    Some(json!({"current": s.get_pw_current().to_string(), "new": s.get_pw_new().to_string()})),
                    "Password changed. Other browser sessions were logged out.".into(),
                )
            }
            "update" => {
                let Some(client) = self.client() else { return };
                let c = self.clone();
                self.spawn(async move {
                    match client.post_empty::<Job>("/api/system/update").await {
                        Ok(j) => c.poll_job(j.id, String::new(), JobFor::Update),
                        Err(e) => {
                            let m = e.msg.clone();
                            c.ui(move |ui| ui.global::<Sys>().set_msg_update(msg(false, m)));
                        }
                    }
                });
            }
            "ask-power" => {
                self.st.lock().unwrap().power = arg.clone();
                s.set_modal(arg.into());
            }
            "power" => {
                let action = self.st.lock().unwrap().power.clone();
                s.set_modal(SharedString::new());
                let Some(client) = self.client() else { return };
                let c = self.clone();
                self.spawn(async move {
                    match client.post_empty::<Value>(&format!("/api/system/{action}")).await {
                        Ok(_) => {
                            let t = if action == "reboot" {
                                "Restarting. The app reconnects when the server is back."
                            } else {
                                "Shutting down. You can close the app."
                            };
                            c.ui(move |ui| ui.global::<Sys>().set_powering_off(t.into()));
                        }
                        Err(e) => {
                            let m = e.msg.clone();
                            c.ui(move |ui| ui.global::<Sys>().set_msg_power(msg(false, m)));
                        }
                    }
                });
            }
            "ask-revoke" => {
                let name = self.st.lock().unwrap().tokens.iter().find(|t| t.id == arg).map(|t| t.name.clone()).unwrap_or_default();
                self.st.lock().unwrap().revoke = arg;
                s.set_modal_name(name.into());
                s.set_modal("revoke".into());
            }
            "revoke" => {
                s.set_modal(SharedString::new());
                let id = self.st.lock().unwrap().revoke.clone();
                let mine = self.st.lock().unwrap().token_id == id;
                let Some(client) = self.client() else { return };
                let c = self.clone();
                self.spawn(async move {
                    match client.delete(&format!("/api/tokens/{}", enc(&id))).await {
                        Ok(_) => {
                            if mine {
                                c.signed_out();
                                return;
                            }
                            let t: Vec<Token> = c.st.lock().unwrap().tokens.iter().filter(|t| t.id != id).cloned().collect();
                            c_tokens(&c, t);
                        }
                        Err(e) => {
                            let m = e.msg.clone();
                            c.ui(move |ui| ui.global::<Sys>().set_msg_tokens(msg(false, m)));
                        }
                    }
                });
            }
            _ => {}
        }
    }

    pub fn wifi_refresh(self: &C, scan: bool) {
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            if let Ok(w) = client.get::<WifiStatus>("/api/network/wifi").await {
                c.push_wifi_status(w);
            }
            if scan {
                c.wifi_scan();
            }
        });
    }

    fn push_wifi_status(&self, w: WifiStatus) {
        self.ui(move |ui| {
            let g = ui.global::<Wifi>();
            g.set_available(w.available);
            g.set_state(w.state.clone().into());
            g.set_ssid(w.ssid.clone().into());
            g.set_signal(w.signal as i32);
            g.set_address(w.addresses.first().cloned().unwrap_or_default().into());
            g.set_saved(strings(w.saved.clone()));
            g.set_online(w.state == "connected");
        });
    }

    pub fn wifi_scan(self: &C) {
        let Some(client) = self.client() else { return };
        self.ui(|ui| {
            let g = ui.global::<Wifi>();
            g.set_scanning(true);
            g.set_error(SharedString::new());
        });
        let c = self.clone();
        self.spawn(async move {
            let r = client.post_empty::<Vec<WifiNetwork>>("/api/network/wifi/scan").await;
            match r {
                Ok(n) => {
                    c.st.lock().unwrap().wifi_nets = n.clone();
                    c.ui(move |ui| {
                        let g = ui.global::<Wifi>();
                        g.set_scanning(false);
                        g.set_networks(model(n.iter().map(wifi_item).collect()));
                    });
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| {
                        let g = ui.global::<Wifi>();
                        g.set_scanning(false);
                        g.set_error(m.into());
                    });
                }
            }
        });
    }

    pub fn wifi_choose(self: &C, item: WifiItem) {
        self.activity();
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<Wifi>();
        g.set_error(SharedString::new());
        g.set_ok_text(SharedString::new());
        g.set_target(item.ssid.clone());
        g.set_password(SharedString::new());
        g.set_hidden(false);
        if item.security == "open" || item.saved {
            self.wifi_connect();
        } else {
            g.set_prompt(true);
        }
    }

    pub fn wifi_hidden(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<Wifi>();
        g.set_error(SharedString::new());
        g.set_target(SharedString::new());
        g.set_password(SharedString::new());
        g.set_hidden(true);
        g.set_prompt(true);
    }

    pub fn wifi_connect(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<Wifi>();
        let ssid = g.get_target().to_string();
        let password = g.get_password().to_string();
        let hidden = g.get_hidden();
        if ssid.is_empty() {
            return;
        }
        g.set_connecting(true);
        g.set_error(SharedString::new());
        g.set_state("connecting".into());
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            let r = client.post::<WifiStatus, _>("/api/network/wifi/connect", &json!({"ssid": ssid, "password": password, "hidden": hidden})).await;
            match r {
                Ok(w) => {
                    c.push_wifi_status(w);
                    let s2 = ssid.clone();
                    c.ui(move |ui| {
                        let g = ui.global::<Wifi>();
                        g.set_connecting(false);
                        g.set_prompt(false);
                        g.set_password(SharedString::new());
                        g.set_ok_text(format!("Connected to {s2}.").into());
                        ui.global::<Sys>().set_msg_wifi(msg(true, format!("Connected to {s2}.")));
                    });
                    let on_screen = c.weak_screen().await == "wifi";
                    if on_screen {
                        tokio::time::sleep(Duration::from_secs(1)).await;
                        c.wifi_done();
                    } else {
                        c.wifi_scan();
                    }
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| {
                        let g = ui.global::<Wifi>();
                        g.set_connecting(false);
                        g.set_error(m.into());
                    });
                    c.wifi_refresh(false);
                }
            }
        });
    }

    pub fn wifi_forget(self: &C, ssid: String) {
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            match client.post::<WifiStatus, _>("/api/network/wifi/forget", &json!({"ssid": ssid})).await {
                Ok(w) => c.push_wifi_status(w),
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Wifi>().set_error(m.into()));
                }
            }
        });
    }

    async fn weak_screen(&self) -> String {
        let (tx, rx) = tokio::sync::oneshot::channel();
        let _ = self.weak.upgrade_in_event_loop(move |ui| {
            let _ = tx.send(ui.global::<Shell>().get_screen().to_string());
        });
        rx.await.unwrap_or_default()
    }

    pub fn show_wifi_screen(self: &C, state: AuthState) {
        self.st.lock().unwrap().setup_done = state.setup_done;
        self.ui(|ui| {
            let g = ui.global::<Wifi>();
            g.set_error(SharedString::new());
            g.set_ok_text(SharedString::new());
            g.set_networks(model(Vec::new()));
            ui.global::<Shell>().set_screen("wifi".into());
        });
        self.wifi_refresh(true);
    }

    pub fn wifi_done(self: &C) {
        let c = self.clone();
        self.conn_spawn(async move {
            let Some(client) = c.client() else { return };
            match client.auth_state().await {
                Ok(s) => c.after_network(s),
                Err(_) => c.boot(),
            }
        });
    }

    pub fn open_terminal(self: &C) {
        let Some(client) = self.client() else { return };
        self.term.lock().unwrap().reset();
        self.term_dirty.store(true, Ordering::SeqCst);
        self.ui(|ui| ui.global::<Term>().set_status("connecting".into()));
        let (tx, mut rx) = tokio::sync::mpsc::unbounded_channel::<Vec<u8>>();
        *self.term_tx.lock().unwrap() = Some(tx);
        let c = self.clone();
        self.page_spawn(async move {
            let ws = match client.websocket("/api/terminal").await {
                Ok(ws) => ws,
                Err(e) => {
                    c.term.lock().unwrap().feed(format!("\x1b[31m{}\x1b[0m\r\n", e.msg).as_bytes());
                    c.term_dirty.store(true, Ordering::SeqCst);
                    c.ui(|ui| ui.global::<Term>().set_status("closed".into()));
                    if e.status == Some(401) {
                        c.signed_out();
                    }
                    return;
                }
            };
            let (mut w, mut r) = ws.split();
            c.ui(|ui| ui.global::<Term>().set_status("open".into()));
            let (cols, rows) = {
                let t = c.term.lock().unwrap();
                (t.screen.cols, t.screen.rows)
            };
            w.text(json!({"t": "resize", "cols": cols, "rows": rows}).to_string()).await;
            let mut lost = false;
            let mut ended = false;
            loop {
                tokio::select! {
                    _ = c.kick.notified() => {
                        lost = true;
                        break;
                    }
                    m = r.next() => match m {
                        Some(crate::api::WsMsg::Binary(b)) => {
                            let replies = {
                                let mut t = c.term.lock().unwrap();
                                t.feed(&b);
                                std::mem::take(&mut t.screen.replies)
                            };
                            c.term_dirty.store(true, Ordering::SeqCst);
                            if !replies.is_empty() {
                                w.binary(replies).await;
                            }
                        }
                        Some(crate::api::WsMsg::Text(t)) => {
                            if t.contains("\"exit\"") {
                                ended = true;
                                c.term.lock().unwrap().feed(b"\r\n\x1b[2m[session ended]\x1b[0m\r\n");
                                c.term_dirty.store(true, Ordering::SeqCst);
                            }
                        }
                        None => break,
                    },
                    d = rx.recv() => {
                        let Some(d) = d else { break };
                        if d.first() == Some(&0) && d.len() == 5 {
                            let cols = u16::from_be_bytes([d[1], d[2]]);
                            let rows = u16::from_be_bytes([d[3], d[4]]);
                            w.text(json!({"t": "resize", "cols": cols, "rows": rows}).to_string()).await;
                        } else if !w.binary(d).await {
                            break;
                        }
                    }
                }
            }
            c.ui(|ui| ui.global::<Term>().set_status("closed".into()));
            if crate::platform::phone() && (lost || !ended) {
                tokio::time::sleep(Duration::from_secs(1)).await;
                if c.st.lock().unwrap().page == "terminal" {
                    c.ui(|ui| ui.global::<Term>().invoke_reconnect());
                }
            }
        });
    }

    pub fn term_resized(self: &C, cols: i32, rows: i32) {
        {
            let mut t = self.term.lock().unwrap();
            t.screen.resize(cols as usize, rows as usize);
        }
        self.term_dirty.store(true, Ordering::SeqCst);
        self.ui(move |ui| {
            let t = ui.global::<Term>();
            t.set_cols(cols);
            t.set_rows_count(rows);
        });
        if let Some(tx) = self.term_tx.lock().unwrap().as_ref() {
            let c = (cols.max(2) as u16).to_be_bytes();
            let r = (rows.max(2) as u16).to_be_bytes();
            let _ = tx.send(vec![0, c[0], c[1], r[0], r[1]]);
        }
    }

    pub fn term_send(&self, data: Vec<u8>) {
        if data.is_empty() {
            return;
        }
        {
            let mut t = self.term.lock().unwrap();
            if t.screen.offset != 0 {
                t.screen.offset = 0;
                self.term_dirty.store(true, Ordering::SeqCst);
            }
        }
        if let Some(tx) = self.term_tx.lock().unwrap().as_ref() {
            let _ = tx.send(data);
        }
    }

    pub fn term_scroll(&self, lines: i32) {
        let mut t = self.term.lock().unwrap();
        let max = t.screen.max_offset() as i32;
        t.screen.offset = (t.screen.offset as i32 + lines).clamp(0, max) as usize;
        self.term_dirty.store(true, Ordering::SeqCst);
    }

    pub fn term_paste(&self) {
        if let Some(text) = crate::platform::clipboard() {
            let br = self.term.lock().unwrap().screen.bracketed;
            let body = text.replace("\r\n", "\r").replace('\n', "\r");
            let data = if br { format!("\x1b[200~{body}\x1b[201~") } else { body };
            self.term_send(data.into_bytes());
        }
    }

    pub fn term_ctrl(&self, text: &str) -> bool {
        let Some(ui) = self.weak.upgrade() else { return false };
        let t = ui.global::<crate::Term>();
        let on = t.get_ctrl() && text.chars().next().map(|c| !('\u{10}'..='\u{18}').contains(&c)).unwrap_or(false);
        if on {
            t.set_ctrl(false);
        }
        on
    }

    pub fn term_app_cursor(&self) -> bool {
        self.term.lock().unwrap().screen.app_cursor
    }
}

fn c_tokens(c: &C, t: Vec<Token>) {
    let mine = c.st.lock().unwrap().token_id.clone();
    c.st.lock().unwrap().tokens = t.clone();
    c.ui(move |ui| {
        let items: Vec<TokenItem> = t
            .iter()
            .map(|t| TokenItem {
                id: t.id.clone().into(),
                name: if t.id == mine { format!("{} (this device)", t.name) } else { t.name.clone() }.into(),
                info: format!("Paired {} · last seen {}", fmt::when(t.created), fmt::when(t.last_used)).into(),
            })
            .collect();
        ui.global::<Sys>().set_tokens(model(items));
    });
}

fn players(p: &[Player]) -> ModelRc<PlayerItem> {
    ModelRc::new(VecModel::from(p.iter().map(|p| PlayerItem { name: p.name.clone().into() }).collect::<Vec<_>>()))
}

fn prop_field(f: &(&str, &str, &str, &[&str]), values: &HashMap<String, String>) -> PropField {
    let value = values.get(f.0).cloned().unwrap_or_default();
    let mut opts: Vec<String> = f.3.iter().map(|s| s.to_string()).collect();
    if f.2 == "select" && !value.is_empty() && !opts.contains(&value) {
        opts.push(value.clone());
    }
    let index = opts.iter().position(|o| *o == value).map(|i| i as i32).unwrap_or(-1);
    PropField {
        key: f.0.into(),
        label: f.1.into(),
        kind: f.2.into(),
        value: value.into(),
        options: strings(opts),
        index,
        wide: f.0 == "motd",
    }
}

fn wifi_item(n: &WifiNetwork) -> WifiItem {
    WifiItem {
        ssid: n.ssid.clone().into(),
        signal: n.signal as i32,
        security: n.security.clone().into(),
        sec_label: match n.security.as_str() {
            "open" => "Open",
            "sae" => "WPA3",
            "wep" => "WEP",
            "enterprise" => "Enterprise",
            _ => "WPA2",
        }
        .into(),
        saved: n.saved,
        connected: n.connected,
    }
}
