use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use serde::Deserialize;
use sha2::{Digest, Sha256};

const API: &str = "https://api.github.com/repos/innovateprogram/blockhost/releases?per_page=20";
const ASSET: &str = if cfg!(target_os = "ios") { "BlockHost.ipa" } else { "BlockHost-Setup.exe" };

#[derive(Clone, Debug)]
pub struct AppRelease {
    pub version: String,
    pub setup: String,
    pub sums: String,
}

#[derive(Deserialize)]
struct GhAsset {
    name: String,
    browser_download_url: String,
}

#[derive(Deserialize)]
struct GhRelease {
    tag_name: String,
    #[serde(default)]
    draft: bool,
    #[serde(default)]
    prerelease: bool,
    #[serde(default)]
    assets: Vec<GhAsset>,
}

pub fn current() -> &'static str {
    env!("CARGO_PKG_VERSION")
}

pub fn supported() -> bool {
    cfg!(any(windows, target_os = "ios"))
}

fn client() -> Result<reqwest::Client, String> {
    use rustls_platform_verifier::BuilderVerifierExt;
    #[allow(deprecated)]
    let provider = Arc::new(rustls::crypto::ring::default_provider());
    let cfg = rustls::ClientConfig::builder_with_provider(provider)
        .with_safe_default_protocol_versions()
        .map_err(|e| e.to_string())?
        .with_platform_verifier()
        .map_err(|e| e.to_string())?
        .with_no_client_auth();
    reqwest::Client::builder()
        .use_preconfigured_tls(cfg)
        .user_agent(concat!("BlockHost/", env!("CARGO_PKG_VERSION")))
        .connect_timeout(Duration::from_secs(15))
        .timeout(Duration::from_secs(900))
        .build()
        .map_err(|e| e.to_string())
}

pub async fn check(beta: bool) -> Result<Option<AppRelease>, String> {
    let beta = beta || current().contains('-');
    let list: Vec<GhRelease> = client()?
        .get(API)
        .header("Accept", "application/vnd.github+json")
        .send()
        .await
        .map_err(|e| e.to_string())?
        .error_for_status()
        .map_err(|e| e.to_string())?
        .json()
        .await
        .map_err(|e| e.to_string())?;
    let mut best: Option<AppRelease> = None;
    for r in list {
        if r.draft || (r.prerelease && !beta) {
            continue;
        }
        let v = r.tag_name.trim_start_matches('v').to_string();
        let setup = r.assets.iter().find(|a| a.name == ASSET);
        let sums = r.assets.iter().find(|a| a.name == "SHA256SUMS");
        let (Some(setup), Some(sums)) = (setup, sums) else { continue };
        if best.as_ref().map(|b| compare(&v, &b.version) > 0).unwrap_or(true) {
            best = Some(AppRelease { version: v, setup: setup.browser_download_url.clone(), sums: sums.browser_download_url.clone() });
        }
    }
    Ok(best.filter(|b| compare(&b.version, current()) > 0))
}

pub async fn download(rel: &AppRelease, progress: impl Fn(u64, u64)) -> Result<PathBuf, String> {
    let c = client()?;
    let sums = c.get(&rel.sums).send().await.and_then(|r| r.error_for_status()).map_err(|e| e.to_string())?.text().await.map_err(|e| e.to_string())?;
    let want = sums
        .lines()
        .filter_map(|l| {
            let mut f = l.split_whitespace();
            let h = f.next()?;
            let n = f.next()?;
            (n.trim_start_matches('*') == ASSET).then(|| h.to_lowercase())
        })
        .next()
        .ok_or("SHA256SUMS has no entry for the installer")?;
    let mut resp = c.get(&rel.setup).send().await.and_then(|r| r.error_for_status()).map_err(|e| e.to_string())?;
    let total = resp.content_length().unwrap_or(0);
    let mut h = Sha256::new();
    let mut buf = Vec::new();
    while let Some(chunk) = resp.chunk().await.map_err(|e| e.to_string())? {
        h.update(&chunk);
        buf.extend_from_slice(&chunk);
        if buf.len() > 300 << 20 {
            return Err("The installer is unexpectedly large.".into());
        }
        progress(buf.len() as u64, total);
    }
    if format!("{:x}", h.finalize()) != want {
        return Err("The download is damaged (its checksum does not match). Try again.".into());
    }
    let path = std::env::temp_dir().join(format!("BlockHost-Setup-{}.exe", rel.version));
    tokio::fs::write(&path, &buf).await.map_err(|e| e.to_string())?;
    Ok(path)
}

#[cfg(windows)]
pub fn run_installer(path: &Path) -> Result<(), String> {
    std::process::Command::new(path).args(["/SILENT", "/SUPPRESSMSGBOXES", "/NORESTART"]).spawn().map(|_| ()).map_err(|e| e.to_string())
}

#[cfg(not(windows))]
pub fn run_installer(_path: &Path) -> Result<(), String> {
    Err("Updating the app is only available on Windows.".into())
}

pub fn compare(a: &str, b: &str) -> i32 {
    let split = |v: &str| {
        let v = v.trim_start_matches('v');
        let (core, pre) = v.split_once('-').unwrap_or((v, ""));
        let nums: Vec<u64> = core.split('.').map(|p| p.parse().unwrap_or(0)).collect();
        (nums, pre.to_string())
    };
    let (an, ap) = split(a);
    let (bn, bp) = split(b);
    for i in 0..3 {
        let x = an.get(i).copied().unwrap_or(0);
        let y = bn.get(i).copied().unwrap_or(0);
        if x != y {
            return if x < y { -1 } else { 1 };
        }
    }
    if ap == bp {
        return 0;
    }
    if ap.is_empty() {
        return 1;
    }
    if bp.is_empty() {
        return -1;
    }
    let af: Vec<&str> = ap.split('.').collect();
    let bf: Vec<&str> = bp.split('.').collect();
    for (x, y) in af.iter().zip(bf.iter()) {
        let o = match (x.parse::<u64>(), y.parse::<u64>()) {
            (Ok(x), Ok(y)) => x.cmp(&y),
            (Ok(_), Err(_)) => std::cmp::Ordering::Less,
            (Err(_), Ok(_)) => std::cmp::Ordering::Greater,
            _ => x.cmp(y),
        };
        if o != std::cmp::Ordering::Equal {
            return if o == std::cmp::Ordering::Less { -1 } else { 1 };
        }
    }
    (af.len() as i32 - bf.len() as i32).signum()
}
