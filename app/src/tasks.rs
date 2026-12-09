use std::time::Duration;

use serde_json::json;
use slint::{ComponentHandle, SharedString};

use crate::api::enc;
use crate::app::{C, model, strings};
use crate::model::*;
use crate::*;

const KINDS: [(&str, &str); 7] = [
    ("command", "Minecraft console command"),
    ("shell", "Terminal command"),
    ("wait", "Wait"),
    ("start", "Start server"),
    ("stop", "Stop server"),
    ("restart", "Restart server"),
    ("backup", "Back up server"),
];
const DAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

#[derive(Default, Clone)]
pub struct TaskEdit {
    pub id: String,
    pub steps: Vec<TaskStep>,
    pub days: [bool; 7],
}

fn server_step(kind: &str) -> bool {
    matches!(kind, "command" | "start" | "stop" | "restart" | "backup")
}

fn when(s: &TaskSchedule) -> String {
    match s.kind.as_str() {
        "manual" => "Only when run by hand".into(),
        "interval" => {
            let e = s.every;
            if e == 1 {
                "Every minute".into()
            } else if e % 60 == 0 {
                let h = e / 60;
                format!("Every {h} hour{}", if h == 1 { "" } else { "s" })
            } else {
                format!("Every {e} minutes")
            }
        }
        _ => {
            let days = if s.days.is_empty() { "Every day".to_string() } else { s.days.iter().filter_map(|d| DAYS.get(*d as usize)).cloned().collect::<Vec<_>>().join(", ") };
            format!("{days} at {}", s.time)
        }
    }
}

fn fmt_time(iso: &str) -> String {
    let Ok(t) = chrono::DateTime::parse_from_rfc3339(iso) else { return String::new() };
    let t = t.with_timezone(&chrono::Local);
    if t.date_naive() == chrono::Local::now().date_naive() {
        t.format("%H:%M").to_string()
    } else {
        t.format("%a %-d %b %H:%M").to_string()
    }
}

fn duration(sec: i64) -> String {
    if sec % 3600 == 0 {
        format!("{} h", sec / 3600)
    } else if sec % 60 == 0 {
        format!("{} min", sec / 60)
    } else {
        format!("{sec} s")
    }
}

impl Ctl {
    fn server_names(self: &C) -> Vec<(String, String)> {
        self.st.lock().unwrap().servers.iter().map(|s| (s.id.clone(), s.name.clone())).collect()
    }

    fn step_text(&self, s: &TaskStep, names: &[(String, String)]) -> String {
        let name = names.iter().find(|n| n.0 == s.server).map(|n| n.1.clone()).unwrap_or_else(|| "missing server".into());
        match s.kind.as_str() {
            "command" => format!("{name}: /{}", s.command),
            "shell" => format!("$ {}", s.command),
            "wait" => format!("Wait {}", duration(s.seconds)),
            "backup" => format!("Back up {name}"),
            k => {
                let mut c = k.chars();
                let first = c.next().map(|f| f.to_uppercase().collect::<String>()).unwrap_or_default();
                format!("{first}{} {name}", c.as_str())
            }
        }
    }

    pub fn open_tasks(self: &C) {
        self.ui(|ui| {
            let t = ui.global::<Tasks>();
            t.set_error(SharedString::new());
            t.set_kind_labels(strings(KINDS.iter().map(|k| k.1.to_string()).collect()));
        });
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.page_spawn(async move {
            if let Ok(s) = client.get::<Vec<Server>>("/api/servers").await {
                c.st.lock().unwrap().servers = s;
            }
            loop {
                let busy = match client.get::<Vec<Task>>("/api/tasks").await {
                    Ok(list) => {
                        let open: Vec<String> = c.st.lock().unwrap().task_logs.iter().cloned().collect();
                        let mut logs = Vec::new();
                        for id in open {
                            if let Ok(t) = client.get::<Task>(&format!("/api/tasks/{}", enc(&id))).await {
                                logs.push((id, t.last_run.map(|r| r.log.join("\n")).unwrap_or_default()));
                            }
                        }
                        let busy = list.iter().any(|t| t.running);
                        {
                            let mut st = c.st.lock().unwrap();
                            st.tasks = list;
                            st.task_log_text = logs.into_iter().collect();
                        }
                        c.push_tasks();
                        c.ui(|ui| ui.global::<Tasks>().set_error(SharedString::new()));
                        busy
                    }
                    Err(e) => {
                        let m = e.msg.clone();
                        c.ui(move |ui| ui.global::<Tasks>().set_error(m.into()));
                        false
                    }
                };
                c.ui(|ui| ui.global::<Tasks>().set_loaded(true));
                let wake = c.task_wake.clone();
                tokio::select! {
                    _ = tokio::time::sleep(Duration::from_secs(if busy { 2 } else { 10 })) => {}
                    _ = wake.notified() => {}
                }
            }
        });
    }

