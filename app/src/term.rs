use std::collections::VecDeque;

use vte::{Params, Parser, Perform};

use crate::text::{Seg, Style, StyledLine};

#[derive(Clone, Copy, PartialEq)]
struct Cell {
    ch: char,
    style: Style,
}

impl Default for Cell {
    fn default() -> Self {
        Cell { ch: ' ', style: Style::default() }
    }
}

const SCROLLBACK: usize = 2000;

pub struct Screen {
    pub cols: usize,
    pub rows: usize,
    grid: Vec<Vec<Cell>>,
    main: Option<Vec<Vec<Cell>>>,
    history: VecDeque<Vec<Cell>>,
    pub cx: usize,
    pub cy: usize,
    saved: (usize, usize, Style),
    style: Style,
    top: usize,
    bottom: usize,
    pub cursor_visible: bool,
    wrap_pending: bool,
    autowrap: bool,
    pub app_cursor: bool,
    pub bracketed: bool,
    pub offset: usize,
    pub replies: Vec<u8>,
    pub title: String,
}

pub struct Term {
    parser: Parser,
    pub screen: Screen,
}

impl Term {
    pub fn new(cols: usize, rows: usize) -> Self {
        Term { parser: Parser::new(), screen: Screen::new(cols, rows) }
    }

    pub fn feed(&mut self, data: &[u8]) {
        self.parser.advance(&mut self.screen, data);
    }

    pub fn reset(&mut self) {
        let (c, r) = (self.screen.cols, self.screen.rows);
        self.parser = Parser::new();
        self.screen = Screen::new(c, r);
    }
}

impl Screen {
    fn new(cols: usize, rows: usize) -> Self {
        let cols = cols.max(2);
        let rows = rows.max(2);
        Screen {
            cols,
            rows,
            grid: vec![vec![Cell::default(); cols]; rows],
            main: None,
            history: VecDeque::new(),
            cx: 0,
            cy: 0,
            saved: (0, 0, Style::default()),
            style: Style::default(),
            top: 0,
            bottom: rows - 1,
            cursor_visible: true,
            wrap_pending: false,
            autowrap: true,
            app_cursor: false,
            bracketed: false,
            offset: 0,
            replies: Vec::new(),
            title: String::new(),
        }
    }

    pub fn resize(&mut self, cols: usize, rows: usize) {
        let cols = cols.max(2);
        let rows = rows.max(2);
        if cols == self.cols && rows == self.rows {
            return;
        }
        for line in self.grid.iter_mut() {
            line.resize(cols, Cell::default());
        }
        if let Some(m) = self.main.as_mut() {
            for line in m.iter_mut() {
                line.resize(cols, Cell::default());
            }
            m.resize(rows, vec![Cell::default(); cols]);
        }
        while self.grid.len() > rows {
            if self.cy > 0 && self.grid.len() > self.cy + 1 && self.grid.last().map(|l| blank(l)).unwrap_or(false) {
                self.grid.pop();
            } else {
                let l = self.grid.remove(0);
                if self.main.is_none() {
                    self.push_history(l);
                }
                self.cy = self.cy.saturating_sub(1);
            }
        }
        while self.grid.len() < rows {
            if self.main.is_none() {
                if let Some(mut l) = self.history.pop_back() {
                    l.resize(cols, Cell::default());
                    self.grid.insert(0, l);
                    self.cy += 1;
                    continue;
                }
            }
            self.grid.push(vec![Cell::default(); cols]);
        }
        self.cols = cols;
        self.rows = rows;
        self.top = 0;
        self.bottom = rows - 1;
        self.cx = self.cx.min(cols - 1);
        self.cy = self.cy.min(rows - 1);
        self.wrap_pending = false;
    }

    fn push_history(&mut self, l: Vec<Cell>) {
        self.history.push_back(l);
        if self.history.len() > SCROLLBACK {
            self.history.pop_front();
        }
    }

    pub fn max_offset(&self) -> usize {
        if self.main.is_some() { 0 } else { self.history.len() }
    }

    fn blank_line(&self) -> Vec<Cell> {
        vec![Cell { ch: ' ', style: Style { bg: self.style.bg, ..Style::default() } }; self.cols]
    }

    fn scroll_up(&mut self, n: usize) {
        for _ in 0..n {
            let l = self.grid.remove(self.top);
            if self.top == 0 && self.main.is_none() {
                self.push_history(l);
                if self.offset > 0 {
                    self.offset = (self.offset + 1).min(self.history.len());
                }
            }
            let b = self.blank_line();
            self.grid.insert(self.bottom, b);
        }
    }

    fn scroll_down(&mut self, n: usize) {
        for _ in 0..n {
            self.grid.remove(self.bottom);
            let b = self.blank_line();
            self.grid.insert(self.top, b);
        }
    }

    fn linefeed(&mut self) {
        self.wrap_pending = false;
        if self.cy == self.bottom {
            self.scroll_up(1);
        } else if self.cy + 1 < self.rows {
            self.cy += 1;
        }
    }

