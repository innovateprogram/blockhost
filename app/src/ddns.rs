use std::collections::HashMap;

use serde_json::json;
use slint::{ComponentHandle, SharedString};

use crate::app::{C, model, msg, strings};
use crate::model::*;
use crate::*;

#[derive(Default, Clone)]
pub struct DdnsForm {
    pub view: Option<DdnsView>,
    pub provider: String,
    pub values: HashMap<String, String>,
}

fn fmt_time(iso: &str) -> String {
    chrono::DateTime::parse_from_rfc3339(iso).map(|t| t.with_timezone(&chrono::Local).format("%a %-d %b %H:%M").to_string()).unwrap_or_default()
}

impl Ctl {
    pub async fn load_ddns(self: &C) {
        let Some(client) = self.client() else { return };
        if let Ok(v) = client.get::<DdnsView>("/api/system/ddns").await {
            self.ddns_fill(v);
        }
    }

    fn ddns_fill(self: &C, v: DdnsView) {
        {
            let mut st = self.st.lock().unwrap();
            let s = &v.status;
            st.ddns.provider = s.provider.clone();
            st.ddns.values = HashMap::from([
                ("domain".to_string(), s.domain.clone()),
                ("username".to_string(), s.username.clone()),
                ("zone".to_string(), s.zone.clone()),
                ("url".to_string(), s.url.clone()),
                ("token".to_string(), String::new()),
            ]);
            st.ddns.view = Some(v);
        }
        self.ddns_push();
    }

    fn ddns_push(self: &C) {
        let f = self.st.lock().unwrap().ddns.clone();
        let Some(v) = f.view else { return };
        let mut names = vec!["Off".to_string()];
        names.extend(v.providers.iter().map(|p| p.name.clone()));
        let pos = v.providers.iter().position(|p| p.id == f.provider);
        let index = pos.map(|i| i as i32 + 1).unwrap_or(0);
        let prov = pos.map(|i| v.providers[i].clone());
        let saved = !v.status.provider.is_empty() && v.status.provider == f.provider;
        let fields: Vec<DdnsFieldItem> = prov
            .as_ref()
            .and_then(|p| p.fields.clone())
            .unwrap_or_default()
            .into_iter()
            .map(|fd| DdnsFieldItem {
                placeholder: if fd.secret && saved && v.status.has_token { "Saved (leave empty to keep)".to_string() } else { fd.placeholder.clone() }.into(),
                value: f.values.get(&fd.key).cloned().unwrap_or_default().into(),
                key: fd.key.into(),
                label: fd.label.into(),
                secret: fd.secret,
            })
            .collect();
        let s = v.status;
        let mut detail = format!("Points to {}", s.ip);
        if let Some(u) = &s.updated {
            detail.push_str(&format!(" · updated {}", fmt_time(u)));
        }
        let help = prov.map(|p| p.help).unwrap_or_default();
        let off = f.provider.is_empty();
        self.ui(move |ui| {
            let g = ui.global::<Ddns>();
            g.set_loaded(true);
            g.set_provider_names(strings(names));
            g.set_provider_index(index);
            g.set_help(help.into());
            g.set_fields(model(fields));
            g.set_saved(saved || (off && !s.provider.is_empty()));
            g.set_is_off(off);
            g.set_state(s.state.into());
            g.set_address(s.address.into());
            g.set_detail(detail.into());
            g.set_message(s.message.into());
            g.set_error(s.error.into());
        });
    }

    pub fn ddns_select(self: &C, i: i32) {
        {
            let mut st = self.st.lock().unwrap();
            let id = st.ddns.view.as_ref().and_then(|v| if i <= 0 { None } else { v.providers.get(i as usize - 1) }).map(|p| p.id.clone()).unwrap_or_default();
            st.ddns.provider = id;
            st.ddns.values.insert("token".into(), String::new());
        }
        self.ui(|ui| ui.global::<Ddns>().set_msg(msg(true, "")));
        self.ddns_push();
    }

    pub fn ddns_set_field(self: &C, key: String, value: String) {
        self.st.lock().unwrap().ddns.values.insert(key, value);
    }

    pub fn ddns_action(self: &C, what: &'static str) {
        self.activity();
        let Some(client) = self.client() else { return };
        let f = self.st.lock().unwrap().ddns.clone();
        self.ui(|ui| {
            let g = ui.global::<Ddns>();
            g.set_busy(true);
            g.set_msg(msg(true, ""));
        });
        let c = self.clone();
        self.spawn(async move {
            let r = if what == "update" {
                client.post_empty::<DdnsView>("/api/system/ddns/update").await
            } else {
                let v = |k: &str| f.values.get(k).cloned().unwrap_or_default();
                client
                    .put::<DdnsView, _>("/api/system/ddns", &json!({"provider": f.provider, "domain": v("domain"), "username": v("username"), "zone": v("zone"), "url": v("url"), "token": v("token")}))
                    .await
            };
            match r {
                Ok(v) => {
                    let text = if f.provider.is_empty() {
                        "Dynamic DNS turned off."
                    } else if what == "save" && v.status.state == "ok" {
                        "Saved and updated."
                    } else {
                        ""
                    };
                    c.ddns_fill(v);
                    c.ui(move |ui| ui.global::<Ddns>().set_msg(msg(true, text)));
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| ui.global::<Ddns>().set_msg(msg(false, m)));
                }
            }
            c.ui(|ui| ui.global::<Ddns>().set_busy(false));
        });
    }
}

pub fn clear(ui: &AppWindow) {
    ui.global::<Ddns>().set_msg(msg(true, SharedString::new()));
}