    fn push_tasks(self: &C) {
        let names = self.server_names();
        let items: Vec<TaskItem> = {
            let st = self.st.lock().unwrap();
            st.tasks
                .iter()
                .map(|t| {
                    let mut meta = vec![when(&t.schedule)];
                    if t.enabled {
                        if let Some(n) = &t.next {
                            meta.push(format!("Next: {}", fmt_time(n)));
                        }
                    } else if t.schedule.kind != "manual" {
                        meta.push("Schedule off".into());
                    }
                    let mut status = String::new();
                    if t.running {
                        meta.push("Running".into());
                        status = "run".into();
                    } else if let Some(r) = &t.last_run {
                        meta.push(format!("Last: {} {}", r.status, fmt_time(r.finished.as_deref().unwrap_or(&r.started))));
                        status = if r.status == "done" { "ok".into() } else { "bad".into() };
                    }
                    let steps = t.steps.iter().enumerate().map(|(i, s)| format!("{}. {}", i + 1, self.step_text(s, &names))).collect::<Vec<_>>().join("\n");
                    let open = st.task_logs.contains(&t.id);
                    let log = st.task_log_text.get(&t.id).cloned().or_else(|| t.last_run.as_ref().map(|r| r.log.join("\n"))).unwrap_or_default();
                    TaskItem {
                        id: t.id.clone().into(),
                        name: t.name.clone().into(),
                        enabled: t.enabled,
                        running: t.running,
                        status: status.into(),
                        meta: meta.join("   ").into(),
                        steps: steps.into(),
                        error: if t.running { String::new() } else { t.last_run.as_ref().map(|r| r.error.clone()).unwrap_or_default() }.into(),
                        has_log: t.last_run.is_some(),
                        log_open: open,
                        log: log.into(),
                    }
                })
                .collect()
        };
        self.ui(move |ui| ui.global::<Tasks>().set_items(model(items)));
    }

    fn wake_tasks(&self) {
        self.task_wake.notify_one();
    }

    fn push_steps(self: &C) {
        let names = self.server_names();
        let (steps, days) = {
            let st = self.st.lock().unwrap();
            (st.task_edit.steps.clone(), st.task_edit.days)
        };
        let has_shell = steps.iter().any(|s| s.kind == "shell");
        let items: Vec<TaskStepItem> = steps
            .iter()
            .map(|s| TaskStepItem {
                kind: KINDS.iter().position(|k| k.0 == s.kind).unwrap_or(0) as i32,
                server: names.iter().position(|n| n.0 == s.server).map(|i| i as i32).unwrap_or(-1),
                command: s.command.clone().into(),
                seconds: if s.seconds > 0 { s.seconds.to_string() } else { String::new() }.into(),
                needs_server: server_step(&s.kind),
                has_text: s.kind == "command" || s.kind == "shell",
                is_wait: s.kind == "wait",
                placeholder: if s.kind == "shell" { "df -h /srv" } else { "say Restarting soon" }.into(),
            })
            .collect();
        let server_names: Vec<String> = names.into_iter().map(|n| n.1).collect();
        self.ui(move |ui| {
            let t = ui.global::<Tasks>();
            t.set_server_names(strings(server_names));
            t.set_steps(model(items));
            t.set_days(model(days.to_vec()));
            t.set_has_shell(has_shell);
        });
    }