    fn erase(&mut self, y: usize, from: usize, to: usize) {
        let b = Cell { ch: ' ', style: Style { bg: self.style.bg, ..Style::default() } };
        if let Some(line) = self.grid.get_mut(y) {
            for c in line.iter_mut().take(to.min(self.cols)).skip(from) {
                *c = b;
            }
        }
    }

    fn set_alt(&mut self, on: bool) {
        if on && self.main.is_none() {
            let blank = vec![vec![Cell::default(); self.cols]; self.rows];
            self.main = Some(std::mem::replace(&mut self.grid, blank));
            self.offset = 0;
        } else if !on {
            if let Some(m) = self.main.take() {
                self.grid = m;
            }
        }
    }

    pub fn char_at_cursor(&self) -> char {
        self.grid.get(self.cy).and_then(|l| l.get(self.cx)).map(|c| c.ch).unwrap_or(' ')
    }

    pub fn render(&self) -> Vec<StyledLine> {
        let mut lines: Vec<&Vec<Cell>> = Vec::with_capacity(self.rows);
        let off = self.offset.min(self.max_offset());
        let hist = self.history.len();
        for i in 0..self.rows {
            let idx = hist + i;
            let idx = idx - off;
            if idx < hist {
                lines.push(&self.history[idx]);
            } else {
                lines.push(&self.grid[idx - hist]);
            }
        }
        lines.into_iter().map(|l| runs(l)).collect()
    }
}

fn blank(l: &[Cell]) -> bool {
    l.iter().all(|c| c.ch == ' ' && c.style == Style::default())
}

fn runs(line: &[Cell]) -> StyledLine {
    let mut end = line.len();
    while end > 0 && line[end - 1].ch == ' ' && line[end - 1].style.bg == crate::text::Col::Default && !line[end - 1].style.inverse {
        end -= 1;
    }
    let mut out: StyledLine = Vec::new();
    let mut i = 0;
    while i < end {
        let st = line[i].style;
        let start = i;
        let mut text = String::new();
        while i < end && line[i].style == st {
            text.push(line[i].ch);
            i += 1;
        }
        let plain = st.bg == crate::text::Col::Default && !st.inverse && !st.underline;
        if plain && text.trim().is_empty() {
            continue;
        }
        out.push(Seg { col: start, text, style: st });
    }
    out
}

fn ps(params: &Params) -> Vec<u16> {
    params.iter().map(|p| p.first().copied().unwrap_or(0)).collect()
}

impl Perform for Screen {
    fn print(&mut self, c: char) {
        if self.wrap_pending && self.autowrap {
            self.cx = 0;
            self.linefeed();
        }
        self.wrap_pending = false;
        let st = self.style;
        if let Some(cell) = self.grid.get_mut(self.cy).and_then(|l| l.get_mut(self.cx)) {
            *cell = Cell { ch: c, style: st };
        }
        if self.cx + 1 >= self.cols {
            self.wrap_pending = true;
        } else {
            self.cx += 1;
        }
    }

    fn execute(&mut self, b: u8) {
        match b {
            b'\n' | 0x0b | 0x0c => self.linefeed(),
            b'\r' => {
                self.cx = 0;
                self.wrap_pending = false;
            }
            0x08 => {
                self.cx = self.cx.saturating_sub(1);
                self.wrap_pending = false;
            }
            b'\t' => {
                self.cx = ((self.cx / 8 + 1) * 8).min(self.cols - 1);
            }
            _ => {}
        }
    }

