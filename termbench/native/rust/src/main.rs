//! Term Bench native harness for Rust: termbench encode's back to back loop over
//! ratatui (its Terminal over crossterm) or crossterm alone, writing into a sink
//! that counts and drops, with every allocation counted.
use std::alloc::{GlobalAlloc, Layout, System};
use std::collections::HashMap;
use std::io::{self, Write};
use std::sync::atomic::{AtomicU64, Ordering::Relaxed};
use std::time::Instant;

struct Counting;
static MALLOCS: AtomicU64 = AtomicU64::new(0);
static ALLOCB: AtomicU64 = AtomicU64::new(0);
unsafe impl GlobalAlloc for Counting {
    unsafe fn alloc(&self, l: Layout) -> *mut u8 {
        MALLOCS.fetch_add(1, Relaxed);
        ALLOCB.fetch_add(l.size() as u64, Relaxed);
        unsafe { System.alloc(l) }
    }
    unsafe fn dealloc(&self, p: *mut u8, l: Layout) {
        unsafe { System.dealloc(p, l) }
    }
    unsafe fn realloc(&self, p: *mut u8, l: Layout, n: usize) -> *mut u8 {
        MALLOCS.fetch_add(1, Relaxed);
        ALLOCB.fetch_add(n as u64, Relaxed);
        unsafe { System.realloc(p, l, n) }
    }
}
#[global_allocator]
static A: Counting = Counting;

/// A sink that counts what it is given and drops it, keeping a copy with -rec
struct Sink {
    n: std::rc::Rc<std::cell::Cell<u64>>,
    rec: Option<std::fs::File>,
}
impl Write for Sink {
    fn write(&mut self, b: &[u8]) -> io::Result<usize> {
        self.n.set(self.n.get() + b.len() as u64);
        if let Some(f) = &mut self.rec {
            f.write_all(b)?;
        }
        Ok(b.len())
    }
    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Hash)]
struct TbCell {
    rune: u32,
    fg: [u8; 3],
    bg: [u8; 3],
    attrs: u16,
}
const A_BOLD: u16 = 1;
const A_ITALIC: u16 = 4;
const A_UNDER: u16 = 8;
const A_FG256: u16 = 64;
const A_BG256: u16 = 128;

struct Scene {
    w: u16,
    h: u16,
    uniq: Vec<TbCell>,
    idx: Vec<Vec<u32>>,
}

fn load(path: &str) -> Scene {
    let data = std::fs::read(path).expect("frames");
    let (mut w, mut h, mut uniq, mut idx, mut seen) = (0, 0, vec![], vec![], HashMap::new());
    let mut o = 0;
    while o + 4 <= data.len() {
        w = u16::from_le_bytes([data[o], data[o + 1]]);
        h = u16::from_le_bytes([data[o + 2], data[o + 3]]);
        o += 4;
        let mut ix = Vec::with_capacity(w as usize * h as usize);
        for _ in 0..w as usize * h as usize {
            let b = &data[o..o + 12];
            let c = TbCell {
                rune: u32::from_le_bytes([b[0], b[1], b[2], b[3]]),
                fg: [b[4], b[5], b[6]],
                bg: [b[7], b[8], b[9]],
                attrs: u16::from_le_bytes([b[10], b[11]]),
            };
            let j = *seen.entry(c).or_insert_with(|| {
                uniq.push(c);
                uniq.len() as u32 - 1
            });
            ix.push(j);
            o += 12;
        }
        idx.push(ix);
    }
    Scene { w, h, uniq, idx }
}

trait Lib {
    fn frame(&mut self, s: &Scene, i: usize);
}

fn step(l: &mut Box<dyn Lib>, s: &Scene, i: usize, rec: &mut Option<std::fs::File>) {
    l.frame(s, i);
    if let Some(f) = rec {
        f.write_all(b"\x1b_TBF\x1b\\").unwrap();
    }
}

// --- ratatui: a Terminal over crossterm, a fixed viewport of the scene's size ---

mod rt {
    use super::*;
    use ratatui::buffer::Cell;
    use ratatui::layout::Rect;
    use ratatui::prelude::CrosstermBackend;
    use ratatui::style::{Color, Modifier};
    use ratatui::{Terminal, TerminalOptions, Viewport};

    pub struct Rt {
        t: Terminal<CrosstermBackend<Sink>>,
        cells: Vec<Cell>,
    }

