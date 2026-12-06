use chrono::{Local, TimeZone};

pub fn bytes(n: f64, digits: usize) -> String {
    let units = ["B", "KB", "MB", "GB", "TB"];
    let mut n = n;
    let mut i = 0;
    while n >= 1024.0 && i < units.len() - 1 {
        n /= 1024.0;
        i += 1;
    }
    if i == 0 { format!("{:.0} {}", n, units[i]) } else { format!("{:.*} {}", digits, n, units[i]) }
}

pub fn rate(n: f64) -> String {
    format!("{}/s", bytes(n, 1))
}

pub fn pct(n: f64) -> String {
    format!("{}%", n.round() as i64)
}

pub fn mb(n: i64) -> String {
    if n >= 1024 {
        if n % 1024 == 0 { format!("{} GB", n / 1024) } else { format!("{:.1} GB", n as f64 / 1024.0) }
    } else {
        format!("{n} MB")
    }
}

pub fn duration(seconds: f64) -> String {
    let s = seconds.max(0.0).floor() as i64;
    let d = s / 86400;
    let h = (s % 86400) / 3600;
    let m = (s % 3600) / 60;
    if d > 0 {
        format!("{d}d {h}h")
    } else if h > 0 {
        format!("{h}h {m}m")
    } else if m > 0 {
        format!("{m}m")
    } else {
        format!("{s}s")
    }
}

pub fn clock(ts: i64) -> String {
    Local.timestamp_opt(ts, 0).single().map(|t| t.format("%H:%M").to_string()).unwrap_or_default()
}

pub fn when(ts: i64) -> String {
    Local.timestamp_opt(ts, 0).single().map(|t| t.format("%d %b %Y, %H:%M").to_string()).unwrap_or_default()
}

pub fn short_date(s: &str) -> String {
    chrono::DateTime::parse_from_rfc3339(s)
        .map(|t| t.with_timezone(&Local).format("%d/%m/%Y, %H:%M").to_string())
        .unwrap_or_default()
}

pub fn backup_label(name: &str) -> String {
    let b = name.as_bytes();
    if b.len() < 19 {
        return name.to_string();
    }
    let p = |a: usize, l: usize| name.get(a..a + l).and_then(|s| s.parse::<u32>().ok());
    let ok = b[4] == b'-' && b[7] == b'-' && b[10] == b'_' && b[13] == b'-' && b[16] == b'-';
    if let (true, Some(y), Some(mo), Some(d), Some(h), Some(mi), Some(se)) =
        (ok, p(0, 4), p(5, 2), p(8, 2), p(11, 2), p(14, 2), p(17, 2))
    {
        if let Some(t) = Local.with_ymd_and_hms(y as i32, mo, d, h, mi, se).single() {
            return t.format("%d %b %Y, %H:%M").to_string();
        }
    }
    name.to_string()
}

pub fn type_label(t: &str) -> &'static str {
    match t {
        "vanilla" => "Vanilla",
        "paper" => "Paper",
        "fabric" => "Fabric",
        _ => "Server",
    }
}

pub fn state_label(s: &str) -> &'static str {
    match s {
        "installing" => "Installing",
        "install_failed" => "Install failed",
        "stopped" => "Stopped",
        "starting" => "Starting",
        "running" => "Running",
        "stopping" => "Stopping",
        "crashed" => "Crashed",
        _ => "Unknown",
    }
}

pub fn state_kind(s: &str) -> &'static str {
    match s {
        "running" => "on",
        "crashed" | "install_failed" => "bad",
        "starting" | "stopping" | "installing" => "busy",
        _ => "off",
    }
}

pub fn is_active(s: &str) -> bool {
    matches!(s, "running" | "starting" | "stopping")
}

pub fn ram_warn(ram: i64, safe: i64) -> String {
    if ram > safe {
        format!(
            "{} is more than total RAM minus 2 GB ({}). The system and other servers may run out of memory.",
            mb(ram),
            mb(safe)
        )
    } else {
        String::new()
    }
}

pub fn max_ram(total_mb: i64) -> i64 {
    1024.max((total_mb - 1024) / 256 * 256)
}

pub fn safe_ram(total_mb: i64) -> i64 {
    0.max(total_mb - 2048)
}