    fn csi_dispatch(&mut self, params: &Params, inter: &[u8], _ignore: bool, action: char) {
        let p = ps(params);
        let n = |i: usize| -> usize { p.get(i).copied().filter(|v| *v > 0).unwrap_or(1) as usize };
        let private = inter.first() == Some(&b'?');
        if private {
            let on = action == 'h';
            if action == 'h' || action == 'l' {
                for m in &p {
                    match m {
                        1 => self.app_cursor = on,
                        7 => self.autowrap = on,
                        25 => self.cursor_visible = on,
                        47 | 1047 => self.set_alt(on),
                        1049 => {
                            if on {
                                self.saved = (self.cx, self.cy, self.style);
                                self.set_alt(true);
                                self.cx = 0;
                                self.cy = 0;
                            } else {
                                self.set_alt(false);
                                (self.cx, self.cy, self.style) = self.saved;
                            }
                        }
                        2004 => self.bracketed = on,
                        _ => {}
                    }
                }
            }
            return;
        }
        if !inter.is_empty() {
            return;
        }
        self.wrap_pending = false;
        match action {
            'A' => self.cy = self.cy.saturating_sub(n(0)).max(if self.cy >= self.top { self.top } else { 0 }),
            'B' | 'e' => self.cy = (self.cy + n(0)).min(if self.cy <= self.bottom { self.bottom } else { self.rows - 1 }),
            'C' | 'a' => self.cx = (self.cx + n(0)).min(self.cols - 1),
            'D' => self.cx = self.cx.saturating_sub(n(0)),
            'E' => {
                self.cy = (self.cy + n(0)).min(self.bottom);
                self.cx = 0;
            }
            'F' => {
                self.cy = self.cy.saturating_sub(n(0)).max(self.top);
                self.cx = 0;
            }
            'G' | '`' => self.cx = (n(0) - 1).min(self.cols - 1),
            'd' => self.cy = (n(0) - 1).min(self.rows - 1),
            'H' | 'f' => {
                self.cy = (n(0) - 1).min(self.rows - 1);
                self.cx = (n(1) - 1).min(self.cols - 1);
            }
            'J' => {
                let mode = p.first().copied().unwrap_or(0);
                match mode {
                    0 => {
                        self.erase(self.cy, self.cx, self.cols);
                        for y in self.cy + 1..self.rows {
                            self.erase(y, 0, self.cols);
                        }
                    }
                    1 => {
                        for y in 0..self.cy {
                            self.erase(y, 0, self.cols);
                        }
                        self.erase(self.cy, 0, self.cx + 1);
                    }
                    2 | 3 => {
                        for y in 0..self.rows {
                            self.erase(y, 0, self.cols);
                        }
                        if mode == 3 {
                            self.history.clear();
                            self.offset = 0;
                        }
                    }
                    _ => {}
                }
            }
            'K' => match p.first().copied().unwrap_or(0) {
                0 => self.erase(self.cy, self.cx, self.cols),
                1 => self.erase(self.cy, 0, self.cx + 1),
                _ => self.erase(self.cy, 0, self.cols),
            },
            'X' => self.erase(self.cy, self.cx, self.cx + n(0)),
            'P' => {
                let st = self.style;
                let cols = self.cols;
                let cx = self.cx;
                if let Some(line) = self.grid.get_mut(self.cy) {
                    for _ in 0..n(0).min(cols - cx) {
                        line.remove(cx);
                        line.push(Cell { ch: ' ', style: Style { bg: st.bg, ..Style::default() } });
                    }
                }
            }
            '@' => {
                let cols = self.cols;
                let cx = self.cx;
                if let Some(line) = self.grid.get_mut(self.cy) {
                    for _ in 0..n(0).min(cols - cx) {
                        line.insert(cx, Cell::default());
                        line.truncate(cols);
                    }
                }
            }
            'L' => {
                if self.cy >= self.top && self.cy <= self.bottom {
                    for _ in 0..n(0) {
                        self.grid.remove(self.bottom);
                        let b = self.blank_line();
                        self.grid.insert(self.cy, b);
                    }
                    self.cx = 0;
                }
            }
            'M' => {
                if self.cy >= self.top && self.cy <= self.bottom {
                    for _ in 0..n(0) {
                        self.grid.remove(self.cy);
                        let b = self.blank_line();
                        self.grid.insert(self.bottom, b);
                    }
                    self.cx = 0;
                }
            }
            'S' => self.scroll_up(n(0)),
            'T' => self.scroll_down(n(0)),
            'r' => {
                let t = p.first().copied().filter(|v| *v > 0).unwrap_or(1) as usize - 1;
                let b = p.get(1).copied().filter(|v| *v > 0).map(|v| v as usize).unwrap_or(self.rows) - 1;
                if t < b && b < self.rows {
                    self.top = t;
                    self.bottom = b;
                    self.cx = 0;
                    self.cy = 0;
                }
            }
            'm' => self.style.sgr(&p),
            's' => self.saved = (self.cx, self.cy, self.style),
            'u' => (self.cx, self.cy, self.style) = self.saved,
            'n' => {
                if p.first() == Some(&6) {
                    self.replies.extend(format!("\x1b[{};{}R", self.cy + 1, self.cx + 1).as_bytes());
                } else if p.first() == Some(&5) {
                    self.replies.extend(b"\x1b[0n");
                }
            }
            'c' => self.replies.extend(b"\x1b[?1;2c"),
            _ => {}
        }
    }

    fn osc_dispatch(&mut self, params: &[&[u8]], _bell: bool) {
        if params.len() >= 2 && (params[0] == b"0" || params[0] == b"2") {
            let t = params[1..].join(&b';');
            self.title = String::from_utf8_lossy(&t).chars().filter(|c| !c.is_control()).take(200).collect();
        }
    }

    fn esc_dispatch(&mut self, inter: &[u8], _ignore: bool, b: u8) {
        if !inter.is_empty() {
            return;
        }
        match b {
            b'7' => self.saved = (self.cx, self.cy, self.style),
            b'8' => (self.cx, self.cy, self.style) = self.saved,
            b'D' => self.linefeed(),
            b'E' => {
                self.cx = 0;
                self.linefeed();
            }
            b'M' => {
                if self.cy == self.top {
                    self.scroll_down(1);
                } else {
                    self.cy = self.cy.saturating_sub(1);
                }
            }
            b'c' => {
                let (c, r) = (self.cols, self.rows);
                *self = Screen::new(c, r);
            }
            _ => {}
        }
    }
}
