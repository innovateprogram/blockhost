use std::cell::RefCell;
use std::collections::VecDeque;
use std::rc::Rc;
use std::sync::atomic::Ordering;

use slint::{Color, ComponentHandle, Model, ModelRc, SharedString, VecModel};

use crate::app::{C, ConsoleMsg};
use crate::chart::{Built, Hover};
use crate::fmt;
use crate::model::*;
use crate::text::{self, StyledLine};
use crate::*;

const MAX_CONSOLE: usize = 1500;

pub fn rgb(v: u32) -> Color {
    Color::from_rgb_u8((v >> 16) as u8, (v >> 8) as u8, v as u8)
}

fn series_color(i: u8, dark: bool) -> Color {
    match (i, dark) {
        (2, true) => rgb(0x4a90d9),
        (2, false) => rgb(0x2f6fb8),
        (_, true) => rgb(0x5fae3e),
        (_, false) => rgb(0x4e9a2f),
    }
}

pub fn server_item(s: &Server, busy: bool, now: chrono::DateTime<chrono::Utc>) -> ServerItem {
    let active = fmt::is_active(&s.state);
    let running = s.state == "running";
    let up = s
        .started_at
        .as_deref()
        .and_then(|t| chrono::DateTime::parse_from_rfc3339(t).ok())
        .map(|t| (now - t.with_timezone(&chrono::Utc)).num_seconds() as f64);
    let ram_bytes = s.ram_mb as f64 * 1048576.0;
    let mut meta = format!("{} {} · Port {} · {} RAM", fmt::type_label(&s.kind), s.version, s.port, fmt::mb(s.ram_mb));
    if s.java_major > 0 {
        meta.push_str(&format!(" · Java {}", s.java_major));
    }
    ServerItem {
        id: s.id.clone().into(),
        name: s.name.clone().into(),
        meta: meta.into(),
        type_label: fmt::type_label(&s.kind).into(),
        version: s.version.clone().into(),
        port: s.port as i32,
        ram_mb: s.ram_mb as i32,
        ram_label: fmt::mb(s.ram_mb).into(),
        java: s.java_major as i32,
        state: s.state.clone().into(),
        kind: fmt::state_kind(&s.state).into(),
        state_label: fmt::state_label(&s.state).into(),
        error: s.error.clone().into(),
        task: s.task.clone().into(),
        players_text: if running { format!("{}/{}", s.player_count, s.max_players) } else { "-".into() }.into(),
        cpu_text: if active { fmt::pct(s.cpu) } else { "-".into() }.into(),
        mem_text: if active { format!("{} / {}", fmt::bytes(s.mem, 1), fmt::mb(s.ram_mb)) } else { "-".into() }.into(),
        row_ram: if active { format!("{} / {}", fmt::bytes(s.mem, 1), fmt::mb(s.ram_mb)) } else { fmt::mb(s.ram_mb) }.into(),
        mem_pct: if ram_bytes > 0.0 { (s.mem / ram_bytes * 100.0) as f32 } else { 0.0 },
        tps_text: s.tps.map(|t| format!("{t:.1}")).unwrap_or_else(|| "-".into()).into(),
        uptime_text: match up {
            Some(u) if active => fmt::duration(u),
            _ => "-".into(),
        }
        .into(),
        players: ModelRc::new(VecModel::from(
            s.players.clone().unwrap_or_default().into_iter().map(SharedString::from).collect::<Vec<_>>(),
        )),
        running,
        active,
        can_start: matches!(s.state.as_str(), "stopped" | "crashed"),
        can_stop: matches!(s.state.as_str(), "running" | "starting"),
        can_delete: matches!(s.state.as_str(), "stopped" | "crashed" | "install_failed"),
        can_kill: matches!(s.state.as_str(), "stopping" | "starting"),
        stopped: matches!(s.state.as_str(), "stopped" | "crashed" | "install_failed"),
        transitional: matches!(s.state.as_str(), "starting" | "stopping" | "installing"),
        is_paper: s.kind == "paper",
        busy,
    }
}

