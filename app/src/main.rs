#![cfg_attr(windows, windows_subsystem = "windows")]

slint::include_modules!();

mod alerts;
mod api;
mod app;
mod chart;
mod ddns;
mod discovery;
mod fmt;
#[cfg(target_os = "ios")]
mod ios;
mod model;
mod offsite;
mod pages;
mod plugins;
mod route;
mod selfupdate;
mod platform;
mod store;
mod tasks;
mod term;
mod text;
mod view;

use std::sync::atomic::{AtomicBool, AtomicU64};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use slint::platform::Key;
use slint::{ComponentHandle, SharedString};

use app::{C, Ctl};

fn keyboard_env() {
    let Ok(s) = std::fs::read_to_string("/etc/default/keyboard") else { return };
    for line in s.lines() {
        let Some((k, v)) = line.split_once('=') else { continue };
        let v = v.trim().trim_matches('"').to_string();
        let var = match k.trim() {
            "XKBLAYOUT" => "XKB_DEFAULT_LAYOUT",
            "XKBVARIANT" => "XKB_DEFAULT_VARIANT",
            "XKBMODEL" => "XKB_DEFAULT_MODEL",
            "XKBOPTIONS" => "XKB_DEFAULT_OPTIONS",
            _ => continue,
        };
        if !v.is_empty() && std::env::var_os(var).is_none() {
            unsafe { std::env::set_var(var, v) };
        }
    }
}

