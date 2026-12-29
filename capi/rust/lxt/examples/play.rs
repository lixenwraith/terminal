//! lxt-play in Rust over the lxt crate: a small game beside a panel of what the
//! library reports. A second thread polls with no timeout and sends the events
//! over a channel; the main thread draws, and on quit wakes the poller and joins
//! it. capi/examples/README.md has the keys and the playtest checklist.
use std::collections::VecDeque;
use std::io::Write as _;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering::Relaxed};
use std::sync::{mpsc, Arc};
use std::thread;
use std::time::{Duration, Instant};

use lxt::{cell_rune, Attr, Cell, ColorMode, Event, Key, KeyAction, KeyReport, KeySource};
use lxt::{Modifier, MouseAction, MouseButton, MouseMode, Terminal};

const PANEL: i32 = 46; // the panel's columns, the gap before it among them
const SHOWN: usize = 12; // event lines shown
const KEPT: usize = 200; // event lines kept for the wheel to scroll back to
const Q: i32 = 16; // positions are in sixteenths of a cell
const STEP: [i32; 2] = [8, 4]; // a held key's step a frame, a cell being twice as tall as wide
const DOTS: usize = 5;
const FOES: usize = 4;
const FOE_SPEED: [i32; FOES] = [2, -3, 4, -1];

type Rgb = [u8; 3];
const BG: Rgb = [16, 18, 24];
const TEXT: Rgb = [205, 210, 220];
const DIM: Rgb = [120, 128, 145];
const HEAD: Rgb = [255, 200, 90];
const EDGE: Rgb = [90, 100, 130];
const PLAYER: Rgb = [255, 220, 80];
const DOT: Rgb = [90, 220, 130];
const FOE: Rgb = [240, 90, 90];
const MARK: Rgb = [110, 170, 255];
const PAL: Rgb = [196, 0, 0];
const MOUSE_MODES: [u8; 4] = [0, 1, 1 | 2, 1 | 2 | 4]; // none, click, and drag, and all motion
const TEST_RUNES: [char; 6] = ['A', '\u{253C}', '\u{4E2D}', '\u{1F600}', '\u{301}', '\u{7}'];
const DEFAULT: u16 = Attr::FG_DEFAULT.0 | Attr::BG_DEFAULT.0;
const SAMPLES: [u16; 8] = [1, 2, 4, 8, 16, 32, Attr::FG256.0, DEFAULT]; // bold to reverse, colors

// Names by value, a word each
const MOUSE_NAMES: &str = "none click drag motion";
const COLORS: &str = "256 truecolor 16 none";
const BUTTONS: &str =
    "none left middle right wheel_up wheel_down back forward wheel_left wheel_right";
const MOUSE_ACTIONS: &str = "none press release move drag";
const KEY_ACTIONS: &str = "press repeat release";
const SOURCES: &str = "none console protocol ? host";
const CODES: &str = "LXT_OK LXT_EFAIL LXT_EINVAL LXT_EFORK"; // by -code
const KEYS: &str = concat!(
    "none rune escape enter tab backtab backspace delete up down left right home end ",
    "page_up page_down insert"
);
const CTRL_KEYS: &str =
    "ctrl_space ctrl_backslash ctrl_bracket_left ctrl_bracket_right ctrl_caret ctrl_underscore";
const LABELS: &str = "bold dim ital undr blnk rvrs p196 dflt";

fn pick<T>(c: bool, a: T, b: T) -> T {
    if c {
        a
    } else {
        b
    }
}

