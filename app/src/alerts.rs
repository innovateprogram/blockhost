use serde::Deserialize;
use serde_json::{Value, json};
use slint::{ComponentHandle, SharedString};

use crate::api::Res;
use crate::app::{C, model, msg};
use crate::*;

const DEFAULT_SERVER: &str = "https://ntfy.sh";
const APP_PAGE: &str = "https://apps.apple.com/app/ntfy/id1625396347";

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Kind {
    pub id: String,
    pub name: String,
    pub help: String,
    pub on: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct Status {
    pub enabled: bool,
    pub server: String,
    pub topic: String,
    pub kinds: Vec<Kind>,
    pub sent: Option<String>,
    pub error: String,
}

fn when(iso: &str) -> String {
    chrono::DateTime::parse_from_rfc3339(iso)
        .map(|t| t.with_timezone(&chrono::Local).format("Last alert sent %a %-d %b at %H:%M.").to_string())
        .unwrap_or_default()
}

impl Ctl {
    pub async fn load_alerts(self: &C) {
        let Some(client) = self.client() else { return };
        match client.get::<Status>("/api/system/notify").await {
            Ok(s) => self.push_alerts(s, true),
            Err(e) if e.offline() || e.status == Some(401) => {}
            Err(_) => self.ui(|ui| ui.global::<Alerts>().set_unsupported(true)),
        }
    }

    fn push_alerts(self: &C, s: Status, fields: bool) {
        self.ui(move |ui| {
            let g = ui.global::<Alerts>();
            let own = if s.server == DEFAULT_SERVER { String::new() } else { s.server };
            if fields {
                g.set_server_input(own.clone().into());
            }
            g.set_own_server(own.into());
            g.set_unsupported(false);
            g.set_loaded(true);
            g.set_enabled(s.enabled);
            g.set_topic(s.topic.into());
            g.set_sent(s.sent.as_deref().map(when).unwrap_or_default().into());
            g.set_error(s.error.into());
            let kinds = s.kinds.into_iter().map(|k| AlertKind { id: k.id.into(), name: k.name.into(), help: k.help.into(), on: k.on }).collect();
            g.set_kinds(model::<AlertKind>(kinds));
        });
    }

    fn alerts_send(self: &C, body: Option<Value>, done: &'static str) {
        self.activity();
        let Some(client) = self.client() else { return };
        self.ui(|ui| {
            let g = ui.global::<Alerts>();
            g.set_busy(true);
            g.set_msg(msg(true, ""));
        });
        let c = self.clone();
        self.spawn(async move {
            let r: Res<Status> = match body {
                Some(b) => client.put("/api/system/notify", &b).await,
                None => client.post_empty("/api/system/notify/test").await,
            };
            let m = match r {
                Ok(s) => {
                    c.push_alerts(s, true);
                    msg(true, done)
                }
                Err(e) => {
                    c.fail(&e);
                    c.load_alerts().await;
                    msg(false, e.msg)
                }
            };
            c.ui(move |ui| {
                let g = ui.global::<Alerts>();
                g.set_busy(false);
                g.set_msg(m);
            });
        });
    }

    pub fn alerts_enable(self: &C, on: bool) {
        self.alerts_send(Some(json!({ "enabled": on })), if on { "" } else { "Alerts are off." });
    }

    pub fn alerts_kind(self: &C, id: String, on: bool) {
        self.alerts_send(Some(json!({ "kinds": { id: on } })), "");
    }

    pub fn alerts_new_topic(self: &C) {
        self.alerts_send(Some(json!({ "newTopic": true })), "New channel name. Subscribe to it in ntfy; the old one no longer gets alerts.");
    }

    pub fn alerts_server(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let v = ui.global::<Alerts>().get_server_input().trim().to_string();
        self.alerts_send(Some(json!({ "server": v })), "Saved. Subscribe again in ntfy with this server.");
    }

    pub fn alerts_test(self: &C) {
        self.alerts_send(None, "Test sent. Your phone should ding within a few seconds.");
    }

    pub fn alerts_copy(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let t = ui.global::<Alerts>().get_topic().to_string();
        self.copy_text(&t);
    }

    pub fn alerts_app(self: &C) {
        self.open_url(APP_PAGE);
    }

    pub fn alerts_reset(self: &C) {
        self.ui(|ui| {
            let g = ui.global::<Alerts>();
            g.set_loaded(false);
            g.set_enabled(false);
            g.set_unsupported(false);
            g.set_error(SharedString::new());
            g.set_sent(SharedString::new());
            g.set_msg(msg(true, ""));
        });
    }
}