fn key_bytes(c: &C, text: &str, ctrl: bool, alt: bool, shift: bool) -> Option<Vec<u8>> {
    let ch = text.chars().next()?;
    let app = c.term_app_cursor();
    let arrow = |l: char| if app { format!("\x1bO{l}") } else { format!("\x1b[{l}") };
    let k = |key: Key| ch == char::from(key);
    let seq: String = if k(Key::Return) {
        "\r".into()
    } else if k(Key::Backspace) {
        if ctrl { "\x08".into() } else { "\x7f".into() }
    } else if k(Key::Tab) {
        "\t".into()
    } else if k(Key::Backtab) {
        "\x1b[Z".into()
    } else if k(Key::Escape) {
        "\x1b".into()
    } else if k(Key::Delete) {
        "\x1b[3~".into()
    } else if k(Key::UpArrow) {
        arrow('A')
    } else if k(Key::DownArrow) {
        arrow('B')
    } else if k(Key::RightArrow) {
        arrow('C')
    } else if k(Key::LeftArrow) {
        arrow('D')
    } else if k(Key::Home) {
        "\x1b[H".into()
    } else if k(Key::End) {
        "\x1b[F".into()
    } else if k(Key::PageUp) {
        if shift {
            c.term_scroll(10);
            return Some(Vec::new());
        }
        "\x1b[5~".into()
    } else if k(Key::PageDown) {
        if shift {
            c.term_scroll(-10);
            return Some(Vec::new());
        }
        "\x1b[6~".into()
    } else if k(Key::Insert) {
        "\x1b[2~".into()
    } else if k(Key::F1) {
        "\x1bOP".into()
    } else if k(Key::F2) {
        "\x1bOQ".into()
    } else if k(Key::F3) {
        "\x1bOR".into()
    } else if k(Key::F4) {
        "\x1bOS".into()
    } else if k(Key::F5) {
        "\x1b[15~".into()
    } else if k(Key::F6) {
        "\x1b[17~".into()
    } else if k(Key::F7) {
        "\x1b[18~".into()
    } else if k(Key::F8) {
        "\x1b[19~".into()
    } else if k(Key::F9) {
        "\x1b[20~".into()
    } else if k(Key::F10) {
        "\x1b[21~".into()
    } else if k(Key::F11) {
        "\x1b[23~".into()
    } else if k(Key::F12) {
        "\x1b[24~".into()
    } else if ('\u{F700}'..='\u{F8FF}').contains(&ch) || (ch as u32) < 0x20 && ch != ' ' {
        return None;
    } else if ctrl && !alt {
        if shift && (ch == 'V' || ch == 'v') {
            c.term_paste();
            return Some(Vec::new());
        }
        let l = ch.to_ascii_lowercase();
        let b = match l {
            'a'..='z' => l as u8 - b'a' + 1,
            ' ' | '@' | '2' => 0,
            '[' | '3' => 0x1b,
            '\\' | '4' => 0x1c,
            ']' | '5' => 0x1d,
            '^' | '6' => 0x1e,
            '_' | '-' | '7' => 0x1f,
            '8' => 0x7f,
            _ => return None,
        };
        return Some(vec![b]);
    } else {
        text.to_string()
    };
    let mut out = Vec::new();
    if alt && !ctrl {
        out.push(0x1b);
    }
    out.extend(seq.as_bytes());
    Some(out)
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let kiosk = args.iter().any(|a| a == "--kiosk");
    let direct = args.iter().position(|a| a == "--local").and_then(|i| args.get(i + 1).cloned());
    let windowed = args.iter().any(|a| a == "--window");
    let to_tray = args.iter().any(|a| a == "--tray");
    if args.iter().any(|a| a == "--phone") {
        platform::set_phone();
    }
    #[cfg(target_os = "ios")]
    ios::before_start();
    if std::env::var_os("SLINT_BACKEND").is_none() {
        let b = if cfg!(target_os = "ios") {
            "winit-skia"
        } else if kiosk && !windowed {
            "linuxkms-software"
        } else {
            "winit-software"
        };
        unsafe { std::env::set_var("SLINT_BACKEND", b) };
    }
    if kiosk {
        keyboard_env();
    }

    #[allow(deprecated)]
    let _ = rustls::crypto::ring::default_provider().install_default();
    let rt = tokio::runtime::Builder::new_multi_thread().worker_threads(2).enable_all().build().expect("tokio runtime");
    let ui = AppWindow::new().expect("window");
    let store = store::Store::open(kiosk);
    ui.global::<Theme>().set_phone(platform::phone());
    if store.data.theme == "light" {
        ui.global::<Theme>().set_dark(false);
    }
    view::install(&ui);
    ui.global::<Shell>().set_kiosk(kiosk);

    let c: C = Arc::new(Ctl {
        rt: rt.handle().clone(),
        weak: ui.as_weak(),
        kiosk,
        direct,
        st: Mutex::new(app::St { range: 0, page: "dashboard".into(), tab: "console".into(), ..Default::default() }),
        store: Mutex::new(store),
        charts: Mutex::new(Default::default()),
        epoch: AtomicU64::new(0),
        page_tasks: Mutex::new(Vec::new()),
        conn_tasks: Mutex::new(Vec::new()),
        idle: AtomicBool::new(false),
        console_in: Mutex::new(Vec::new()),
        console_tx: Mutex::new(None),
        term: Mutex::new(term::Term::new(80, 24)),
        term_dirty: AtomicBool::new(true),
        term_tx: Mutex::new(None),
        upload_tx: Mutex::new(None),
        task_wake: Arc::new(tokio::sync::Notify::new()),
        kick: Arc::new(tokio::sync::Notify::new()),
        routing: AtomicBool::new(false),
        system_dark: AtomicBool::new(true),
    });

    wire(&ui, &c);

    let pump = slint::Timer::default();
    {
        let c = c.clone();
        let w = ui.as_weak();
        let mut first = true;
        pump.start(slint::TimerMode::Repeated, Duration::from_millis(40), move || {
            if let Some(ui) = w.upgrade() {
                if std::mem::take(&mut first) && platform::phone() {
                    #[cfg(target_os = "ios")]
                    ios::after_start();
                    let appearance = match c.store.lock().unwrap().data.theme.as_str() {
                        "light" => 1,
                        "dark" => 2,
                        _ => 0,
                    };
                    platform::set_appearance(appearance);
                }
                view::pump(&ui, &c);
                if let Some(link) = platform::take_link() {
                    c.open_link(&link);
                }
            }
        });
    }

    #[cfg(windows)]
    let _tray = windows_shell(&ui, &c);

    #[cfg(windows)]
    let hidden = to_tray && _tray.is_some();
    #[cfg(not(windows))]
    let hidden = to_tray && false;

    c.system_theme(ui.get_system_dark());
    c.start();
    if !hidden {
        ui.show().expect("show");
    }
    slint::run_event_loop_until_quit().expect("event loop");
    rt.shutdown_timeout(Duration::from_millis(200));
}

