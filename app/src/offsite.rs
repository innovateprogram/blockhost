use serde::Deserialize;
use serde_json::json;
use slint::{ComponentHandle, SharedString};

use crate::app::{C, msg, strings};
use crate::*;

const KINDS: [&str; 3] = ["off", "usb", "share"];
const KEEPS: [i64; 7] = [0, 3, 5, 7, 10, 14, 30];

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct OffsiteStatus {
    pub kind: String,
    pub device: String,
    pub share: String,
    pub username: String,
    pub has_password: bool,
    pub keep: i64,
    pub last_copy: Option<String>,
    pub last_file: String,
    pub last_error: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct OffsiteDrive {
    pub uuid: String,
    pub label: String,
    pub size: f64,
    pub fstype: String,
    pub model: String,
    pub name: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct OffsiteView {
    pub status: OffsiteStatus,
    pub drives: Vec<OffsiteDrive>,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
struct TestResult {
    free: f64,
    total: f64,
    #[serde(rename = "where")]
    place: String,
}

#[derive(Default, Clone)]
pub struct OffsiteForm {
    pub view: Option<OffsiteView>,
    pub kind: String,
    pub device: String,
    pub keep: i64,
    pub drives: Vec<String>,
}

fn fmt_time(iso: &str) -> String {
    chrono::DateTime::parse_from_rfc3339(iso).map(|t| t.with_timezone(&chrono::Local).format("%a %-d %b %H:%M").to_string()).unwrap_or_default()
}

impl Ctl {
    pub async fn load_offsite(self: &C) {
        let Some(client) = self.client() else { return };
        if let Ok(v) = client.get::<OffsiteView>("/api/system/offsite").await {
            self.offsite_fill(v, true);
        }
    }

    fn offsite_fill(self: &C, v: OffsiteView, fields: bool) {
        let s = v.status.clone();
        {
            let mut st = self.st.lock().unwrap();
            if fields || st.offsite.view.is_none() {
                st.offsite.kind = if s.kind.is_empty() { "off".into() } else { s.kind.clone() };
                st.offsite.device = s.device.clone();
                st.offsite.keep = s.keep;
            }
            st.offsite.view = Some(v);
        }
        if fields {
            let share = s.share.replace('/', "\\");
            let user = s.username.clone();
            self.ui(move |ui| {
                let g = ui.global::<Offsite>();
                g.set_share(share.into());
                g.set_username(user.into());
                g.set_password(SharedString::new());
            });
        }
        self.offsite_push();
    }

    fn offsite_push(self: &C) {
        let (f, s, drives) = {
            let mut st = self.st.lock().unwrap();
            let Some(v) = st.offsite.view.clone() else { return };
            let mut ids: Vec<String> = vec![String::new()];
            let mut names: Vec<String> = vec!["Choose a drive".into()];
            for d in &v.drives {
                ids.push(d.uuid.clone());
                let label = [&d.label, &d.model, &d.name].into_iter().find(|x| !x.is_empty()).cloned().unwrap_or_default();
                names.push(format!("{label} · {} · {}", fmt::bytes(d.size, 1), d.fstype));
            }
            if !st.offsite.device.is_empty() && !ids.contains(&st.offsite.device) {
                ids.push(st.offsite.device.clone());
                names.push("Saved drive (not plugged in)".into());
            }
            st.offsite.drives = ids;
            (st.offsite.clone(), v.status, names)
        };
        let kind_index = KINDS.iter().position(|k| *k == f.kind).unwrap_or(0) as i32;
        let drive_index = f.drives.iter().position(|d| *d == f.device).unwrap_or(0) as i32;
        let keep_index = KEEPS.iter().position(|k| *k == f.keep).unwrap_or(0) as i32;
        let same = s.kind == f.kind && s.kind != "off";
        let last = match (&s.last_copy, same) {
            (Some(t), true) => format!("Last copy: {} · {}", s.last_file, fmt_time(t)),
            _ => String::new(),
        };
        let err = if same && !s.last_error.is_empty() { format!("Last copy failed: {}", s.last_error) } else { String::new() };
        let hint = if s.kind == "share" && s.has_password { "Saved (leave empty to keep)" } else { "" };
        self.ui(move |ui| {
            let g = ui.global::<Offsite>();
            g.set_loaded(true);
            g.set_kind_index(kind_index);
            g.set_drive_names(strings(drives));
            g.set_drive_index(drive_index);
            g.set_keep_index(keep_index);
            g.set_last(last.into());
            g.set_last_error(err.into());
            g.set_password_hint(hint.into());
        });
    }

    pub fn offsite_set_kind(self: &C, i: i32) {
        self.st.lock().unwrap().offsite.kind = KINDS.get(i.max(0) as usize).unwrap_or(&"off").to_string();
        self.ui(|ui| ui.global::<Offsite>().set_msg(msg(true, "")));
        self.offsite_push();
    }

    pub fn offsite_set_drive(self: &C, i: i32) {
        {
            let mut st = self.st.lock().unwrap();
            st.offsite.device = st.offsite.drives.get(i.max(0) as usize).cloned().unwrap_or_default();
        }
        self.offsite_push();
    }

    pub fn offsite_set_keep(self: &C, i: i32) {
        self.st.lock().unwrap().offsite.keep = KEEPS[(i.max(0) as usize).min(KEEPS.len() - 1)];
    }

    pub fn offsite_refresh(self: &C) {
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            if let Ok(v) = client.get::<OffsiteView>("/api/system/offsite").await {
                c.offsite_fill(v, false);
            }
        });
    }

    pub fn offsite_save(self: &C) {
        self.activity();
        let Some(client) = self.client() else { return };
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<Offsite>();
        let (share, user, pw) = (g.get_share().to_string(), g.get_username().to_string(), g.get_password().to_string());
        g.set_busy(true);
        g.set_msg(msg(true, ""));
        let f = self.st.lock().unwrap().offsite.clone();
        let c = self.clone();
        self.spawn(async move {
            let body = json!({"kind": f.kind, "device": f.device, "share": share, "username": user, "password": pw, "keep": f.keep});
            let r = client.put::<OffsiteView, _>("/api/system/offsite", &body).await;
            let note = match r {
                Ok(v) => {
                    c.offsite_fill(v, true);
                    if f.kind == "off" {
                        msg(true, "Backup copies turned off.")
                    } else {
                        match client.post_empty::<TestResult>("/api/system/offsite/test").await {
                            Ok(t) => {
                                let free = if t.total > 0.0 { format!(" ({} free)", fmt::bytes(t.free, 1)) } else { String::new() };
                                msg(true, format!("Saved. Copies go to {}{free}.", t.place))
                            }
                            Err(e) => msg(false, e.msg),
                        }
                    }
                }
                Err(e) => msg(false, e.msg),
            };
            c.ui(move |ui| {
                let g = ui.global::<Offsite>();
                g.set_busy(false);
                g.set_msg(note);
            });
        });
    }
}
