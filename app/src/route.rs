use std::sync::atomic::Ordering;
use std::time::Duration;

use futures_util::StreamExt;
use futures_util::stream::FuturesUnordered;
use slint::ComponentHandle;

use crate::api::{ApiError, Client, Res};
use crate::app::{C, msg};
use crate::model::{Discover, NetworkStatus};
use crate::store::Saved;
use crate::*;

const ANSWER: Duration = Duration::from_secs(8);
const HOME_GRACE: Duration = Duration::from_millis(700);

pub type Probe = (String, Res<Discover>, String);

fn v4(address: &str) -> Option<std::net::Ipv4Addr> {
    address.split(':').next().unwrap_or("").parse().ok()
}

pub fn at_home(address: &str) -> bool {
    match v4(address) {
        Some(ip) => ip.is_private() || ip.is_link_local(),
        None => address.split(':').next().unwrap_or("").ends_with(".local"),
    }
}

pub fn on_tailscale(address: &str) -> bool {
    match v4(address) {
        Some(ip) => ip.octets()[0] == 100 && (64..128).contains(&ip.octets()[1]),
        None => address.split(':').next().unwrap_or("").ends_with(".ts.net"),
    }
}

pub struct Places {
    pub home: String,
    pub tailscale: String,
    pub other: String,
}

pub fn places(s: &Saved) -> Places {
    let (home, ts) = (at_home(&s.address), on_tailscale(&s.address));
    Places {
        home: if home { s.address.clone() } else { s.lan.clone() },
        tailscale: if ts { s.address.clone() } else { s.remote.clone() },
        other: if !s.other.is_empty() || home || ts { s.other.clone() } else { s.address.clone() },
    }
}

pub fn candidates(s: &Saved) -> Vec<String> {
    let p = places(s);
    let mut out: Vec<String> = Vec::new();
    for a in [p.home, s.address.clone(), p.tailscale, p.other] {
        if !a.is_empty() && !out.iter().any(|x| x.eq_ignore_ascii_case(&a)) {
            out.push(a);
        }
    }
    out
}

pub async fn probe(address: String) -> Probe {
    let p = Client::remote(&address, None);
    let d = match tokio::time::timeout(ANSWER, p.discover()).await {
        Ok(d) => d,
        Err(_) => Err(ApiError::net("it did not answer")),
    };
    let fp = p.seen_fingerprint().unwrap_or_default();
    (address, d, fp)
}

fn genuine(p: &Probe, pin: &str) -> bool {
    p.1.as_ref().map(|d| d.service == "blockhost").unwrap_or(false) && p.2.eq_ignore_ascii_case(pin)
}

pub async fn race(list: Vec<String>, pin: &str) -> Option<Probe> {
    let mut running: FuturesUnordered<_> = list.into_iter().map(probe).collect();
    let mut best: Option<Probe> = None;
    loop {
        let next = if best.is_some() {
            tokio::time::timeout(HOME_GRACE, running.next()).await.unwrap_or(None)
        } else {
            running.next().await
        };
        let Some(p) = next else { return best };
        if genuine(&p, pin) {
            if at_home(&p.0) {
                return Some(p);
            }
            if best.is_none() {
                best = Some(p);
            }
        }
    }
}

pub async fn first_contact(address: String) -> Probe {
    let tries = if at_home(&address) { 5 } else { 1 };
    let mut last = probe(address.clone()).await;
    for _ in 1..tries {
        let silent = matches!(&last.1, Err(e) if e.offline()) && last.2.is_empty();
        if !silent {
            break;
        }
        tokio::time::sleep(Duration::from_millis(2500)).await;
        last = probe(address.clone()).await;
    }
    last
}

impl Ctl {
    fn saved(&self) -> Option<Saved> {
        let key = self.st.lock().unwrap().key.clone();
        self.store.lock().unwrap().get(&key).cloned()
    }

    pub fn push_route(self: &C, fields: bool) {
        let Some(s) = self.saved() else { return };
        let p = places(&s);
        let via = self.st.lock().unwrap().via.clone();
        let label = if via.is_empty() {
            ""
        } else if at_home(&via) {
            "home"
        } else if on_tailscale(&via) {
            "tailscale"
        } else {
            "internet"
        };
        self.ui(move |ui| {
            let g = ui.global::<Route>();
            if fields {
                g.set_other_input(p.other.clone().into());
                g.set_msg(msg(true, ""));
            }
            g.set_home(p.home.into());
            g.set_tailscale(p.tailscale.into());
            g.set_other(p.other.into());
            g.set_via(via.into());
            g.set_label(label.into());
        });
    }