    pub fn task_new(self: &C) {
        self.activity();
        let first = self.server_names().first().map(|n| n.0.clone()).unwrap_or_default();
        self.st.lock().unwrap().task_edit = TaskEdit {
            id: String::new(),
            steps: vec![
                TaskStep { kind: "command".into(), server: first.clone(), command: "say Restarting in 5 minutes".into(), seconds: 0 },
                TaskStep { kind: "wait".into(), seconds: 300, ..Default::default() },
                TaskStep { kind: "restart".into(), server: first, ..Default::default() },
            ],
            days: [false; 7],
        };
        self.push_steps();
        self.ui(|ui| {
            let t = ui.global::<Tasks>();
            t.set_edit_id(SharedString::new());
            t.set_name(SharedString::new());
            t.set_sched(0);
            t.set_time("04:00".into());
            t.set_every("60".into());
            t.set_keep_going(false);
            t.set_run_enabled(true);
            t.set_edit_error(SharedString::new());
            t.set_saving(false);
            t.set_editing(true);
        });
    }

    pub fn task_edit(self: &C, id: String) {
        self.activity();
        let Some(task) = self.st.lock().unwrap().tasks.iter().find(|t| t.id == id).cloned() else { return };
        let mut days = [false; 7];
        for d in &task.schedule.days {
            if let Some(x) = days.get_mut(*d as usize) {
                *x = true;
            }
        }
        self.st.lock().unwrap().task_edit = TaskEdit { id: task.id.clone(), steps: task.steps.clone(), days };
        self.push_steps();
        self.ui(move |ui| {
            let t = ui.global::<Tasks>();
            t.set_edit_id(task.id.into());
            t.set_name(task.name.into());
            t.set_sched(match task.schedule.kind.as_str() {
                "interval" => 1,
                "manual" => 2,
                _ => 0,
            });
            t.set_time(if task.schedule.time.is_empty() { "04:00".to_string() } else { task.schedule.time.clone() }.into());
            t.set_every(if task.schedule.every > 0 { task.schedule.every } else { 60 }.to_string().into());
            t.set_keep_going(task.keep_going);
            t.set_run_enabled(task.enabled);
            t.set_edit_error(SharedString::new());
            t.set_saving(false);
            t.set_editing(true);
        });
    }

    pub fn task_step(self: &C, what: &str, i: i32, n: i32, text: String) {
        let names = self.server_names();
        let restructure = {
            let mut st = self.st.lock().unwrap();
            let steps = &mut st.task_edit.steps;
            let i = i.max(0) as usize;
            match what {
                "add" => {
                    if steps.len() < 50 {
                        steps.push(TaskStep { kind: "command".into(), server: names.first().map(|n| n.0.clone()).unwrap_or_default(), ..Default::default() });
                    }
                    true
                }
                "remove" if i < steps.len() => {
                    steps.remove(i);
                    true
                }
                "move" => {
                    let j = i as i32 + n;
                    if i < steps.len() && j >= 0 && (j as usize) < steps.len() {
                        steps.swap(i, j as usize);
                    }
                    true
                }
                "kind" if i < steps.len() => {
                    let kind = KINDS.get(n.max(0) as usize).map(|k| k.0).unwrap_or("command");
                    let s = &mut steps[i];
                    s.kind = kind.into();
                    if server_step(kind) && s.server.is_empty() {
                        s.server = names.first().map(|n| n.0.clone()).unwrap_or_default();
                    }
                    if kind == "wait" && s.seconds == 0 {
                        s.seconds = 60;
                    }
                    if kind != "command" && kind != "shell" {
                        s.command.clear();
                    }
                    true
                }
                "server" if i < steps.len() => {
                    steps[i].server = names.get(n.max(0) as usize).map(|n| n.0.clone()).unwrap_or_default();
                    false
                }
                "command" if i < steps.len() => {
                    steps[i].command = text;
                    false
                }
                "seconds" if i < steps.len() => {
                    steps[i].seconds = text.trim().parse().unwrap_or(0);
                    false
                }
                "day" => {
                    if let Some(d) = st.task_edit.days.get_mut(n.max(0) as usize) {
                        *d = !*d;
                    }
                    true
                }
                _ => false,
            }
        };
        if restructure {
            self.push_steps();
        }
    }