fn word(list: &'static str, i: impl TryInto<usize>) -> &'static str {
    let i = i.try_into().unwrap_or(usize::MAX);
    list.split(' ').nth(i).unwrap_or("?")
}

fn key_name(key: Key, rune: Option<char>) -> String {
    let k = key.0;
    match rune {
        _ if key != Key::RUNE && k <= Key::INSERT.0 => word(KEYS, k).into(),
        Some(c) if (' '..='~').contains(&c) => format!("rune '{c}'"),
        Some(c) => format!("rune U+{:04X}", u32::from(c)),
        None if key == Key::RUNE => "rune ?".into(),
        None if k <= Key::F12.0 => format!("f{}", k - Key::F1.0 + 1),
        None if k <= Key::CTRL_Z.0 => format!("ctrl_{}", char::from(k as u8 - 29 + b'a')),
        None => word(CTRL_KEYS, k.wrapping_sub(Key::CTRL_SPACE.0)).into(),
    }
}

fn mods(m: Modifier) -> String {
    let bit = |b: Modifier, c: char| pick(m.contains(b), c, '-');
    let (c, a) = (bit(Modifier::CTRL, 'C'), bit(Modifier::ALT, 'A'));
    format!("{c}{a}{}", bit(Modifier::SHIFT, 'S'))
}

fn tri(v: u32) -> u8 {
    let v = v & 511;
    pick(v < 256, v, 511 - v) as u8
}

#[cfg(unix)]
mod sys {
    extern "C" {
        pub fn fork() -> i32;
        pub fn _exit(status: i32) -> !;
        pub fn waitpid(pid: i32, status: *mut i32, options: i32) -> i32;
        pub fn kill(pid: i32, sig: i32) -> i32;
    }
    pub const WNOHANG: i32 = 1;
    pub const SIGKILL: i32 = 9;
}

// Screen is the frame's cells, drawn into by column and row
#[derive(Default)]
struct Screen {
    cols: i32,
    rows: i32,
    cells: Vec<Cell>,
}

impl Screen {
    fn put(&mut self, x: i32, y: i32, ch: char, fg: Rgb, attrs: u16) {
        if x >= 0 && y >= 0 && x < self.cols && y < self.rows {
            let c = &mut self.cells[(y * self.cols + x) as usize];
            (c.rune, c.fg, c.attrs) = (u32::from(ch), fg, Attr(attrs));
        }
    }

    // text draws ASCII, anything else as '?', and returns the column after it
    fn text(&mut self, x: i32, y: i32, s: &str, fg: Rgb, attrs: u16) -> i32 {
        for (i, b) in s.bytes().enumerate() {
            let ch = pick((0x20..0x7f).contains(&b), b as char, '?');
            self.put(x + i as i32, y, ch, fg, attrs);
        }
        x + s.len() as i32
    }
}

#[derive(Default)]
struct Play {
    scr: Screen,
    color: u8,
    quit: bool,
    px: i32, // the player, in sixteenths
    py: i32,
    held: u32,              // movement keys held down, a bit each
    releases: bool,         // the terminal reports releases
    dots: [[i32; 2]; DOTS], // at 0, off the field, until a resize places them
    foes: [[i32; 2]; FOES], // a foe's x is in sixteenths
    mark: [i32; 2],
    score: u32,
    hits: u32,
    want: bool,
    mouse: usize,
    paste: bool,
    focus: bool,
    cursor: bool,
    runes: bool,
    resizes: u64,
    keys: String,
    err: String,
    focused: &'static str,
    frames: u64,
    second_frames: u64,
    stress_frames: u64,
    fps: u64,
    second: Option<Instant>,
    stress_until: Option<Instant>,
    blocked: Duration,
    peak: Duration,
    peak_now: Duration,
    phase: u32,
    rng: u32,
    lines: VecDeque<String>,
    scroll: usize,
}

impl Play {
    fn rnd(&mut self, n: i32) -> i32 {
        self.rng ^= self.rng << 13;
        self.rng ^= self.rng >> 17;
        self.rng ^= self.rng << 5;
        (self.rng % n as u32) as i32
    }

    fn add_line(&mut self, s: String) {
        if self.lines.len() == KEPT {
            self.lines.pop_front();
        }
        self.lines.push_back(s);
        if self.scroll > 0 && self.scroll + SHOWN < self.lines.len() {
            self.scroll += 1; // a view scrolled back stays on its lines
        }
    }

    fn note(&mut self, s: String) {
        self.add_line(format!("* {s}"));
    }

    // check notes a call that failed, with why
    fn check(&mut self, r: lxt::Result<()>, call: &str) -> bool {
        if let Err(e) = &r {
            let why = pick(e.code == -1, e.message.as_str(), word(CODES, -e.code));
            self.note(format!("{call}: {why}"));
        }
        r.is_ok()
    }

    fn field_w(&self) -> i32 {
        self.scr.cols - PANEL
    }

    fn playable(&self) -> bool {
        self.field_w() >= 8 && self.scr.rows >= 6
    }

    fn inside(&self, [x, y]: [i32; 2]) -> bool {
        x >= 1 && x <= self.field_w() - 2 && y >= 1 && y <= self.scr.rows - 2
    }

    fn clamp_player(&mut self) {
        self.px = self.px.clamp(Q, (self.field_w() - 2) * Q + Q - 1);
        self.py = self.py.clamp(Q, (self.scr.rows - 2) * Q + Q - 1);
    }

    fn place_dot(&mut self, i: usize) {
        for _ in 0..100 {
            let x = 1 + self.rnd(self.field_w() - 2);
            let y = 1 + self.rnd(self.scr.rows - 2);
            let player = [x, y] == [self.px / Q, self.py / Q];
            if !player && !(0..DOTS).any(|j| j != i && self.dots[j] == [x, y]) {
                self.dots[i] = [x, y];
                return;
            }
        }
    }

    // spawn_foe starts foe i on a row, at the edge it enters from or anywhere
    fn spawn_foe(&mut self, i: usize, edge: bool) {
        let w = self.field_w() - 2;
        self.foes[i][1] = 1 + self.rnd(self.scr.rows - 2);
        self.foes[i][0] = match (edge, FOE_SPEED[i] > 0) {
            (true, true) => Q,
            (true, false) => w * Q + Q - 1,
            (false, _) => (1 + self.rnd(w)) * Q,
        };
    }

    // resize takes the new size and puts what the field lost back inside it
    fn resize(&mut self, cols: i32, rows: i32) {
        (self.scr.cols, self.scr.rows) = (cols, rows);
        let n = cols.max(1) as usize * rows.max(1) as usize;
        self.scr.cells.resize(n, Cell::default());
        if self.playable() {
            self.clamp_player();
            for i in 0..DOTS {
                if !self.inside(self.dots[i]) {
                    self.place_dot(i);
                }
            }
            for i in 0..FOES {
                if !self.inside([self.foes[i][0] / Q, self.foes[i][1]]) {
                    self.spawn_foe(i, false);
                }
            }
        }
    }

    // step moves the player by the keys in held: up 0x11, down 0x22, left 0x44, right 0x88
    fn step(&mut self, held: u32, [sx, sy]: [i32; 2]) {
        if self.playable() {
            let on = |bits: u32| i32::from(held & bits != 0);
            self.px += (on(0x88) - on(0x44)) * sx;
            self.py += (on(0x22) - on(0x11)) * sy;
            self.clamp_player();
        }
    }

    // fork_child forks a child that asks the library for the size and exits with
    // what it returned, and waits two seconds for it, killing it should it hang
    #[cfg(unix)]
    fn fork_child(&mut self, t: &Terminal) {
        let (pid, mut st) = (unsafe { sys::fork() }, 0);
        if pid == 0 {
            let code = t.size().map_or_else(|e| e.code, |_| 0);
            unsafe { sys::_exit(code & 0xff) }
        }
        let ended = (0..200).any(|_| {
            thread::sleep(Duration::from_millis(10));
            pid < 0 || unsafe { sys::waitpid(pid, &mut st, sys::WNOHANG) } == pid
        });
        let rc = i32::from((st >> 8) as u8 as i8); // the exit status, a byte
        self.note(match (pid, ended, st & 0x7f) {
            (..=-1, _, _) => format!("fork: {}", std::io::Error::last_os_error()),
            (_, false, _) => unsafe {
                sys::kill(pid, sys::SIGKILL);
                sys::waitpid(pid, &mut st, 0);
                "fork: the child hung and was killed".into()
            },
            (_, _, 0) => format!("fork: child's size returned {rc} {}", word(CODES, -rc)),
            (_, _, sig) => format!("fork: the child died of signal {sig}"),
        });
    }

    #[cfg(not(unix))]
    fn fork_child(&mut self, _: &Terminal) {
        self.note("fork: none on Windows".into());
    }

    // command acts on a key pressed, c the rune of a rune key or NUL
    fn command(&mut self, t: &Terminal, key: Key, c: char) {
        self.quit |= key == Key::ESCAPE || c == 'q';
        self.runes ^= c == 'u';
        if c == 't' {
            self.stress_until = Some(Instant::now() + Duration::from_secs(3));
        }
        if (key == Key::CTRL_Z || c == 'z') && self.check(t.suspend(), "suspend") {
            self.note("suspend: back".into());
        }
        if c == 'k' {
            self.fork_child(t);
        }
        if c == 'e' {
            lxt::emergency_reset();
            std::process::exit(3); // the Terminal is never dropped: no fini
        }
        let (call, r) = match c {
            'r' => {
                self.want = !self.want;
                self.keys = format!("asking for {}", pick(self.want, "releases", "presses"));
                let any = KeySource::CONSOLE | KeySource::PROTOCOL;
                let allow = pick(self.want, any, KeySource(0));
                let report = pick(self.want, KeyReport::RELEASES, KeyReport::PRESSES);
                ("set_key_report", t.set_key_report(report, allow))
            }
            'm' => {
                self.mouse = (self.mouse + 1) % 4;
                ("set_mouse", t.set_mouse(MouseMode(MOUSE_MODES[self.mouse])))
            }
            'v' => {
                self.paste = !self.paste;
                ("set_paste", t.set_paste(self.paste))
            }
            'f' => {
                self.focus = !self.focus;
                self.focused = pick(self.focus, "on", "off");
                ("set_focus", t.set_focus(self.focus))
            }
            'c' => {
                self.cursor = !self.cursor;
                ("show_cursor", t.show_cursor(self.cursor))
            }
            'S' => ("sync", t.sync()),
            _ => return,
        };
        self.check(r, call);
    }

    // handle logs every field an event carries in one line, a wheel step only at
    // the log's end, and acts on it
    fn handle(&mut self, t: &Terminal, e: Event) {
        match e {
            Event::Key {
                key,
                rune,
                mods: m,
                action,
                lost,
                ..
            } => {
                let (k, a) = (key_name(key, rune), word(KEY_ACTIONS, action.0));
                let (m, lost) = (mods(m), pick(lost, " lost", ""));
                self.add_line(format!("key {k} {m} {a}{lost}"));
                let c = rune.filter(|_| key == Key::RUNE).unwrap_or('\0');
                let bit = match key.0.wrapping_sub(Key::UP.0) {
                    b if b < 4 => Some(u32::from(b)),
                    _ => "wsad".find(c).map(|i| 4 + i as u32),
                };
                match (bit, action, self.releases) {
                    (None, KeyAction::PRESS, _) => self.command(t, key, c),
                    (Some(b), KeyAction::PRESS, true) => self.held |= 1 << b,
                    (Some(b), KeyAction::RELEASE, true) => self.held &= !(1 << b),
                    (Some(_), KeyAction::RELEASE, false) => {}
                    (Some(b), _, false) => self.step(1 << b, [Q, Q]),
                    _ => {}
                }
            }
            Event::Mouse {
                x,
                y,
                button,
                action,
                mods: m,
                touch,
            } => {
                let (b, a) = (word(BUTTONS, button.0), word(MOUSE_ACTIONS, action.0));
                let (m, touch) = (mods(m), pick(touch, " touch", ""));
                let up = button == MouseButton::WHEEL_UP;
                let down = button == MouseButton::WHEEL_DOWN;
                if !(up || down) || self.scroll == 0 {
                    self.add_line(format!("mouse {x},{y} {b} {a} {m}{touch}"));
                }
                // The wheel scrolls one line a step, from the end past its own line
                let most = self.lines.len().saturating_sub(SHOWN);
                self.scroll = match (up, down) {
                    (true, _) => (self.scroll + 1 + usize::from(self.scroll == 0)).min(most),
                    (_, true) => self.scroll.saturating_sub(1),
                    _ => self.scroll,
                };
                let pressed = action == MouseAction::PRESS || action == MouseAction::DRAG;
                let buttons = MouseButton::LEFT.0..=MouseButton::RIGHT.0;
                if pressed && buttons.contains(&button.0) && self.inside([x, y]) {
                    self.mark = [x, y];
                }
            }
            Event::Resize { cols, rows } => {
                self.add_line(format!("resize {cols}x{rows}"));
                self.resizes += 1;
                self.resize(cols, rows);
            }
            Event::Paste(text) => {
                let shown = |b: u8| pick((0x20..0x7f).contains(&b), b as char, '.');
                let first: String = text.bytes().take(20).map(shown).collect();
                self.add_line(format!("paste {} \"{first}\"", text.len()));
            }
            Event::Focus(focused) => {
                self.focused = pick(focused, "in", "out");
                self.add_line(format!("focus {}", self.focused));
            }
            Event::KeyReport { report, source } => {
                (self.releases, self.held) = (report == KeyReport::RELEASES, 0);
                let r = pick(self.releases, "releases", "presses");
                let s = word(SOURCES, source.0);
                self.add_line(format!("report {r} {s}"));
                self.keys = pick(source.0 == 0, r.into(), format!("{r} from {s}"));
            }
            Event::MouseLeave => self.add_line("mouse leave".into()),
            Event::GuardLost(why) => self.add_line(why),
            Event::Colors => self.add_line("colors".into()),
            Event::Error(text) => {
                self.add_line(format!("error {text}"));
                (self.err, self.quit) = (text, true);
            }
            Event::Closed => {
                self.add_line("closed".into());
                self.quit = true;
            }
        }
    }

    // update moves what moves a frame: the keys held, the foes, and what touches
    fn update(&mut self) {
        if !self.playable() {
            return;
        }
        if self.releases {
            self.step(self.held, STEP);
        }
        let at = [self.px / Q, self.py / Q];
        for i in 0..DOTS {
            if self.dots[i] == at {
                self.score += 1;
                self.place_dot(i);
            }
        }
        for (i, speed) in FOE_SPEED.into_iter().enumerate() {
            self.foes[i][0] += speed;
            if !self.inside([self.foes[i][0] / Q, self.foes[i][1]]) {
                self.spawn_foe(i, true);
            }
            if [self.foes[i][0] / Q, self.foes[i][1]] == at {
                (self.score, self.hits) = (0, self.hits + 1);
                self.spawn_foe(i, true);
            }
        }
    }

    fn draw(&mut self, stress: bool, hooks: u64) {
        let (w, playable, x) = (self.field_w(), self.playable(), self.field_w().max(0) + 1);
        let mark = self.inside(self.mark).then_some(self.mark);
        let s = &mut self.scr;
        let (cols, rows, phase) = (s.cols, s.rows, self.phase & 511);
        for (i, c) in s.cells.iter_mut().enumerate() {
            let u = (i as i32 % cols.max(1)) as u32;
            let v = (i as i32 / cols.max(1)) as u32;
            *c = Cell::new(' ', TEXT, BG, Attr::NONE);
            if stress {
                // every cell another color each frame
                let (r, g) = (tri(u * 4 + phase * 6), tri(v * 8 + phase * 4));
                c.bg = [r, g / 3, 40 + tri((u + v) * 3 + phase * 2) / 4];
            }
        }
        if playable {
            for y in 0..rows {
                let [l, m, r] = match y {
                    0 => ['┌', '─', '┐'],
                    y if y == rows - 1 => ['└', '─', '┘'],
                    _ => ['│', ' ', '│'],
                };
                for i in 0..w {
                    s.put(i, y, pick(i == 0, l, pick(i == w - 1, r, m)), EDGE, 0);
                }
            }
            for [x, y] in self.dots {
                s.put(x, y, '•', DOT, 0);
            }
            for [x, y] in self.foes {
                s.put(x / Q, y, '■', FOE, 0);
            }
            if let Some([x, y]) = mark {
                s.put(x, y, '+', MARK, Attr::BOLD.0);
            }
            s.put(self.px / Q, self.py / Q, '@', PLAYER, Attr::BOLD.0);
        }

        let b = self.blocked.as_secs_f64() * 1e3;
        let peak = self.peak.as_secs_f64() * 1e3;
        let (mouse, color) = (word(MOUSE_NAMES, self.mouse), word(COLORS, self.color));
        let paste = pick(self.paste, "on", "off");
        let cursor = pick(self.cursor, "on", "off");
        let (stressed, back) = (pick(stress, "  stress", ""), self.scroll);
        let panel = [
            format!("size {cols}x{rows}  color {color}"),
            format!("keys {}", self.keys),
            format!("mouse {mouse}  paste {paste}  focus {}", self.focused),
            format!("fps {}  flushed {}{stressed}", self.fps, self.frames),
            format!("blocked {b:.1} ms  peak {peak:.1} ms"),
            format!("resizes {}  hook calls {hooks}", self.resizes),
            format!("score {}  hits {}  cursor {cursor}", self.score, self.hits),
            pick(back > 0, format!("events back {back}"), "events".into()),
        ];
        s.text(x, 0, "lxt-play Rust", HEAD, Attr::BOLD.0);
        for (y, line) in panel.iter().enumerate() {
            s.text(x, 1 + y as i32, line, pick(y == 7, HEAD, TEXT), 0);
        }
        for i in 0..SHOWN {
            let (age, n) = (back + SHOWN - 1 - i, self.lines.len());
            if age < n {
                s.text(x, 9 + i as i32, &self.lines[n - 1 - age], TEXT, 0);
            }
        }
        if self.runes {
            let mut end = s.text(x, 21, "runes", TEXT, 0);
            for r in TEST_RUNES {
                end = s.text(end, 21, &format!(" {:X}:", u32::from(r)), TEXT, 0);
                s.put(end, 21, cell_rune(r), TEXT, Attr::REVERSE.0);
                end += 1;
            }
            end = s.text(x, 22, "attrs", TEXT, 0);
            for (i, attrs) in SAMPLES.into_iter().enumerate() {
                let fg = pick(attrs & Attr::FG256.0 != 0, PAL, TEXT);
                end = s.text(end, 22, " ", TEXT, 0);
                end = s.text(end, 22, word(LABELS, i), fg, attrs);
            }
        } else {
            s.text(x, 21, "q quit  r keys  m mouse  v paste  f focus", DIM, 0);
            s.text(x, 22, "c cursor  S sync  t stress  z suspend", DIM, 0);
        }
        s.text(x, 23, "u runes  e crash  k fork  arrows/wasd", DIM, 0);
    }

    // frame moves the game a frame, draws it and hands it over, and keeps the counts
    fn frame(&mut self, t: &Terminal, now: Instant, stress: bool, hooks: u64) {
        self.update();
        self.draw(stress, hooks);
        let (cols, rows) = (self.scr.cols.max(0) as usize, self.scr.rows.max(0) as usize);
        let _ = t.flush(&self.scr.cells, cols, rows);
        if self.cursor && self.playable() {
            let _ = t.move_cursor(self.px / Q, self.py / Q);
        }
        (self.frames, self.second_frames) = (self.frames + 1, self.second_frames + 1);
        self.blocked = t.blocked();
        self.peak_now = self.peak_now.max(self.blocked);
        let elapsed = now - *self.second.get_or_insert(now);
        if elapsed >= Duration::from_secs(1) {
            let fps = u128::from(self.second_frames) * 1_000_000_000 / elapsed.as_nanos();
            (self.fps, self.peak, self.peak_now) = (fps as u64, self.peak_now, Duration::ZERO);
            (self.second_frames, self.second) = (0, Some(now));
        }
        if stress {
            (self.stress_frames, self.phase) = (self.stress_frames + 1, self.phase.wrapping_add(1));
        } else if self.stress_frames > 0 {
            self.note(format!("stress: {} frames in 3 s", self.stress_frames));
            self.stress_frames = 0;
        }
    }
}

// flags reads --mode and --fps, or None for usage
fn flags() -> Option<(Option<ColorMode>, u32)> {
    let (mut mode, mut fps) = (None, 60);
    let modes = ["detect", "256", "true", "16", "none"]; // detect, then ColorMode's values
    for a in std::env::args().skip(1) {
        match (a.strip_prefix("--fps="), a.strip_prefix("--mode=")) {
            (Some(n), _) => fps = n.parse().ok().filter(|n| (1..=1000).contains(n))?,
            (_, Some(m)) => mode = modes.iter().position(|&n| n == m)?.checked_sub(1),
            _ => return None,
        }
    }
    Some((mode.map(|m| ColorMode(m as u8)), fps))
}

fn run() -> Result<(), String> {
    let usage = "usage: lxt-play [--mode=detect|256|true|16|none] [--fps=N]";
    let (mode, fps) = flags().ok_or(usage)?;
    let t = Arc::new(Terminal::new(mode).map_err(|e| e.to_string())?);
    let hooks = Arc::new(AtomicU64::new(0));
    let counted = Arc::clone(&hooks);
    // The hook is set before init, so no resize goes uncounted
    let hooked = t.on_resize(move |_, _| _ = counted.fetch_add(1, Relaxed));
    let _ = std::io::stdout().flush();
    let started = hooked
        .and_then(|()| t.init())
        .and_then(|()| Ok((t.size()?, t.color_mode()?)));
    let ((cols, rows), color) = started.map_err(|e| e.to_string())?;
    let mut p = Play {
        color: color.0,
        px: (cols - PANEL) / 2 * Q,
        py: rows / 2 * Q,
        keys: "presses".into(),
        focused: "off",
        rng: 0x9E37_79B9,
        ..Default::default()
    };
    p.resize(cols, rows);

    // The poller: one thread polls the Terminal, with no timeout, until woken to quit
    let quit = Arc::new(AtomicBool::new(false));
    let (tx, rx) = mpsc::channel();
    let poller = {
        let (t, quit) = (Arc::clone(&t), Arc::clone(&quit));
        thread::spawn(move || {
            let mut batch = Vec::new();
            while !quit.load(Relaxed) {
                if let Err(e) = t.poll(&mut batch, None) {
                    batch.push(Event::Error(e.to_string()));
                }
                for e in batch.drain(..) {
                    let last = matches!(e, Event::Closed | Event::Error(_));
                    if tx.send(e).is_err() || last {
                        return;
                    }
                }
            }
        })
    };

    let period = Duration::from_secs(1) / fps;
    let mut next = Instant::now();
    while !p.quit {
        let now = Instant::now();
        let stress = p.stress_until.is_some_and(|s| now < s);
        let wait = pick(stress, Duration::ZERO, next.saturating_duration_since(now));
        let first = rx.recv_timeout(wait);
        p.quit |= first == Err(mpsc::RecvTimeoutError::Disconnected);
        for e in first.into_iter().chain(rx.try_iter()) {
            if !p.quit {
                p.handle(&t, e);
            }
        }
        let now = Instant::now();
        if !p.quit && (stress || now >= next) {
            p.frame(&t, now, stress, hooks.load(Relaxed));
            next = pick(!stress && next + period > now, next + period, now + period);
        }
    }

    quit.store(true, Relaxed);
    let _ = t.wake();
    let _ = poller.join();
    let _ = t.fini();
    let (frames, resizes, hooks) = (p.frames, p.resizes, hooks.load(Relaxed));
    let line = format!("lxt-play Rust: {frames} frames, {resizes} resizes, {hooks} hook calls");
    let _ = writeln!(std::io::stdout(), "{line}"); // println! panics where the terminal hung up
    pick(p.err.is_empty(), Ok(()), Err(p.err))
}

fn main() {
    if let Err(e) = run() {
        let usage = e.starts_with("usage:");
        let _ = writeln!(std::io::stderr(), "{}{e}", pick(usage, "", "lxt-play: "));
        std::process::exit(pick(usage, 2, 1));
    }
}