#[cfg(windows)]
fn windows_shell(ui: &AppWindow, c: &C) -> Option<(platform::Tray, slint::Timer)> {
    use slint::winit_030::{EventResult, WinitWindowAccessor, winit::event::WindowEvent};
    {
        let c = c.clone();
        ui.window().on_winit_window_event(move |_, ev| {
            match ev {
                WindowEvent::HoveredFile(_) => c.set_dragging(true),
                WindowEvent::HoveredFileCancelled => c.set_dragging(false),
                WindowEvent::DroppedFile(p) => {
                    c.set_dragging(false);
                    c.queue_upload(p.clone());
                }
                _ => {}
            }
            EventResult::Propagate
        });
    }
    let tray = platform::tray()?;
    ui.window().on_close_requested(|| slint::CloseRequestResponse::HideWindow);
    let timer = slint::Timer::default();
    let w = ui.as_weak();
    let (open, quit) = (tray.open_id.clone(), tray.quit_id.clone());
    timer.start(slint::TimerMode::Repeated, Duration::from_millis(150), move || {
        while let Ok(ev) = tray_icon::menu::MenuEvent::receiver().try_recv() {
            if ev.id == quit {
                let _ = slint::quit_event_loop();
            } else if ev.id == open {
                if let Some(ui) = w.upgrade() {
                    let _ = ui.show();
                }
            }
        }
        while let Ok(ev) = tray_icon::TrayIconEvent::receiver().try_recv() {
            if let tray_icon::TrayIconEvent::DoubleClick { .. } = ev {
                if let Some(ui) = w.upgrade() {
                    let _ = ui.show();
                }
            }
        }
    });
    Some((tray, timer))
}

