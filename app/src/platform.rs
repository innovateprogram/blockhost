use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};

static PHONE: AtomicBool = AtomicBool::new(cfg!(target_os = "ios"));

pub fn phone() -> bool {
    PHONE.load(Ordering::Relaxed)
}

pub fn set_phone() {
    PHONE.store(true, Ordering::Relaxed);
}

pub const CAN_TRANSFER: bool = cfg!(any(windows, target_os = "ios"));

#[cfg(windows)]
pub fn notify(title: &str, body: &str) {
    let _ = notify_rust::Notification::new().appname("BlockHost").summary(title).body(body).show();
}

#[cfg(not(windows))]
pub fn notify(_title: &str, _body: &str) {}

#[cfg(windows)]
pub async fn save_dialog(name: &str) -> Option<PathBuf> {
    rfd::AsyncFileDialog::new().set_file_name(name).save_file().await.map(|f| f.path().to_path_buf())
}

#[cfg(target_os = "ios")]
pub async fn save_dialog(name: &str) -> Option<PathBuf> {
    let name = name.rsplit('/').next().filter(|n| !n.is_empty() && *n != "..")?;
    crate::ios::keep_awake(true);
    Some(std::env::temp_dir().join(name))
}

#[cfg(not(any(windows, target_os = "ios")))]
pub async fn save_dialog(_name: &str) -> Option<PathBuf> {
    None
}

pub fn finish_save(_file: &std::path::Path, _ok: bool) {
    #[cfg(target_os = "ios")]
    {
        crate::ios::keep_awake(false);
        if _ok {
            crate::ios::share(_file.to_path_buf());
        } else {
            let _ = std::fs::remove_file(_file);
        }
    }
}

pub fn keep_awake(_on: bool) {
    #[cfg(target_os = "ios")]
    crate::ios::keep_awake(_on);
}

pub fn set_appearance(_choice: i32) {
    #[cfg(target_os = "ios")]
    crate::ios::set_appearance(_choice);
}

pub fn take_link() -> Option<String> {
    #[cfg(target_os = "ios")]
    return crate::ios::take_link();
    #[cfg(not(target_os = "ios"))]
    None
}

#[cfg(windows)]
pub async fn open_dialog() -> Vec<PathBuf> {
    rfd::AsyncFileDialog::new()
        .set_title("Upload files")
        .pick_files()
        .await
        .map(|v| v.into_iter().map(|f| f.path().to_path_buf()).collect())
        .unwrap_or_default()
}

#[cfg(target_os = "ios")]
pub async fn open_dialog() -> Vec<PathBuf> {
    crate::ios::pick_files().await
}

#[cfg(not(any(windows, target_os = "ios")))]
pub async fn open_dialog() -> Vec<PathBuf> {
    Vec::new()
}

#[cfg(windows)]
pub fn clipboard() -> Option<String> {
    arboard::Clipboard::new().ok()?.get_text().ok()
}

#[cfg(windows)]
pub fn set_clipboard(text: &str) -> bool {
    arboard::Clipboard::new().and_then(|mut c| c.set_text(text.replace('\n', "\r\n"))).is_ok()
}

#[cfg(target_os = "ios")]
pub fn clipboard() -> Option<String> {
    crate::ios::clipboard()
}

#[cfg(target_os = "ios")]
pub fn set_clipboard(text: &str) -> bool {
    crate::ios::set_clipboard(text);
    true
}

#[cfg(not(any(windows, target_os = "ios")))]
static LOCAL_CLIPBOARD: std::sync::Mutex<String> = std::sync::Mutex::new(String::new());

#[cfg(not(any(windows, target_os = "ios")))]
pub fn clipboard() -> Option<String> {
    let t = LOCAL_CLIPBOARD.lock().ok()?.clone();
    (!t.is_empty()).then_some(t)
}

#[cfg(not(any(windows, target_os = "ios")))]
pub fn set_clipboard(text: &str) -> bool {
    LOCAL_CLIPBOARD.lock().map(|mut c| *c = text.to_string()).is_ok()
}

pub fn open_url(url: &str) {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        let _ = std::process::Command::new("rundll32").args(["url.dll,FileProtocolHandler", url]).creation_flags(0x08000000).spawn();
    }
    #[cfg(target_os = "ios")]
    crate::ios::open_url(url);
    #[cfg(not(any(windows, target_os = "ios")))]
    {
        let _ = std::process::Command::new("xdg-open").arg(url).spawn();
    }
}

#[cfg(windows)]
pub struct Tray {
    _icon: tray_icon::TrayIcon,
    pub open_id: tray_icon::menu::MenuId,
    pub quit_id: tray_icon::menu::MenuId,
}

#[cfg(windows)]
pub fn tray() -> Option<Tray> {
    use tray_icon::menu::{Menu, MenuItem, PredefinedMenuItem};
    let img = image_rgba();
    let icon = tray_icon::Icon::from_rgba(img, 32, 32).ok()?;
    let menu = Menu::new();
    let open = MenuItem::new("Open BlockHost", true, None);
    let quit = MenuItem::new("Quit", true, None);
    menu.append_items(&[&open, &PredefinedMenuItem::separator(), &quit]).ok()?;
    let t = tray_icon::TrayIconBuilder::new().with_tooltip("BlockHost").with_icon(icon).with_menu(Box::new(menu)).build().ok()?;
    Some(Tray { _icon: t, open_id: open.id().clone(), quit_id: quit.id().clone() })
}

#[cfg(windows)]
fn image_rgba() -> Vec<u8> {
    let mut v = vec![0u8; 32 * 32 * 4];
    let blocks = [(4, 4, 0x5fae3e), (17, 4, 0xe6e6e6), (4, 17, 0x8a8a8a), (17, 17, 0x5fae3e)];
    for (bx, by, c) in blocks {
        for y in by..by + 11 {
            for x in bx..bx + 11 {
                let i = (y * 32 + x) * 4;
                v[i] = (c >> 16) as u8;
                v[i + 1] = (c >> 8) as u8;
                v[i + 2] = c as u8;
                v[i + 3] = 255;
            }
        }
    }
    v
}