    pub async fn learn_home(self: &C) {
        let Some(client) = self.client() else { return };
        let Ok(n) = client.get::<NetworkStatus>("/api/network").await else { return };
        let mut found = None;
        for kind in ["ethernet", "wifi"] {
            for i in n.interfaces.iter().filter(|i| i.kind == kind) {
                if found.is_none() {
                    found = i.addresses.iter().find(|a| v4(a).is_some() && at_home(a)).cloned();
                }
            }
        }
        let key = self.st.lock().unwrap().key.clone();
        if let Some(ip) = found {
            let mut store = self.store.lock().unwrap();
            if let Some(e) = store.get_mut(&key) {
                let port = e.address.split_once(':').map(|(_, p)| format!(":{p}")).unwrap_or_default();
                let lan = format!("{ip}{port}");
                if e.lan != lan {
                    e.lan = lan;
                    store.save();
                }
            }
        }
        self.push_route(false);
    }

    pub fn save_other(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let v = ui.global::<Route>().get_other_input().trim().trim_start_matches("https://").trim_start_matches("http://").trim_end_matches('/').to_string();
        let Some(s) = self.saved() else { return };
        if v.is_empty() {
            self.keep_other(v, "Removed.");
            return;
        }
        ui.global::<Route>().set_msg(msg(true, "Checking..."));
        let c = self.clone();
        self.spawn(async move {
            let p = probe(v.clone()).await;
            if genuine(&p, &s.fingerprint) {
                c.keep_other(v, "Saved. It answers.");
                return;
            }
            let m = match &p.1 {
                Ok(_) => msg(false, "Something else answers at that address, so it was not saved."),
                Err(_) => {
                    c.keep_other(v, "");
                    msg(false, "Saved, but it does not answer from here. Many routers block this from inside your home, so try again on mobile data.")
                }
            };
            c.ui(move |ui| ui.global::<Route>().set_msg(m));
        });
    }

    fn keep_other(self: &C, v: String, done: &'static str) {
        let key = self.st.lock().unwrap().key.clone();
        {
            let mut store = self.store.lock().unwrap();
            if let Some(e) = store.get_mut(&key) {
                e.other = v;
            }
            store.save();
        }
        self.push_route(true);
        self.ui(move |ui| ui.global::<Route>().set_msg(msg(true, done)));
    }

    pub fn reroute(self: &C) {
        if !crate::platform::phone() || self.direct.is_some() || self.routing.swap(true, Ordering::SeqCst) {
            return;
        }
        let epoch = self.epoch.load(Ordering::SeqCst);
        self.ui(|ui| ui.global::<Route>().set_busy(true));
        let c = self.clone();
        self.spawn(async move {
            if let (Some(s), Some(client)) = (c.saved(), c.client()) {
                let hit = race(candidates(&s), &s.fingerprint).await;
                if let Some(p) = hit.filter(|_| c.epoch.load(Ordering::SeqCst) == epoch) {
                    client.redirect(&p.0);
                    c.st.lock().unwrap().via = p.0;
                    c.push_route(false);
                    c.kick.notify_waiters();
                    c.refresh_once().await;
                }
            }
            c.routing.store(false, Ordering::SeqCst);
            c.ui(|ui| ui.global::<Route>().set_busy(false));
        });
    }

    pub fn open_link(self: &C, link: &str) {
        let Some(rest) = link.strip_prefix("blockhost://") else { return };
        let (path, query) = rest.split_once('?').unwrap_or((rest, ""));
        let host = query.split('&').find_map(|q| q.strip_prefix("host=")).unwrap_or("").to_lowercase();
        let goal = path.trim_end_matches('/').to_string();
        let plain = |f: &str| f.replace(':', "").to_lowercase();
        let (key, entered) = {
            let st = self.st.lock().unwrap();
            (st.key.clone(), st.entered)
        };
        let target = {
            let store = self.store.lock().unwrap();
            store.data.servers.iter().find(|s| !host.is_empty() && plain(&s.fingerprint).starts_with(&host)).map(|s| s.address.clone())
        };
        let here = host.is_empty() || target.as_ref().map(|t| t.eq_ignore_ascii_case(&key)).unwrap_or(false);
        if entered && here {
            self.go_to(&goal);
            return;
        }
        if !host.is_empty() && target.is_none() {
            return;
        }
        self.st.lock().unwrap().goal = link.to_string();
        if entered {
            if let Some(t) = target {
                self.connect(t);
            }
        }
    }

