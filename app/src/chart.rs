use crate::fmt;

#[derive(Clone, Copy)]
pub enum Fmt {
    Pct,
    Bytes,
    Rate,
    Count,
}

impl Fmt {
    pub fn show(self, v: f64) -> String {
        match self {
            Fmt::Pct => format!("{}%", v.round() as i64),
            Fmt::Bytes => fmt::bytes(v, 1),
            Fmt::Rate => fmt::rate(v),
            Fmt::Count => format!("{}", v.round() as i64),
        }
    }
}

#[derive(Clone)]
pub struct Series {
    pub label: String,
    pub color: u8,
    pub values: Vec<Option<f64>>,
}

#[derive(Clone)]
pub struct Chart {
    pub ts: Vec<i64>,
    pub series: Vec<Series>,
    pub max: Option<f64>,
    pub fmt: Fmt,
}

pub struct Built {
    pub ready: bool,
    pub series: Vec<(String, u8, String)>,
    pub y_labels: Vec<String>,
    pub y_pos: Vec<f32>,
    pub t0: String,
    pub t1: String,
}

pub struct Hover {
    pub valid: bool,
    pub x: f32,
    pub time: String,
    pub rows: Vec<(String, u8, String, f32, bool)>,
}

impl Chart {
    pub fn empty(fmt: Fmt) -> Self {
        Chart { ts: Vec::new(), series: Vec::new(), max: None, fmt }
    }

    fn y_max(&self) -> f64 {
        if let Some(m) = self.max {
            return m;
        }
        let mut m = 0.0f64;
        for s in &self.series {
            for v in s.values.iter().flatten() {
                if *v > m {
                    m = *v;
                }
            }
        }
        if m > 0.0 { m * 1.15 } else { 1.0 }
    }

    fn span(&self) -> (i64, i64) {
        (self.ts.first().copied().unwrap_or(0), self.ts.last().copied().unwrap_or(1))
    }

    fn xf(&self, t: i64) -> f64 {
        let (t0, t1) = self.span();
        if t1 == t0 { 1.0 } else { (t - t0) as f64 / (t1 - t0) as f64 }
    }

    fn gap(&self) -> i64 {
        let mut d: Vec<i64> = self.ts.windows(2).map(|w| w[1] - w[0]).collect();
        d.sort();
        d.get(d.len() / 2).copied().unwrap_or(0) * 3
    }

    pub fn build(&self) -> Built {
        let ready = self.ts.len() >= 2;
        let ym = self.y_max();
        let gap = self.gap();
        let series = self
            .series
            .iter()
            .map(|s| {
                let mut d = String::new();
                let mut pen = false;
                for (i, v) in s.values.iter().enumerate() {
                    let Some(v) = v else {
                        pen = false;
                        continue;
                    };
                    if i > 0 && gap > 0 && self.ts[i] - self.ts[i - 1] > gap {
                        pen = false;
                    }
                    let x = self.xf(self.ts[i]) * 1000.0;
                    let y = 1000.0 - (v.min(ym) / ym) * 1000.0;
                    d.push_str(&format!("{}{:.1} {:.1} ", if pen { "L" } else { "M" }, x, y));
                    pen = true;
                }
                if d.is_empty() {
                    d.push_str("M 0 1000");
                }
                (s.label.clone(), s.color, d)
            })
            .collect();
        let (t0, t1) = self.span();
        Built {
            ready,
            series,
            y_labels: [0.0, 0.5, 1.0].iter().map(|f| self.fmt.show(f * ym)).collect(),
            y_pos: vec![0.0, 0.5, 1.0],
            t0: if ready { fmt::clock(t0) } else { String::new() },
            t1: if ready { fmt::clock(t1) } else { String::new() },
        }
    }

    pub fn hover(&self, x: f32) -> Hover {
        if self.ts.len() < 2 || !(-0.05..=1.05).contains(&x) {
            return Hover { valid: false, x: 0.0, time: String::new(), rows: Vec::new() };
        }
        let mut best = 0;
        let mut bd = f64::MAX;
        for (i, t) in self.ts.iter().enumerate() {
            let d = (self.xf(*t) - x as f64).abs();
            if d < bd {
                bd = d;
                best = i;
            }
        }
        let ym = self.y_max();
        Hover {
            valid: true,
            x: self.xf(self.ts[best]) as f32,
            time: fmt::clock(self.ts[best]),
            rows: self
                .series
                .iter()
                .map(|s| match s.values.get(best).copied().flatten() {
                    Some(v) => (s.label.clone(), s.color, self.fmt.show(v), (v.min(ym) / ym) as f32, true),
                    None => (s.label.clone(), s.color, "-".into(), 0.0, false),
                })
                .collect(),
        }
    }
}
