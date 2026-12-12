#[derive(Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum Col {
    #[default]
    Default,
    Idx(u8),
    Rgb(u8, u8, u8),
}

#[derive(Clone, Copy, PartialEq, Eq, Debug, Default)]
pub struct Style {
    pub fg: Col,
    pub bg: Col,
    pub bold: bool,
    pub dim: bool,
    pub underline: bool,
    pub inverse: bool,
}

#[derive(Clone, Debug, Default)]
pub struct Seg {
    pub col: usize,
    pub text: String,
    pub style: Style,
}

pub type StyledLine = Vec<Seg>;

impl Style {
    pub fn sgr(&mut self, params: &[u16]) {
        let mut i = 0;
        if params.is_empty() {
            *self = Style::default();
            return;
        }
        while i < params.len() {
            let p = params[i];
            match p {
                0 => *self = Style::default(),
                1 => self.bold = true,
                2 => self.dim = true,
                4 => self.underline = true,
                7 => self.inverse = true,
                21 | 22 => {
                    self.bold = false;
                    self.dim = false;
                }
                24 => self.underline = false,
                27 => self.inverse = false,
                30..=37 => self.fg = Col::Idx((p - 30) as u8),
                39 => self.fg = Col::Default,
                40..=47 => self.bg = Col::Idx((p - 40) as u8),
                49 => self.bg = Col::Default,
                90..=97 => self.fg = Col::Idx((p - 90 + 8) as u8),
                100..=107 => self.bg = Col::Idx((p - 100 + 8) as u8),
                38 | 48 => {
                    let c = if params.get(i + 1) == Some(&5) {
                        let c = params.get(i + 2).map(|v| Col::Idx(*v as u8));
                        i += 2;
                        c
                    } else if params.get(i + 1) == Some(&2) {
                        let c = match (params.get(i + 2), params.get(i + 3), params.get(i + 4)) {
                            (Some(r), Some(g), Some(b)) => Some(Col::Rgb(*r as u8, *g as u8, *b as u8)),
                            _ => None,
                        };
                        i += 4;
                        c
                    } else {
                        None
                    };
                    if let Some(c) = c {
                        if p == 38 {
                            self.fg = c;
                        } else {
                            self.bg = c;
                        }
                    }
                }
                _ => {}
            }
            i += 1;
        }
    }
}

fn mc_code(c: char) -> Option<&'static [u16]> {
    Some(match c.to_ascii_lowercase() {
        '0' => &[30],
        '1' => &[34],
        '2' => &[32],
        '3' => &[36],
        '4' => &[31],
        '5' => &[35],
        '6' => &[33],
        '7' => &[37],
        '8' => &[90],
        '9' => &[94],
        'a' => &[92],
        'b' => &[96],
        'c' => &[91],
        'd' => &[95],
        'e' => &[93],
        'f' => &[97],
        'l' => &[1],
        'n' => &[4],
        'r' => &[0],
        'm' | 'o' | 'k' => &[],
        _ => return None,
    })
}

pub fn console_line(line: &str) -> StyledLine {
    let mut base = Style::default();
    if line.starts_with("[BlockHost]") {
        base.bold = true;
        base.fg = Col::Idx(2);
    } else if line.starts_with("> ") {
        base.dim = true;
    } else if line.contains("/WARN]") || line.contains("/WARNING]") {
        base.fg = Col::Idx(3);
    } else if line.contains("/ERROR]") || line.contains("/FATAL]") || line.contains("/SEVERE]") {
        base.fg = Col::Idx(1);
    }
    let mut out: StyledLine = Vec::new();
    let mut st = base;
    let mut cur = String::new();
    let mut col = 0usize;
    let mut start = 0usize;
    let chars: Vec<char> = line.chars().collect();
    let mut i = 0;
    let flush = |out: &mut StyledLine, cur: &mut String, start: usize, st: Style| {
        if !cur.is_empty() {
            out.push(Seg { col: start, text: std::mem::take(cur), style: st });
        }
    };
    while i < chars.len() {
        let c = chars[i];
        if c == '§' && i + 1 < chars.len() {
            if let Some(code) = mc_code(chars[i + 1]) {
                flush(&mut out, &mut cur, start, st);
                if code == [0] {
                    st = base;
                } else {
                    st.sgr(code);
                }
                start = col;
                i += 2;
                continue;
            }
        }
        if c == '\x1b' && chars.get(i + 1) == Some(&'[') {
            let mut j = i + 2;
            while j < chars.len() && !chars[j].is_ascii_alphabetic() {
                j += 1;
            }
            if j < chars.len() && chars[j] == 'm' {
                let ps: String = chars[i + 2..j].iter().collect();
                let params: Vec<u16> = ps.split(';').filter_map(|p| p.parse().ok()).collect();
                flush(&mut out, &mut cur, start, st);
                if params.is_empty() || params == [0] {
                    st = base;
                } else {
                    st.sgr(&params);
                }
                start = col;
            }
            i = j + 1;
            continue;
        }
        if c == '\t' {
            let n = 8 - col % 8;
            for _ in 0..n {
                cur.push(' ');
            }
            col += n;
        } else if !c.is_control() {
            cur.push(c);
            col += 1;
        }
        i += 1;
    }
    flush(&mut out, &mut cur, start, st);
    out
}

