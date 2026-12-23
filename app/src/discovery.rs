#[cfg(not(target_os = "ios"))]
use std::time::Duration;

#[cfg(not(target_os = "ios"))]
use mdns_sd::{ServiceDaemon, ServiceEvent};

#[derive(Clone, Debug)]
pub struct Found {
    pub name: String,
    pub address: String,
    pub host: String,
}

#[cfg(target_os = "ios")]
pub fn browse(_secs: u64) -> Vec<Found> {
    Vec::new()
}

#[cfg(not(target_os = "ios"))]
pub fn browse(secs: u64) -> Vec<Found> {
    let Ok(d) = ServiceDaemon::new() else { return Vec::new() };
    let Ok(rx) = d.browse("_blockhost._tcp.local.") else {
        let _ = d.shutdown();
        return Vec::new();
    };
    let mut out: Vec<Found> = Vec::new();
    let end = std::time::Instant::now() + Duration::from_secs(secs);
    loop {
        let left = end.saturating_duration_since(std::time::Instant::now());
        if left.is_zero() {
            break;
        }
        match rx.recv_timeout(left) {
            Ok(ServiceEvent::ServiceResolved(info)) => {
                let host = info.get_hostname().trim_end_matches('.').to_string();
                let mut v4: Vec<_> = info.get_addresses_v4().into_iter().collect();
                v4.sort();
                let Some(ip) = v4.first() else { continue };
                let port = info.get_port();
                let address = if port == 443 { ip.to_string() } else { format!("{ip}:{port}") };
                let full = info.get_fullname();
                let inst = full.split("._blockhost").next().unwrap_or(full).replace("\\032", " ").replace("\\.", ".");
                let name = inst.trim_start_matches("BlockHost on ").to_string();
                if !out.iter().any(|f| f.address == address) {
                    out.push(Found { name, address, host });
                }
            }
            Ok(_) => {}
            Err(_) => break,
        }
    }
    let _ = d.stop_browse("_blockhost._tcp.local.");
    let _ = d.shutdown();
    out
}