    fn color(c: [u8; 3], pal: bool) -> Color {
        if pal {
            Color::Indexed(c[0])
        } else {
            Color::Rgb(c[0], c[1], c[2])
        }
    }

    pub fn new(s: &Scene, sink: Sink) -> Rt {
        let opts = TerminalOptions {
            viewport: Viewport::Fixed(Rect::new(0, 0, s.w, s.h)),
        };
        let t = Terminal::with_options(CrosstermBackend::new(sink), opts).expect("terminal");
        let cells = s
            .uniq
            .iter()
            .map(|c| {
                let mut m = Modifier::empty();
                if c.attrs & A_BOLD != 0 {
                    m |= Modifier::BOLD
                }
                if c.attrs & A_ITALIC != 0 {
                    m |= Modifier::ITALIC
                }
                if c.attrs & A_UNDER != 0 {
                    m |= Modifier::UNDERLINED
                }
                let mut u = [0; 4];
                let mut cell = Cell::default();
                cell.set_symbol(char::from_u32(c.rune).unwrap_or(' ').encode_utf8(&mut u));
                cell.set_fg(color(c.fg, c.attrs & A_FG256 != 0))
                    .set_bg(color(c.bg, c.attrs & A_BG256 != 0));
                cell.modifier = m;
                cell
            })
            .collect();
        Rt { t, cells }
    }

    impl Lib for Rt {
        // immediate mode, as ratatui is used: the frame is drawn whole into the
        // buffer draw hands over, and ratatui diffs it against the last one
        fn frame(&mut self, s: &Scene, i: usize) {
            let (cells, ix) = (&self.cells, &s.idx[i]);
            self.t
                .draw(|f| {
                    for (d, &k) in f.buffer_mut().content.iter_mut().zip(ix) {
                        d.clone_from(&cells[k as usize]);
                    }
                })
                .expect("draw");
        }
    }
}

// --- crossterm alone: the app diffs and queues commands, as with tcell ---

mod ct {
    use super::*;
    use crossterm::cursor::MoveTo;
    use crossterm::queue;
    use crossterm::style::{
        Attribute, Color, Colors, Print, ResetColor, SetAttribute, SetBackgroundColor, SetColors,
        SetForegroundColor,
    };

    pub struct Ct {
        out: Vec<u8>,
        run: String,
        sink: Sink,
        prev: Vec<u32>,
        full: bool,
    }

    fn color(c: [u8; 3], pal: bool) -> Color {
        if pal {
            Color::AnsiValue(c[0])
        } else {
            Color::Rgb {
                r: c[0],
                g: c[1],
                b: c[2],
            }
        }
    }

    pub fn new(s: &Scene, sink: Sink, full: bool) -> Ct {
        let n = s.w as usize * s.h as usize;
        Ct {
            out: Vec::with_capacity(1 << 20),
            run: String::with_capacity(1024),
            sink,
            prev: vec![u32::MAX; n],
            full,
        }
    }