fn wire(ui: &AppWindow, c: &C) {
    macro_rules! cb {
        ($c:ident; $($arg:ident),* => $body:expr) => {{
            let $c = $c.clone();
            move |$($arg),*| { let $c = &$c; $body }
        }};
    }

    ui.global::<Util>().on_find_prefix(|list, prefix, from| Ctl::find_prefix(list, &prefix, from));
    ui.global::<Util>().on_search(|list, query| Ctl::search(list, &query));
    ui.global::<Util>().on_grid_text(|lines, r0, c0, r1, c1| Ctl::grid_text(lines, r0, c0, r1, c1));
    ui.global::<Util>().on_word_at(|lines, r, c| Ctl::word_at(lines, r, c));

    let sh = ui.global::<Shell>();
    sh.on_navigate(cb!(c; p => c.navigate(&p)));
    sh.on_open_server(cb!(c; id, tab => c.open_server(id.to_string(), tab.to_string())));
    sh.on_toggle_theme(cb!(c; => c.theme_toggle()));
    sh.on_switch_server(cb!(c; => c.switch_server()));
    sh.on_activity(cb!(c; => c.activity()));
    sh.on_set_appearance(cb!(c; i => c.set_appearance(i)));
    sh.on_system_theme(cb!(c; dark => c.system_theme(dark)));
    sh.on_edit(cb!(c; what => c.edit_keys(&what)));
    sh.on_chart_hover(cb!(c; id, x => c.hover(&id, x)));

    let a = ui.global::<Auth>();
    a.on_submit(cb!(c; => c.auth_submit()));
    a.on_finish(cb!(c; => {
        let w = c.weak.clone();
        if let Some(ui) = w.upgrade() { ui.global::<Auth>().set_warnings(app::strings(Vec::new())); }
        c.enter()
    }));

    let cn = ui.global::<Connect>();
    cn.on_connect_address(cb!(c; => {
        let addr = c.weak.upgrade().map(|u| u.global::<Connect>().get_address().to_string()).unwrap_or_default();
        c.connect(addr)
    }));
    cn.on_connect_host(cb!(c; id => c.connect(id.to_string())));
    cn.on_forget_host(cb!(c; id => c.forget_host(id.to_string())));
    cn.on_trust(cb!(c; => c.trust()));
    cn.on_cancel(cb!(c; => {
        c.st.lock().unwrap().pending_pin = None;
        c.ui(|ui| ui.global::<Connect>().set_step("list".into()))
    }));
    cn.on_rescan(cb!(c; => c.rescan()));

    let w = ui.global::<Wifi>();
    w.on_scan(cb!(c; => c.wifi_scan()));
    w.on_choose(cb!(c; item => c.wifi_choose(item)));
    w.on_choose_hidden(cb!(c; => c.wifi_hidden()));
    w.on_connect(cb!(c; => c.wifi_connect()));
    w.on_forget(cb!(c; s => c.wifi_forget(s.to_string())));
    w.on_skip(cb!(c; => c.wifi_done()));
    w.on_refresh(cb!(c; => c.wifi_refresh(false)));

    let d = ui.global::<Dash>();
    d.on_act(cb!(c; id, action => c.dash_act(id.to_string(), action.to_string())));
    d.on_set_range(cb!(c; i => c.set_range(i)));

    let n = ui.global::<NewSrv>();
    n.on_set_kind(cb!(c; k => {
        if let Some(ui) = c.weak.upgrade() { ui.global::<NewSrv>().set_kind(k.clone()); }
        c.load_versions(k.to_string())
    }));
    n.on_set_unstable(cb!(c; v => c.filter_versions(Some(v))));
    n.on_ram_changed(cb!(c; v => c.new_ram(v)));
    n.on_submit(cb!(c; => c.create_server()));
    n.on_open_eula(cb!(c; => c.open_url("https://aka.ms/MinecraftEULA")));

    let s = ui.global::<Srv>();
    s.on_act(cb!(c; a => c.srv_act(a.to_string())));
    s.on_send_command(cb!(c; => {
        let Some(ui) = c.weak.upgrade() else { return };
        let sv = ui.global::<Srv>();
        let cmd = sv.get_command().trim().to_string();
        if cmd.is_empty() || !sv.get_console_connected() { return; }
        view::history_push(&cmd);
        sv.set_command(SharedString::new());
        sv.set_follow(true);
        sv.set_console_error(SharedString::new());
        c.send_command(cmd)
    }));
    s.on_history(cb!(c; dir => {
        let cur = c.weak.upgrade().map(|u| u.global::<Srv>().get_command().to_string()).unwrap_or_default();
        SharedString::from(view::history(dir, &cur))
    }));
    s.on_delete_server(cb!(c; b => c.delete_server(b)));

    let f = ui.global::<Files>();
    f.on_open(cb!(c; i => c.files_cb("open", i)));
    f.on_go(cb!(c; i => c.files_cb("go", i)));
    f.on_up(cb!(c; => c.files_cb("up", 0)));
    f.on_toggle(cb!(c; i => c.files_cb("toggle", i)));
    f.on_upload(cb!(c; => c.upload_pick()));
    f.on_download(cb!(c; i => c.files_cb("download", i)));
    f.on_extract(cb!(c; i => c.files_cb("extract", i)));
    f.on_ask_rename(cb!(c; i => c.files_cb("rename", i)));
    f.on_ask_delete(cb!(c; i => c.files_cb("delete", i)));
    f.on_ask_delete_selected(cb!(c; => c.ask_delete_selected()));
    f.on_ask_mkdir(cb!(c; => c.ask_mkdir()));
    f.on_confirm(cb!(c; => c.files_confirm()));
    f.on_close_modal(cb!(c; => c.close_modal()));
    f.on_editor_edited(cb!(c; t => c.editor_edited(t.to_string())));
    f.on_save_editor(cb!(c; => c.save_editor()));

    let b = ui.global::<Backups>();
    b.on_backup_now(cb!(c; => c.backup_now()));
    b.on_set_enabled(cb!(c; v => c.sched_set("enabled", v as i32)));
    b.on_set_interval(cb!(c; i => c.sched_set("interval", i)));
    b.on_set_keep(cb!(c; i => c.sched_set("keep", i)));
    b.on_save_schedule(cb!(c; => c.save_schedule()));
    b.on_ask_restore(cb!(c; n => c.backup_ask("restore", n.to_string())));
    b.on_ask_delete(cb!(c; n => c.backup_ask("delete", n.to_string())));
    b.on_download(cb!(c; n => c.backup_download(n.to_string())));
    b.on_confirm(cb!(c; => c.backup_confirm()));

    let g = ui.global::<SrvSet>();
    g.on_general_edited(cb!(c; => c.general_edited()));
    g.on_save_general(cb!(c; => c.save_general()));
    g.on_set_field(cb!(c; k, v => c.set_field(k.to_string(), v.to_string())));
    g.on_save_props(cb!(c; => c.save_props()));
    g.on_reset_props(cb!(c; => c.reset_props()));
    g.on_add_player(cb!(c; l, n => c.change_player(l.to_string(), n.to_string(), true)));
    g.on_remove_player(cb!(c; l, n => c.change_player(l.to_string(), n.to_string(), false)));
    g.on_pregen(cb!(c; => c.pregen(false)));
    g.on_set_crossplay(cb!(c; v => c.set_crossplay(v)));
    g.on_cancel_pregen(cb!(c; => c.pregen(true)));
    g.on_set_public(cb!(c; v => c.public_action(Some(v))));
    g.on_check_public(cb!(c; => c.public_action(None)));

    let t = ui.global::<Term>();
    t.on_resized(cb!(c; cols, rows => c.term_resized(cols, rows)));
    t.on_key(cb!(c; e => {
        c.activity();
        let m = &e.modifiers;
        let held = c.term_ctrl(&e.text);
        match key_bytes(c, &e.text, m.control || held, m.alt, m.shift) {
            Some(b) => { c.term_send(b); true }
            None => false,
        }
    }));
    t.on_press(cb!(c; k => {
        c.activity();
        let held = c.term_ctrl(&k);
        if let Some(b) = key_bytes(c, &k, held, false, false) {
            c.term_send(b);
        }
    }));
    t.on_reconnect(cb!(c; => c.open_terminal()));
    t.on_paste(cb!(c; => c.term_paste()));
    ui.global::<Util>().on_copy(cb!(c; t => c.copy_text(&t)));
    t.on_scroll(cb!(c; n => c.term_scroll(n)));

    let al = ui.global::<Alerts>();
    al.on_set_enabled(cb!(c; v => c.alerts_enable(v)));
    al.on_set_kind(cb!(c; id, v => c.alerts_kind(id.to_string(), v)));
    al.on_copy_topic(cb!(c; => c.alerts_copy()));
    al.on_get_app(cb!(c; => c.alerts_app()));
    al.on_test(cb!(c; => c.alerts_test()));
    al.on_new_topic(cb!(c; => c.alerts_new_topic()));
    al.on_save_server(cb!(c; => c.alerts_server()));
    ui.global::<Route>().on_save_other(cb!(c; => c.save_other()));

    let os = ui.global::<Offsite>();
    os.on_set_kind(cb!(c; i => c.offsite_set_kind(i)));
    os.on_set_drive(cb!(c; i => c.offsite_set_drive(i)));
    os.on_set_keep(cb!(c; i => c.offsite_set_keep(i)));
    os.on_refresh(cb!(c; => c.offsite_refresh()));
    os.on_save(cb!(c; => c.offsite_save()));

    let pl = ui.global::<Plugins>();
    pl.on_search(cb!(c; q => c.plugins_search(q.to_string(), 0, true)));
    pl.on_more(cb!(c; => c.plugins_more()));
    pl.on_install(cb!(c; id => c.plugins_job("install", id.to_string())));
    pl.on_update(cb!(c; f => c.plugins_job("update", f.to_string())));
    pl.on_toggle(cb!(c; f, v => c.plugins_toggle(f.to_string(), v)));
    pl.on_ask_remove(cb!(c; f => c.ui(move |ui| ui.global::<Plugins>().set_remove_file(f))));
    pl.on_confirm_remove(cb!(c; => c.plugins_remove()));

    let dn = ui.global::<Ddns>();
    dn.on_select(cb!(c; i => c.ddns_select(i)));
    dn.on_set_field(cb!(c; k, v => c.ddns_set_field(k.to_string(), v.to_string())));
    dn.on_save(cb!(c; => c.ddns_action("save")));
    dn.on_update(cb!(c; => c.ddns_action("update")));

    let tk = ui.global::<Tasks>();
    tk.on_new_task(cb!(c; => c.task_new()));
    tk.on_edit(cb!(c; id => c.task_edit(id.to_string())));
    tk.on_save(cb!(c; => c.task_save()));
    tk.on_run(cb!(c; id => c.task_action("run", id.to_string(), false)));
    tk.on_stop(cb!(c; id => c.task_action("stop", id.to_string(), false)));
    tk.on_ask_delete(cb!(c; id => c.task_action("ask-delete", id.to_string(), false)));
    tk.on_delete(cb!(c; => c.task_delete()));
    tk.on_set_enabled(cb!(c; id, on => c.task_action("enabled", id.to_string(), on)));
    tk.on_toggle_log(cb!(c; id => c.task_action("log", id.to_string(), false)));
    tk.on_add_step(cb!(c; => c.task_step("add", 0, 0, String::new())));
    tk.on_remove_step(cb!(c; i => c.task_step("remove", i, 0, String::new())));
    tk.on_move_step(cb!(c; i, d => c.task_step("move", i, d, String::new())));
    tk.on_set_step_kind(cb!(c; i, k => c.task_step("kind", i, k, String::new())));
    tk.on_set_step_server(cb!(c; i, s => c.task_step("server", i, s, String::new())));
    tk.on_set_step_command(cb!(c; i, t => c.task_step("command", i, 0, t.to_string())));
    tk.on_set_step_seconds(cb!(c; i, t => c.task_step("seconds", i, 0, t.to_string())));
    tk.on_toggle_day(cb!(c; d => c.task_step("day", 0, d, String::new())));

    let up = ui.global::<Upd>();
    up.on_check(cb!(c; => c.update_action("check")));
    up.on_set_beta(cb!(c; v => c.update_action(if v { "beta-on" } else { "beta-off" })));
    up.on_apply(cb!(c; => c.update_action("apply")));
    up.on_notes(cb!(c; => c.update_notes()));
    up.on_app_update(cb!(c; => c.app_update()));
    up.on_app_check(cb!(c; => c.app_check_now(true)));

    let ts = ui.global::<Ts>();
    ts.on_set(cb!(c; v => c.ts_action(if v { "on" } else { "off" })));
    ts.on_open_link(cb!(c; => c.ts_open_link()));
    ts.on_sign_out(cb!(c; => c.ts_action("logout")));

    let y = ui.global::<Sys>();
    y.on_save_hostname(cb!(c; => c.sys_cb("hostname", String::new())));
    y.on_save_ssh_port(cb!(c; => c.sys_cb("ssh-port", String::new())));
    y.on_save_timezone(cb!(c; => c.sys_cb("timezone", String::new())));
    y.on_set_display(cb!(c; m => c.sys_cb("display", m.to_string())));
    y.on_set_browser(cb!(c; v => c.sys_cb("browser", if v { "on".into() } else { "off".into() })));
    y.on_set_ssh(cb!(c; v => c.sys_cb("ssh", if v { "on".into() } else { "off".into() })));
    y.on_set_samba(cb!(c; v => c.sys_cb("samba", if v { "on".into() } else { "off".into() })));
    y.on_enable_samba(cb!(c; => c.sys_cb("samba-enable", String::new())));
    y.on_start_update(cb!(c; => c.sys_cb("update", String::new())));
    y.on_ask_power(cb!(c; a => c.sys_cb("ask-power", a.to_string())));
    y.on_power(cb!(c; => c.sys_cb("power", String::new())));
    y.on_change_password(cb!(c; => c.sys_cb("password", String::new())));
    y.on_logout(cb!(c; => c.logout()));
    y.on_ask_revoke(cb!(c; id => c.sys_cb("ask-revoke", id.to_string())));
    y.on_revoke(cb!(c; => c.sys_cb("revoke", String::new())));
}