pub fn host_view(s: &HostStats) -> HostView {
    let mem = if s.mem_total > 0.0 { s.mem_used / s.mem_total * 100.0 } else { 0.0 };
    let disk = if s.disk_total > 0.0 { s.disk_used / s.disk_total * 100.0 } else { 0.0 };
    let mut cpu_sub = format!("{} cores", s.cores);
    if let Some(t) = s.temp {
        cpu_sub.push_str(&format!(" · {}°C", t.round() as i64));
    }
    HostView {
        ready: true,
        cpu: s.cpu as f32,
        cpu_text: fmt::pct(s.cpu).into(),
        cpu_sub: cpu_sub.into(),
        mem: mem as f32,
        mem_text: fmt::pct(mem).into(),
        mem_sub: format!("{} / {}", fmt::bytes(s.mem_used, 1), fmt::bytes(s.mem_total, 1)).into(),
        disk: disk as f32,
        disk_text: fmt::pct(disk).into(),
        disk_sub: format!("{} / {}", fmt::bytes(s.disk_used, 1), fmt::bytes(s.disk_total, 1)).into(),
        net_in: fmt::rate(s.net_rx).into(),
        net_out: fmt::rate(s.net_tx).into(),
        uptime: format!("Up {}", fmt::duration(s.uptime)).into(),
    }
}

pub fn chart_view(b: &Built, dark: bool) -> ChartView {
    ChartView {
        ready: b.ready,
        series: ModelRc::new(VecModel::from(
            b.series
                .iter()
                .map(|(l, c, d)| ChartSeries { label: l.clone().into(), color: series_color(*c, dark), commands: d.clone().into() })
                .collect::<Vec<_>>(),
        )),
        y_labels: ModelRc::new(VecModel::from(b.y_labels.iter().map(|s| SharedString::from(s.as_str())).collect::<Vec<_>>())),
        y_pos: ModelRc::new(VecModel::from(b.y_pos.clone())),
        t0: b.t0.clone().into(),
        t1: b.t1.clone().into(),
    }
}

pub fn hover_info(h: Hover, dark: bool) -> HoverInfo {
    HoverInfo {
        valid: h.valid,
        x: h.x,
        time: h.time.into(),
        rows: ModelRc::new(VecModel::from(
            h.rows
                .into_iter()
                .map(|(l, c, v, y, has)| HoverRow { label: l.into(), color: series_color(c, dark), value: v.into(), y, has })
                .collect::<Vec<_>>(),
        )),
    }
}

pub fn line(l: &StyledLine, dark: bool) -> Line {
    line_in(l, if dark { &text::DARK_PAL } else { &text::LIGHT_PAL })
}

fn line_in(l: &StyledLine, pal: &text::Palette) -> Line {
    let spans: Vec<Span> = l
        .iter()
        .map(|seg| {
            let p = text::paint_in(&seg.style, pal);
            Span {
                col: seg.col as i32,
                text: seg.text.clone().into(),
                fg: rgb(p.fg),
                bg: rgb(p.bg.unwrap_or(0)),
                has_bg: p.bg.is_some(),
                bold: seg.style.bold,
                underline: seg.style.underline,
            }
        })
        .collect();
    Line { spans: ModelRc::new(VecModel::from(spans)) }
}

struct ConsoleView {
    raw: VecDeque<StyledLine>,
    rows: VecDeque<usize>,
    model: Rc<VecModel<Line>>,
    cols: usize,
    history: Vec<String>,
    pos: i32,
}

struct TermView {
    model: Rc<VecModel<Line>>,
    prev: Vec<StyledLine>,
}

thread_local! {
    static CONSOLE: RefCell<ConsoleView> = RefCell::new(ConsoleView {
        raw: VecDeque::new(),
        rows: VecDeque::new(),
        model: Rc::new(VecModel::default()),
        cols: 80,
        history: Vec::new(),
        pos: -1,
    });
    static TERM: RefCell<TermView> = RefCell::new(TermView { model: Rc::new(VecModel::default()), prev: Vec::new() });
}

pub fn install(ui: &AppWindow) {
    CONSOLE.with(|c| ui.global::<Srv>().set_console_lines(ModelRc::from(c.borrow().model.clone())));
    TERM.with(|t| ui.global::<Term>().set_rows(ModelRc::from(t.borrow().model.clone())));
}

fn rewrap(cv: &mut ConsoleView, dark: bool) {
    let mut all = Vec::new();
    cv.rows.clear();
    for l in &cv.raw {
        let w = text::wrap(l, cv.cols);
        cv.rows.push_back(w.len());
        all.extend(w.into_iter().map(|r| line(&r, dark)));
    }
    cv.model.set_vec(all);
}