    impl Lib for Ct {
        // each changed cell, or every cell when full: a move unless the cursor
        // is there, the colors and attributes where they differ from the last
        // cell printed, and runs of cells alike printed as one string
        fn frame(&mut self, s: &Scene, i: usize) {
            let (w, ix, o, run) = (s.w as usize, &s.idx[i], &mut self.out, &mut self.run);
            o.clear();
            run.clear();
            let (mut cur, mut last): (Option<(usize, usize)>, Option<TbCell>) = (None, None);
            for y in 0..s.h as usize {
                let (r, p) = (&ix[y * w..(y + 1) * w], &mut self.prev[y * w..(y + 1) * w]);
                if !self.full && r == p {
                    continue;
                }
                for x in 0..w {
                    if !self.full && r[x] == p[x] {
                        continue;
                    }
                    p[x] = r[x];
                    let c = s.uniq[r[x] as usize];
                    let alike =
                        last.is_some_and(|l| l.fg == c.fg && l.bg == c.bg && l.attrs == c.attrs);
                    let here = cur == Some((x, y));
                    if !(here && alike) && !run.is_empty() {
                        queue!(o, Print(&*run)).unwrap();
                        run.clear();
                    }
                    if !here {
                        queue!(o, MoveTo(x as u16, y as u16)).unwrap();
                    }
                    if !alike {
                        if last.map(|l| l.attrs & 0x3f) != Some(c.attrs & 0x3f) {
                            queue!(o, ResetColor).unwrap();
                            if c.attrs & A_BOLD != 0 {
                                queue!(o, SetAttribute(Attribute::Bold)).unwrap()
                            }
                            if c.attrs & A_ITALIC != 0 {
                                queue!(o, SetAttribute(Attribute::Italic)).unwrap()
                            }
                            if c.attrs & A_UNDER != 0 {
                                queue!(o, SetAttribute(Attribute::Underlined)).unwrap()
                            }
                            last = None;
                        }
                        let (fg, bg) = (
                            color(c.fg, c.attrs & A_FG256 != 0),
                            color(c.bg, c.attrs & A_BG256 != 0),
                        );
                        let dfg = last.map(|l| (l.fg, l.attrs & A_FG256))
                            != Some((c.fg, c.attrs & A_FG256));
                        let dbg = last.map(|l| (l.bg, l.attrs & A_BG256))
                            != Some((c.bg, c.attrs & A_BG256));
                        match (dfg, dbg) {
                            (true, true) => queue!(o, SetColors(Colors::new(fg, bg))).unwrap(),
                            (true, false) => queue!(o, SetForegroundColor(fg)).unwrap(),
                            (false, true) => queue!(o, SetBackgroundColor(bg)).unwrap(),
                            _ => {}
                        }
                    }
                    run.push(char::from_u32(c.rune).unwrap_or(' '));
                    (last, cur) = (Some(c), Some((x + 1, y)));
                }
            }
            if !run.is_empty() {
                queue!(o, Print(&*run)).unwrap();
            }
            self.sink.write_all(o).unwrap();
            self.sink.flush().unwrap();
        }
    }
}

fn main() {
    let (mut lib, mut frames, mut runs, mut path, mut rec, mut full) =
        (String::new(), 600, 7, String::new(), None, false);
    let a: Vec<String> = std::env::args().collect();
    let mut i = 1;
    while i < a.len() {
        match a[i].as_str() {
            "-lib" => {
                i += 1;
                lib = a[i].clone()
            }
            "-frames" => {
                i += 1;
                frames = a[i].parse().unwrap()
            }
            "-runs" => {
                i += 1;
                runs = a[i].parse().unwrap()
            }
            "-rec" => {
                i += 1;
                rec = Some(std::fs::File::create(&a[i]).unwrap())
            }
            "-full" => full = true,
            "-mode" => i += 1,
            p => path = p.to_string(),
        }
        i += 1;
    }
    let s = load(&path);
    let n = std::rc::Rc::new(std::cell::Cell::new(0u64));
    let mut mark = rec.as_ref().map(|f| f.try_clone().unwrap());
    let sink = Sink { n: n.clone(), rec };
    let mut l: Box<dyn Lib> = match lib.as_str() {
        "ratatui" => Box::new(rt::new(&s, sink)),
        "crossterm" => Box::new(ct::new(&s, sink, full)),
        _ => panic!("-lib ratatui|crossterm"),
    };
    let nf = s.idx.len();
    let mut k = 0usize;
    for _ in 0..nf.min(60) {
        step(&mut l, &s, k % nf, &mut mark);
        k += 1;
    }
    let (mut t, mut b, mut m, mut ab) = (vec![], 0u64, 0u64, 0u64);
    for _ in 0..runs {
        let (b0, m0, a0) = (n.get(), MALLOCS.load(Relaxed), ALLOCB.load(Relaxed));
        let t0 = Instant::now();
        for _ in 0..frames {
            step(&mut l, &s, k % nf, &mut mark);
            k += 1;
        }
        t.push(t0.elapsed().as_nanos() as f64 / frames as f64);
        b += n.get() - b0;
        m += MALLOCS.load(Relaxed) - m0;
        ab += ALLOCB.load(Relaxed) - a0;
    }
    let mut ts = t.clone();
    ts.sort_by(|a, b| a.partial_cmp(b).unwrap());
    let nn = (frames * runs) as f64;
    // a frame's median and least microseconds, its bytes, allocations and bytes allocated
    println!(
        "{:.1} {:.1} {:.0} {:.1} {:.0}",
        ts[runs / 2] / 1e3,
        ts[0] / 1e3,
        b as f64 / nn,
        m as f64 / nn,
        ab as f64 / nn
    );
}