pub fn wrap(line: &StyledLine, cols: usize) -> Vec<StyledLine> {
    let cols = cols.max(10);
    let mut rows: Vec<StyledLine> = vec![Vec::new()];
    for seg in line {
        let mut col = seg.col;
        let mut text = String::new();
        let mut row = col / cols;
        let mut first = col % cols;
        for ch in seg.text.chars() {
            let r = col / cols;
            if r != row {
                if !text.is_empty() {
                    while rows.len() <= row {
                        rows.push(Vec::new());
                    }
                    rows[row].push(Seg { col: first, text: std::mem::take(&mut text), style: seg.style });
                }
                row = r;
                first = col % cols;
            }
            text.push(ch);
            col += 1;
        }
        if !text.is_empty() {
            while rows.len() <= row {
                rows.push(Vec::new());
            }
            rows[row].push(Seg { col: first, text, style: seg.style });
        }
    }
    rows
}

const DARK: [u32; 16] = [
    0x2e2e2e, 0xe05a52, 0x5fae3e, 0xd9a62e, 0x4a90d9, 0xc27bd6, 0x4fb8b0, 0xd0d0d0, 0x6b6b6b, 0xf07a72, 0x7fcf5c, 0xe8c15c,
    0x6aaaf0, 0xd79ae6, 0x72d0c8, 0xffffff,
];
const LIGHT: [u32; 16] = [
    0x6b6b67, 0xb3322b, 0x3d7f22, 0x9a6f0a, 0x2f6fb8, 0x8a3fa0, 0x1f7f78, 0x3a3a3a, 0x8a8a8a, 0xc8423b, 0x4e9a2f, 0xa87d12,
    0x3b7fcc, 0x9b4fb2, 0x2a948c, 0x1a1a1a,
];

pub struct Palette {
    pub ansi: [u32; 16],
    pub fg: u32,
    pub bg: u32,
    pub bright_bold: bool,
}

pub const DARK_PAL: Palette = Palette { ansi: DARK, fg: 0xe6e6e6, bg: 0x0d0d0d, bright_bold: true };
pub const LIGHT_PAL: Palette = Palette { ansi: LIGHT, fg: 0x1a1a1a, bg: 0xfbfbfa, bright_bold: false };
pub const UBUNTU_PAL: Palette = Palette {
    ansi: [
        0x2e3436, 0xcc0000, 0x4e9a06, 0xc4a000, 0x3465a4, 0x75507b, 0x06989a, 0xd3d7cf, 0x555753, 0xef2929, 0x8ae234, 0xfce94f,
        0x729fcf, 0xad7fa8, 0x34e2e2, 0xeeeeec,
    ],
    fg: 0xffffff,
    bg: 0x300a24,
    bright_bold: true,
};

fn rgb_in(c: Col, pal: &Palette, fg: bool) -> u32 {
    match c {
        Col::Default => {
            if fg {
                pal.fg
            } else {
                pal.bg
            }
        }
        Col::Idx(i) if i < 16 => pal.ansi[i as usize],
        Col::Idx(i) if i < 232 => {
            let i = i - 16;
            let v = |n: u8| if n == 0 { 0 } else { 55 + n as u32 * 40 };
            (v(i / 36) << 16) | (v((i / 6) % 6) << 8) | v(i % 6)
        }
        Col::Idx(i) => {
            let g = 8 + (i as u32 - 232) * 10;
            (g << 16) | (g << 8) | g
        }
        Col::Rgb(r, g, b) => ((r as u32) << 16) | ((g as u32) << 8) | b as u32,
    }
}

fn blend(a: u32, b: u32) -> u32 {
    let ch = |s: u32| (((a >> s) & 0xff) + ((b >> s) & 0xff)) / 2;
    (ch(16) << 16) | (ch(8) << 8) | ch(0)
}

pub struct Painted {
    pub fg: u32,
    pub bg: Option<u32>,
}

pub fn paint_in(st: &Style, pal: &Palette) -> Painted {
    let (mut f, mut b) = (st.fg, st.bg);
    if st.inverse {
        std::mem::swap(&mut f, &mut b);
    }
    let mut fg = rgb_in(f, pal, !st.inverse || f != Col::Default);
    if st.inverse && f == Col::Default {
        fg = rgb_in(Col::Default, pal, false);
    }
    if st.bold && pal.bright_bold {
        if let Col::Idx(i) = f {
            if i < 8 {
                fg = rgb_in(Col::Idx(i + 8), pal, true);
            }
        }
    }
    let bg = if b == Col::Default {
        if st.inverse { Some(rgb_in(Col::Default, pal, true)) } else { None }
    } else {
        Some(rgb_in(b, pal, false))
    };
    if st.dim {
        fg = blend(fg, bg.unwrap_or(pal.bg));
    }
    Painted { fg, bg }
}
