use std::path::PathBuf;

use serde::{Deserialize, Serialize};

#[derive(Serialize, Deserialize, Clone, Default, Debug)]
#[serde(default)]
pub struct Saved {
    pub id: String,
    pub name: String,
    pub address: String,
    pub fingerprint: String,
    pub token: String,
    pub token_id: String,
    pub remote: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub lan: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub other: String,
}

#[derive(Serialize, Deserialize, Clone, Default, Debug)]
#[serde(default)]
pub struct Data {
    pub servers: Vec<Saved>,
    pub last: String,
    pub theme: String,
}

pub struct Store {
    path: PathBuf,
    pub data: Data,
}

fn dir(kiosk: bool) -> PathBuf {
    if kiosk {
        return PathBuf::from("/var/lib/blockhost-ui");
    }
    #[cfg(windows)]
    {
        if let Some(a) = std::env::var_os("APPDATA") {
            return PathBuf::from(a).join("BlockHost");
        }
    }
    #[cfg(target_os = "ios")]
    {
        if let Some(h) = std::env::var_os("HOME") {
            return PathBuf::from(h).join("Library").join("Application Support").join("BlockHost");
        }
    }
    if let Some(x) = std::env::var_os("XDG_CONFIG_HOME") {
        return PathBuf::from(x).join("blockhost");
    }
    if let Some(h) = std::env::var_os("HOME") {
        return PathBuf::from(h).join(".config").join("blockhost");
    }
    PathBuf::from(".")
}

impl Store {
    pub fn open(kiosk: bool) -> Self {
        let path = dir(kiosk).join("servers.json");
        let data = std::fs::read(&path).ok().and_then(|b| serde_json::from_slice(&b).ok()).unwrap_or_default();
        Store { path, data }
    }

    pub fn save(&self) {
        if let Some(p) = self.path.parent() {
            let _ = std::fs::create_dir_all(p);
        }
        let tmp = self.path.with_extension("tmp");
        let Ok(body) = serde_json::to_vec_pretty(&self.data) else { return };
        #[cfg(unix)]
        {
            use std::io::Write;
            use std::os::unix::fs::OpenOptionsExt;
            let f = std::fs::OpenOptions::new().write(true).create(true).truncate(true).mode(0o600).open(&tmp);
            if let Ok(mut f) = f {
                if f.write_all(&body).is_ok() {
                    let _ = std::fs::rename(&tmp, &self.path);
                }
            }
        }
        #[cfg(not(unix))]
        {
            if std::fs::write(&tmp, &body).is_ok() {
                let _ = std::fs::rename(&tmp, &self.path);
            }
        }
    }

    pub fn get(&self, address: &str) -> Option<&Saved> {
        self.data.servers.iter().find(|s| s.address.eq_ignore_ascii_case(address))
    }

    pub fn get_mut(&mut self, address: &str) -> Option<&mut Saved> {
        self.data.servers.iter_mut().find(|s| s.address.eq_ignore_ascii_case(address))
    }

    pub fn upsert(&mut self, s: Saved) {
        if let Some(e) = self.get_mut(&s.address) {
            *e = s;
        } else {
            self.data.servers.push(s);
        }
        self.save();
    }

    pub fn remove(&mut self, address: &str) {
        self.data.servers.retain(|s| !s.address.eq_ignore_ascii_case(address));
        self.save();
    }
}