    pub fn task_save(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let g = ui.global::<Tasks>();
        let edit = self.st.lock().unwrap().task_edit.clone();
        let schedule = match g.get_sched() {
            1 => json!({"kind": "interval", "every": g.get_every().trim().parse::<i64>().unwrap_or(0)}),
            2 => json!({"kind": "manual"}),
            _ => json!({"kind": "daily", "time": g.get_time().trim(), "days": (0..7).filter(|d| edit.days[*d]).collect::<Vec<_>>()}),
        };
        let body = json!({
            "name": g.get_name().to_string(),
            "enabled": g.get_run_enabled(),
            "keepGoing": g.get_keep_going(),
            "schedule": schedule,
            "steps": edit.steps,
        });
        g.set_saving(true);
        g.set_edit_error(SharedString::new());
        let Some(client) = self.client() else { return };
        let c = self.clone();
        self.spawn(async move {
            let r = if edit.id.is_empty() { client.post::<Task, _>("/api/tasks", &body).await } else { client.put::<Task, _>(&format!("/api/tasks/{}", enc(&edit.id)), &body).await };
            match r {
                Ok(_) => {
                    c.ui(|ui| {
                        let t = ui.global::<Tasks>();
                        t.set_saving(false);
                        t.set_editing(false);
                    });
                    c.wake_tasks();
                }
                Err(e) => {
                    let m = e.msg.clone();
                    c.ui(move |ui| {
                        let t = ui.global::<Tasks>();
                        t.set_saving(false);
                        t.set_edit_error(m.into());
                    });
                }
            }
        });
    }

    pub fn task_action(self: &C, what: &'static str, id: String, on: bool) {
        self.activity();
        if what == "ask-delete" {
            let name = self.st.lock().unwrap().tasks.iter().find(|t| t.id == id).map(|t| t.name.clone()).unwrap_or_default();
            self.ui(move |ui| {
                let t = ui.global::<Tasks>();
                t.set_delete_name(name.into());
                t.set_delete_id(id.into());
            });
            return;
        }
        if what == "log" {
            {
                let mut st = self.st.lock().unwrap();
                if !st.task_logs.remove(&id) {
                    st.task_logs.insert(id);
                }
            }
            self.push_tasks();
            self.wake_tasks();
            return;
        }
        let Some(client) = self.client() else { return };
        let task = self.st.lock().unwrap().tasks.iter().find(|t| t.id == id).cloned();
        let c = self.clone();
        self.spawn(async move {
            let path = format!("/api/tasks/{}", enc(&id));
            let r = match what {
                "run" => client.post_empty::<Task>(&format!("{path}/run")).await.map(|_| ()),
                "stop" => client.post_empty::<Task>(&format!("{path}/stop")).await.map(|_| ()),
                "delete" => client.delete(&path).await.map(|_| ()),
                _ => match task {
                    Some(t) => client
                        .put::<Task, _>(&path, &json!({"name": t.name, "enabled": on, "keepGoing": t.keep_going, "schedule": t.schedule, "steps": t.steps}))
                        .await
                        .map(|_| ()),
                    None => Ok(()),
                },
            };
            if let Err(e) = r {
                let m = e.msg.clone();
                c.ui(move |ui| ui.global::<Tasks>().set_error(m.into()));
            }
            c.wake_tasks();
        });
    }

    pub fn task_delete(self: &C) {
        let Some(ui) = self.weak.upgrade() else { return };
        let id = ui.global::<Tasks>().get_delete_id().to_string();
        ui.global::<Tasks>().set_delete_id(SharedString::new());
        if !id.is_empty() {
            self.task_action("delete", id, false);
        }
    }
}
