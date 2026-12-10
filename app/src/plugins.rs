use std::time::Duration;

use serde::Deserialize;
use serde_json::{Value, json};
use slint::{ComponentHandle, Model, SharedString};

use crate::api::enc;
use crate::app::{C, model};
use crate::pages::JobFor;
use crate::model::Job;
use crate::*;

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct Plugin {
    pub file: String,
    pub size: f64,
    pub enabled: bool,
    pub title: String,
    pub version: String,
    pub latest: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct PluginList {
    pub available: bool,
    pub kind: String,
    pub dir: String,
    pub reason: String,
    pub items: Option<Vec<Plugin>>,
    pub lookup_error: String,
    pub minecraft: String,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct PluginHit {
    pub project_id: String,
    pub title: String,
    pub description: String,
    pub author: String,
    pub downloads: i64,
    pub installed: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct PluginSearch {
    pub hits: Vec<PluginHit>,
    pub total_hits: i64,
}

#[derive(Default)]
pub struct PluginState {
    pub serial: u64,
    pub hits: Vec<PluginHit>,
    pub total: i64,
    pub query: String,
}

fn count(n: i64) -> String {
    if n >= 1_000_000 {
        format!("{:.1}M", n as f64 / 1_000_000.0)
    } else if n >= 1000 {
        format!("{}k", n / 1000)
    } else {
        n.to_string()
    }
}

impl Ctl {
    pub fn plugins_open(self: &C) {
        {
            let mut st = self.st.lock().unwrap();
            st.plugins = PluginState::default();
        }
        self.ui(|ui| {
            let g = ui.global::<Plugins>();
            g.set_loaded(false);
            g.set_available(true);
            g.set_items(model(Vec::new()));
            g.set_hits(model(Vec::new()));
            g.set_has_more(false);
            g.set_error(SharedString::new());
            g.set_search_error(SharedString::new());
            g.set_lookup_error(SharedString::new());
            g.set_query(SharedString::new());
            g.set_has_job(false);
            g.set_remove_file(SharedString::new());
        });
        self.plugins_reload(true);
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            if let Ok(jobs) = client.get::<Vec<Job>>(&format!("{base}/jobs")).await {
                if let Some(j) = jobs.into_iter().find(|j| j.status == "running" && j.kind == "plugins") {
                    c.poll_job(j.id, j.title, JobFor::Plugins);
                }
            }
        });
    }

    pub fn plugins_reload(self: &C, then_search: bool) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.page_spawn(async move {
            match client.get::<PluginList>(&format!("{base}/plugins")).await {
                Ok(mut l) => {
                    let list = l.items.take().unwrap_or_default();
                    let available = l.available;
                    let updates = list.iter().filter(|p| p.enabled && !p.latest.is_empty()).count() as i32;
                    let items: Vec<PluginItem> = list
                        .iter()
                        .map(|p| {
                            let mut detail = String::new();
                            if !p.version.is_empty() {
                                detail.push_str(&format!("{} · ", p.version));
                            }
                            detail.push_str(&fmt::bytes(p.size, 1));
                            if !p.title.is_empty() {
                                detail.push_str(&format!(" · {}", p.file));
                            }
                            PluginItem {
                                file: p.file.clone().into(),
                                title: if p.title.is_empty() { p.file.clone() } else { p.title.clone() }.into(),
                                detail: detail.into(),
                                enabled: p.enabled,
                                latest: if p.enabled { p.latest.clone() } else { String::new() }.into(),
                            }
                        })
                        .collect();
                    c.ui(move |ui| {
                        let g = ui.global::<Plugins>();
                        g.set_loaded(true);
                        g.set_available(l.available);
                        g.set_word(if l.kind == "mod" { "mod" } else { "plugin" }.into());
                        g.set_reason(l.reason.into());
                        g.set_dir(l.dir.into());
                        g.set_minecraft(l.minecraft.into());
                        g.set_items(model(items));
                        g.set_update_count(updates);
                        g.set_lookup_error(l.lookup_error.into());
                        g.set_error(SharedString::new());
                    });
                    if then_search && available {
                        let q = c.st.lock().unwrap().plugins.query.clone();
                        c.plugins_search(q, 0, false);
                    }
                }
                Err(e) => {
                    let m = e.msg;
                    c.ui(move |ui| {
                        let g = ui.global::<Plugins>();
                        g.set_loaded(true);
                        g.set_error(m.into());
                    });
                }
            }
        });
    }

    pub fn plugins_search(self: &C, query: String, offset: i64, debounce: bool) {
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let serial = {
            let mut st = self.st.lock().unwrap();
            st.plugins.serial += 1;
            st.plugins.query = query.clone();
            st.plugins.serial
        };
        self.ui(|ui| {
            let g = ui.global::<Plugins>();
            g.set_searching(true);
            g.set_search_error(SharedString::new());
        });
        let c = self.clone();
        self.page_spawn(async move {
            if debounce {
                tokio::time::sleep(Duration::from_millis(350)).await;
                if c.st.lock().unwrap().plugins.serial != serial {
                    return;
                }
            }
            let r = client.get::<PluginSearch>(&format!("{base}/plugins/search?q={}&offset={offset}", enc(&query))).await;
            let (hits, more) = {
                let mut st = c.st.lock().unwrap();
                if st.plugins.serial != serial {
                    return;
                }
                match &r {
                    Ok(res) => {
                        if offset == 0 {
                            st.plugins.hits.clear();
                        }
                        st.plugins.hits.extend(res.hits.iter().cloned());
                        st.plugins.total = res.total_hits;
                    }
                    Err(_) => {}
                }
                let more = (st.plugins.hits.len() as i64) < st.plugins.total;
                let hits: Vec<PluginHitItem> = st
                    .plugins
                    .hits
                    .iter()
                    .map(|h| PluginHitItem {
                        id: h.project_id.clone().into(),
                        title: h.title.clone().into(),
                        detail: format!("by {} · {} downloads", h.author, count(h.downloads)).into(),
                        desc: h.description.clone().into(),
                        installed: h.installed,
                    })
                    .collect();
                (hits, more)
            };
            let err = r.err().map(|e| e.msg).unwrap_or_default();
            c.ui(move |ui| {
                let g = ui.global::<Plugins>();
                g.set_searching(false);
                g.set_hits(model(hits));
                g.set_has_more(more);
                g.set_search_error(err.into());
            });
        });
    }

    pub fn plugins_more(self: &C) {
        let (q, n) = {
            let st = self.st.lock().unwrap();
            (st.plugins.query.clone(), st.plugins.hits.len() as i64)
        };
        self.plugins_search(q, n, false);
    }

    pub fn plugins_job(self: &C, what: &'static str, arg: String) {
        self.activity();
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.ui(|ui| ui.global::<Plugins>().set_error(SharedString::new()));
        self.spawn(async move {
            let r = if what == "install" {
                client.post::<Job, _>(&format!("{base}/plugins"), &json!({"project": arg})).await
            } else {
                let files: Vec<String> = if arg.is_empty() { vec![] } else { vec![arg] };
                client.post::<Job, _>(&format!("{base}/plugins/update"), &json!({"files": files})).await
            };
            match r {
                Ok(j) => c.poll_job(j.id, j.title, JobFor::Plugins),
                Err(e) => {
                    let m = e.msg;
                    c.ui(move |ui| ui.global::<Plugins>().set_error(m.into()));
                }
            }
        });
    }

    pub fn plugins_toggle(self: &C, file: String, on: bool) {
        self.activity();
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.spawn(async move {
            if let Err(e) = client.put::<Value, _>(&format!("{base}/plugins/{}", enc(&file)), &json!({"enabled": on})).await {
                let m = e.msg;
                c.ui(move |ui| ui.global::<Plugins>().set_error(m.into()));
            }
            c.plugins_reload(false);
        });
    }

    pub fn plugins_remove(self: &C) {
        self.activity();
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<Plugins>();
        let file = g.get_remove_file().to_string();
        g.set_remove_file(SharedString::new());
        if file.is_empty() {
            return;
        }
        let left: Vec<PluginItem> = g.get_items().iter().filter(|p| p.file.as_str() != file).collect();
        let updates = left.iter().filter(|p| !p.latest.is_empty()).count() as i32;
        g.set_items(model(left));
        g.set_update_count(updates);
        let Some(client) = self.client() else { return };
        let base = self.sv_path();
        let c = self.clone();
        self.spawn(async move {
            if let Err(e) = client.delete(&format!("{base}/plugins/{}", enc(&file))).await {
                let m = e.msg;
                c.ui(move |ui| ui.global::<Plugins>().set_error(m.into()));
            }
            c.plugins_reload(true);
        });
    }
}