pub fn pump(ui: &AppWindow, c: &C) {
    let dark = ui.global::<Theme>().get_dark();
    let msgs: Vec<ConsoleMsg> = std::mem::take(&mut *c.console_in.lock().unwrap());
    let cols = ui.global::<Srv>().get_console_cols().max(10) as usize;
    CONSOLE.with(|cv| {
        let mut cv = cv.borrow_mut();
        let mut dirty = cv.cols != cols;
        cv.cols = cols;
        let mut appended: Vec<StyledLine> = Vec::new();
        for m in msgs {
            match m {
                ConsoleMsg::Backlog(lines) => {
                    cv.raw = lines.iter().map(|l| text::console_line(l)).collect();
                    while cv.raw.len() > MAX_CONSOLE {
                        cv.raw.pop_front();
                    }
                    appended.clear();
                    dirty = true;
                }
                ConsoleMsg::Line(l) => {
                    let sl = text::console_line(&l);
                    cv.raw.push_back(sl.clone());
                    appended.push(sl);
                }
            }
        }
        if cv.raw.len() > MAX_CONSOLE + 200 {
            while cv.raw.len() > MAX_CONSOLE {
                cv.raw.pop_front();
            }
            dirty = true;
        }
        if dirty {
            rewrap(&mut cv, dark);
        } else if !appended.is_empty() {
            for l in appended {
                let w = text::wrap(&l, cv.cols);
                cv.rows.push_back(w.len());
                for r in w {
                    cv.model.push(line(&r, dark));
                }
            }
        }
    });
    if c.term_dirty.swap(false, Ordering::SeqCst) {
        let (lines, cx, cy, vis, off, title, under) = {
            let t = c.term.lock().unwrap();
            (t.screen.render(), t.screen.cx, t.screen.cy, t.screen.cursor_visible, t.screen.offset, t.screen.title.clone(), t.screen.char_at_cursor())
        };
        let force = TERM.with(|t| t.borrow().prev.len() != lines.len());
        TERM.with(|t| {
            let mut t = t.borrow_mut();
            if force || t.model.row_count() != lines.len() {
                t.model.set_vec(lines.iter().map(|l| line_in(l, &text::UBUNTU_PAL)).collect::<Vec<_>>());
            } else {
                for (i, l) in lines.iter().enumerate() {
                    if !same(&t.prev[i], l) {
                        t.model.set_row_data(i, line_in(l, &text::UBUNTU_PAL));
                    }
                }
            }
            t.prev = lines;
        });
        let tg = ui.global::<Term>();
        tg.set_cursor_col(cx as i32);
        tg.set_cursor_row(cy as i32);
        tg.set_cursor_visible(vis);
        tg.set_scrollback(off as i32);
        tg.set_title(title.into());
        tg.set_cursor_char(under.to_string().into());
    }
}

fn same(a: &StyledLine, b: &StyledLine) -> bool {
    a.len() == b.len() && a.iter().zip(b.iter()).all(|(x, y)| x.col == y.col && x.text == y.text && x.style == y.style)
}

pub fn recolor(ui: &AppWindow) {
    let dark = ui.global::<Theme>().get_dark();
    CONSOLE.with(|cv| rewrap(&mut cv.borrow_mut(), dark));
    TERM.with(|t| {
        let mut t = t.borrow_mut();
        t.prev.clear();
    });
}

pub fn history_push(cmd: &str) {
    CONSOLE.with(|cv| {
        let mut cv = cv.borrow_mut();
        if cv.history.last().map(|l| l != cmd).unwrap_or(true) {
            cv.history.push(cmd.to_string());
        }
        if cv.history.len() > 100 {
            cv.history.remove(0);
        }
        cv.pos = -1;
    });
}

pub fn history(dir: i32, current: &str) -> String {
    CONSOLE.with(|cv| {
        let mut cv = cv.borrow_mut();
        let n = cv.history.len() as i32;
        if n == 0 {
            return current.to_string();
        }
        if dir < 0 {
            cv.pos = if cv.pos < 0 { n - 1 } else { (cv.pos - 1).max(0) };
            cv.history[cv.pos as usize].clone()
        } else {
            if cv.pos < 0 {
                return current.to_string();
            }
            cv.pos += 1;
            if cv.pos >= n {
                cv.pos = -1;
                String::new()
            } else {
                cv.history[cv.pos as usize].clone()
            }
        }
    })
}