    pub fn go_to(self: &C, goal: &str) {
        if let Some(id) = goal.strip_prefix("server/") {
            let (id, tab) = id.split_once('/').unwrap_or((id, "console"));
            if !id.is_empty() && id.chars().all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_') {
                self.open_server(id.to_string(), tab.to_string());
            }
        } else if ["dashboard", "tasks", "terminal", "settings", "new"].contains(&goal) {
            self.navigate(goal);
        }
    }

    pub fn set_appearance(self: &C, i: i32) {
        {
            let mut store = self.store.lock().unwrap();
            store.data.theme = ["auto", "light", "dark"][i.clamp(0, 2) as usize].into();
            store.save();
        }
        crate::platform::set_appearance(i);
        self.apply_appearance();
    }

    pub fn system_theme(self: &C, dark: bool) {
        self.system_dark.store(dark, Ordering::SeqCst);
        self.apply_appearance();
    }

    pub fn apply_appearance(self: &C) {
        if !crate::platform::phone() {
            return;
        }
        let (i, dark) = match self.store.lock().unwrap().data.theme.as_str() {
            "light" => (1, false),
            "dark" => (2, true),
            _ => (0, self.system_dark.load(Ordering::SeqCst)),
        };
        let Some(ui) = self.weak.upgrade() else { return };
        ui.global::<Shell>().set_appearance(i);
        if ui.global::<Theme>().get_dark() != dark {
            ui.global::<Theme>().set_dark(dark);
            view::recolor(&ui);
            self.rebuild_charts();
            self.term_dirty.store(true, Ordering::SeqCst);
        }
    }

    pub fn edit_keys(self: &C, what: &str) {
        let key = match what {
            "copy" => "c",
            "paste" => "v",
            "all" => "a",
            _ => return,
        };
        let w = self.weak.clone();
        slint::Timer::single_shot(Duration::ZERO, move || {
            use slint::platform::{Key, WindowEvent};
            let Some(ui) = w.upgrade() else { return };
            let ctrl: slint::SharedString = Key::Control.into();
            for e in [
                WindowEvent::KeyPressed { text: ctrl.clone() },
                WindowEvent::KeyPressed { text: key.into() },
                WindowEvent::KeyReleased { text: key.into() },
                WindowEvent::KeyReleased { text: ctrl },
            ] {
                ui.window().dispatch_event(e);
            }
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn saved(address: &str, lan: &str, remote: &str, other: &str) -> Saved {
        Saved { address: address.into(), lan: lan.into(), remote: remote.into(), other: other.into(), ..Default::default() }
    }

    #[test]
    fn kinds_of_address() {
        assert!(at_home("192.168.0.30"));
        assert!(at_home("10.1.2.3:8443"));
        assert!(at_home("blockhost.local"));
        assert!(!at_home("100.84.12.7"));
        assert!(on_tailscale("100.84.12.7"));
        assert!(on_tailscale("allforone.tail1234.ts.net"));
        assert!(!on_tailscale("100.20.1.1"));
        assert!(!at_home("myserver.duckdns.org"));
    }

    #[test]
    fn home_comes_first() {
        let s = saved("192.168.0.30", "192.168.0.30", "100.84.12.7", "me.example.org");
        assert_eq!(candidates(&s), ["192.168.0.30", "100.84.12.7", "me.example.org"]);
    }

    #[test]
    fn added_away_from_home() {
        let s = saved("100.84.12.7", "192.168.0.30", "", "");
        assert_eq!(candidates(&s), ["192.168.0.30", "100.84.12.7"]);
        assert_eq!(places(&s).tailscale, "100.84.12.7");
    }

    #[test]
    fn added_by_domain() {
        let s = saved("me.example.org", "192.168.0.30", "100.84.12.7", "");
        let p = places(&s);
        assert_eq!((p.home.as_str(), p.tailscale.as_str(), p.other.as_str()), ("192.168.0.30", "100.84.12.7", "me.example.org"));
    }
}
