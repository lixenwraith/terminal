//! A terminal for Rust over liblxt, the C ABI of the Go module
//! github.com/lixenwraith/terminal: frames of cells, diffed and written without
//! allocation, and keys, the mouse and resizes as events. Its capi/README.md
//! states the contract: a forked child's calls fail, and an initialized Terminal
//! takes SIGWINCH (`on_resize`) and, until `set_signals(false)`, SIGTERM and SIGHUP.
use std::ffi::{c_int, c_void, CStr, CString};
use std::fmt;
use std::ops::{BitAnd, BitOr, BitOrAssign};
use std::path::Path;
use std::ptr::NonNull;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use std::time::Duration;

use lxt_sys as sys;

macro_rules! newtype {
    ($(#[$doc:meta] $name:ident($repr:ty);)*) => {$(
        #[$doc]
        #[repr(transparent)]
        #[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
        pub struct $name(pub $repr);
    )*};
}

macro_rules! bits {
    ($($name:ident),*) => {$(
        impl $name {
            /// Whether every bit of `other` is set here
            pub fn contains(self, other: Self) -> bool {
                self.0 & other.0 == other.0
            }
        }
        impl BitOr for $name {
            type Output = Self;
            fn bitor(self, other: Self) -> Self {
                Self(self.0 | other.0)
            }
        }
        impl BitAnd for $name {
            type Output = Self;
            fn bitand(self, other: Self) -> Self {
                Self(self.0 & other.0)
            }
        }
        impl BitOrAssign for $name {
            fn bitor_assign(&mut self, other: Self) {
                self.0 |= other.0;
            }
        }
    )*};
}

newtype! {
    /// A named key; `Key::RUNE` for text, its character in the event
    Key(u16);
    /// The modifiers held and the locks on, as bits
    Modifier(u8);
    /// A press, a repeat or a release
    KeyAction(u8);
    /// How much a terminal reports of each key, as bits
    KeyReport(u8);
    /// Where key releases come from, as bits
    KeySource(u8);
    /// A mouse button, a wheel direction among them
    MouseButton(u8);
    /// A press, a release, a move or a drag
    MouseAction(u8);
    /// Which pointer events are reported, as bits
    MouseMode(u8);
    /// What a terminal's colors are
    ColorMode(u8);
    /// One of the terminal's own colors: 0 to 255 its palette's, and the two named
    TermColor(u16);
    /// The cursor's shape and whether it blinks, `DEFAULT` the terminal's own
    CursorShape(u8);
    /// What a copy goes to: the clipboard, or the text last selected
    Selection(u8);
    /// A cell's style, and how to read its colors, as bits
    Attr(u16);
    /// How an `Extra` colors its cell's underline
    Under(u8);
}

bits!(Modifier, KeyReport, KeySource, MouseMode, Attr);

include!("consts.rs");

impl Under {
    /// The text's color
    pub const TEXT: Under = Under(sys::LXT_UNDER_TEXT);
    /// `under` as RGB
    pub const RGB: Under = Under(sys::LXT_UNDER_RGB);
    /// The palette index in `under`'s first byte
    pub const INDEX: Under = Under(sys::LXT_UNDER_INDEX);
}

/// A cell's `rune` from here on is a cluster's number, one of `CLUSTER_MOST` that
/// `Terminal::set_cluster` names
pub const CLUSTER_FIRST: u32 = sys::LXT_CLUSTER_FIRST;
pub const CLUSTER_MOST: u32 = sys::LXT_CLUSTER_MOST;

/// One glyph in one column, or under `Attr::WIDE` a wide rune or a cluster in this
/// one and the next, an `Attr::SPACER` with no rune, as the Go package's terminal.Cell;
/// with `Attr::FG256` or `Attr::BG256` the color's first byte is a palette index
#[repr(C)]
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct Cell {
    pub rune: u32,
    pub fg: [u8; 3],
    pub bg: [u8; 3],
    pub attrs: Attr,
}

const _: () = assert!(std::mem::size_of::<Cell>() == std::mem::size_of::<sys::lxt_cell>());

impl Cell {
    pub const fn new(ch: char, fg: [u8; 3], bg: [u8; 3], attrs: Attr) -> Cell {
        Cell {
            rune: ch as u32,
            fg,
            bg,
            attrs,
        }
    }
}

/// What a cell holds past its 12 bytes, in the plane `Terminal::flush_extras` takes:
/// the link it is part of, a number `set_link` names or 0, and its underline's color
#[repr(C)]
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct Extra {
    pub link: u32,
    pub under: [u8; 3],
    pub kind: Under,
}

const _: () = assert!(std::mem::size_of::<Extra>() == std::mem::size_of::<sys::lxt_extra>());

/// The character a cell draws for `ch`: itself, or a space or U+FFFD in its place
pub fn cell_rune(ch: char) -> char {
    let r = unsafe { sys::lxt_cell_rune(ch as i32) };
    char::from_u32(r as u32).unwrap_or(char::REPLACEMENT_CHARACTER)
}

/// What an event says
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Event {
    /// A key; in full (`full`) named apart from what it types: `rune` its
    /// character unshifted, `text` what it types, `mods` every modifier held
    Key {
        key: Key,
        rune: Option<char>,
        shifted: Option<char>,
        base: Option<char>,
        text: String,
        mods: Modifier,
        action: KeyAction,
        lost: bool,
        full: bool,
    },
    Mouse {
        x: i32,
        y: i32,
        button: MouseButton,
        action: MouseAction,
        mods: Modifier,
        touch: bool,
    },
    Resize {
        cols: i32,
        rows: i32,
    },
    Paste(String),
    Focus(bool),
    KeyReport {
        report: KeyReport,
        source: KeySource,
    },
    /// The pointer left the window; a terminal says no such thing
    MouseLeave,
    /// The guard ended first, and why: nothing gives the terminal back if the program
    /// dies now
    GuardLost(String),
    /// The colors `Terminal::ask_colors` asked for are answered, or one is another now
    Colors,
    Error(String),
    Closed,
}

impl Event {
    // from copies a raw event, its text with it, before the next poll voids that
    fn from(e: &sys::lxt_event) -> Event {
        let text = || {
            if e.text.is_null() {
                return String::new();
            }
            let bytes =
                unsafe { std::slice::from_raw_parts(e.text.cast::<u8>(), e.text_len as usize) };
            String::from_utf8_lossy(bytes).into_owned()
        };
        let mods = Modifier(e.mods);
        match e.type_ {
            sys::LXT_EVENT_KEY => Event::Key {
                key: Key(e.key),
                rune: (e.key == sys::LXT_KEY_RUNE && e.rune != 0)
                    .then(|| char::from_u32(e.rune as u32))
                    .flatten(),
                shifted: (e.shifted != 0)
                    .then(|| char::from_u32(e.shifted as u32))
                    .flatten(),
                base: (e.base != 0)
                    .then(|| char::from_u32(e.base as u32))
                    .flatten(),
                text: text(),
                mods,
                action: KeyAction(e.action),
                lost: e.flags & sys::LXT_FLAG_LOST != 0,
                full: e.report & sys::LXT_KEY_REPORT_FULL != 0,
            },
            sys::LXT_EVENT_MOUSE => Event::Mouse {
                x: e.x,
                y: e.y,
                button: MouseButton(e.mouse_button),
                action: MouseAction(e.mouse_action),
                mods,
                touch: e.flags & sys::LXT_FLAG_TOUCH != 0,
            },
            sys::LXT_EVENT_RESIZE => Event::Resize {
                cols: e.x,
                rows: e.y,
            },
            sys::LXT_EVENT_PASTE => Event::Paste(text()),
            sys::LXT_EVENT_FOCUS => Event::Focus(e.flags & sys::LXT_FLAG_FOCUSED != 0),
            sys::LXT_EVENT_KEY_REPORT => Event::KeyReport {
                report: KeyReport(e.report),
                source: KeySource(e.source),
            },
            sys::LXT_EVENT_MOUSE_LEAVE => Event::MouseLeave,
            sys::LXT_EVENT_GUARD_LOST => Event::GuardLost(text()),
            sys::LXT_EVENT_COLORS => Event::Colors,
            sys::LXT_EVENT_ERROR => Event::Error(text()),
            _ => Event::Closed,
        }
    }
}

/// A call that failed: its lxt.h result and, where the library gave one, why
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Error {
    pub code: i32,
    pub message: String,
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match (self.code, self.message.is_empty()) {
            (_, false) => f.write_str(&self.message),
            (sys::LXT_EINVAL, _) => f.write_str("lxt: invalid argument"),
            (sys::LXT_EFORK, _) => {
                f.write_str("lxt: called in a child forked after the library loaded")
            }
            (code, _) => write!(f, "lxt: error {code}"),
        }
    }
}

impl std::error::Error for Error {}

pub type Result<T> = std::result::Result<T, Error>;

fn invalid(message: &str) -> Error {
    Error {
        code: sys::LXT_EINVAL,
        message: message.into(),
    }
}

fn length(text: &str) -> Result<c_int> {
    c_int::try_from(text.len()).map_err(|_| invalid("lxt: the text is too long"))
}

type Hook = Box<dyn FnMut(i32, i32) + Send>;

/// The terminal: made with `new`, entered with `init`, restored by `fini` or as it
/// is dropped. Any thread may call it; one polls at a time.
pub struct Terminal {
    t: NonNull<sys::lxt_terminal>,
    polling: AtomicBool,
    hook: Mutex<Option<Box<Hook>>>,
}

// The library guards each handle itself; poll's guard keeps its one poller
unsafe impl Send for Terminal {}
unsafe impl Sync for Terminal {}

const BATCH: usize = 32;

impl Terminal {
    /// A Terminal in `mode`, or the mode the environment says (NO_COLOR honored)
    pub fn new(mode: Option<ColorMode>) -> Result<Terminal> {
        let abi = unsafe { sys::lxt_abi() };
        if abi >> 16 != sys::LXT_ABI_MAJOR {
            return Err(invalid(&format!(
                "lxt: the library's ABI is {}, these bindings' {}",
                abi >> 16,
                sys::LXT_ABI_MAJOR
            )));
        }
        let mode = mode.map_or(-1, |m| c_int::from(m.0));
        let t = NonNull::new(unsafe { sys::lxt_new(mode) })
            .ok_or_else(|| invalid("lxt: no such color mode"))?;
        Ok(Terminal {
            t,
            polling: AtomicBool::new(false),
            hook: Mutex::new(None),
        })
    }

    fn raw(&self) -> *mut sys::lxt_terminal {
        self.t.as_ptr()
    }

    fn check(&self, rc: c_int) -> Result<()> {
        if rc >= 0 {
            return Ok(());
        }
        let message = if rc == sys::LXT_EFAIL {
            unsafe { CStr::from_ptr(sys::lxt_error(self.raw())) }
                .to_string_lossy()
                .into_owned()
        } else {
            String::new()
        };
        Err(Error { code: rc, message })
    }

    /// Enters raw mode and the alternate screen, and starts reading input
    pub fn init(&self) -> Result<()> {
        self.check(unsafe { sys::lxt_init(self.raw()) })
    }

    /// Restores the terminal; a poll waiting returns `Event::Closed`, as every later
    /// one does
    pub fn fini(&self) -> Result<()> {
        self.check(unsafe { sys::lxt_fini(self.raw()) })
    }

    /// The grid, columns and rows
    pub fn size(&self) -> Result<(i32, i32)> {
        let (mut cols, mut rows) = (0, 0);
        self.check(unsafe { sys::lxt_size(self.raw(), &mut cols, &mut rows) })?;
        Ok((cols, rows))
    }

    pub fn color_mode(&self) -> Result<ColorMode> {
        let rc = unsafe { sys::lxt_color_mode(self.raw()) };
        self.check(rc)?;
        Ok(ColorMode(rc as u8))
    }

    /// Hands over a frame, `cells[y * cols + x]`: never waits on the terminal, and a
    /// frame of another size than the terminal's is dropped
    pub fn flush(&self, cells: &[Cell], cols: usize, rows: usize) -> Result<()> {
        self.flush_extras(cells, &[], cols, rows)
    }

    /// `flush` with `extras[y * cols + x]` beside each cell, or none of them: after a
    /// frame with none no underline has a color of its own and no cell a link
    pub fn flush_extras(
        &self,
        cells: &[Cell],
        extras: &[Extra],
        cols: usize,
        rows: usize,
    ) -> Result<()> {
        let n = cols
            .checked_mul(rows)
            .ok_or_else(|| invalid("lxt: the frame is too large"))?;
        if n > cells.len() || !extras.is_empty() && n > extras.len() {
            return Err(invalid("lxt: fewer cells or extras than the frame holds"));
        }
        let (c, r) = (c_int::try_from(cols), c_int::try_from(rows));
        let (Ok(c), Ok(r)) = (c, r) else {
            return Err(invalid("lxt: the frame is too large"));
        };
        let cells = cells.as_ptr().cast();
        self.check(if extras.is_empty() {
            unsafe { sys::lxt_flush(self.raw(), cells, c, r) }
        } else {
            unsafe { sys::lxt_flush_extras(self.raw(), cells, extras.as_ptr().cast(), c, r) }
        })
    }

    /// Has a cell whose `rune` is `n` draw `runes`, one grapheme cluster, none for "",
    /// and returns whether `n` names one now. The next frame draws anew each cell on
    /// the screen that holds `n`
    pub fn set_cluster(&self, n: u32, runes: &str) -> bool {
        length(runes).is_ok_and(|len| {
            let runes = runes.as_ptr().cast();
            unsafe { sys::lxt_set_cluster(self.raw(), n, runes, len) > 0 }
        })
    }

    /// Has an `Extra` whose `link` is `n`, any but 0, lead to `uri` as `set_cluster`
    /// names a cluster: none past 2048 bytes, and the 4096 named last are held
    pub fn set_link(&self, n: u32, uri: &str) -> bool {
        length(uri).is_ok_and(|len| {
            let uri = uri.as_ptr().cast();
            unsafe { sys::lxt_set_link(self.raw(), n, uri, len) > 0 }
        })
    }

    /// The next frame clears the screen and draws every cell
    pub fn sync(&self) -> Result<()> {
        self.check(unsafe { sys::lxt_sync(self.raw()) })
    }

    /// Fills the screen with `rgb`, 0xRRGGBB
    pub fn clear(&self, rgb: u32) -> Result<()> {
        self.check(unsafe { sys::lxt_clear(self.raw(), rgb) })
    }

    /// Shows or hides the cursor. Its calls hold from frame to frame: a shown
    /// cursor's frame ends at it, so place it ahead of `flush`
    pub fn show_cursor(&self, visible: bool) -> Result<()> {
        self.check(unsafe { sys::lxt_show_cursor(self.raw(), visible.into()) })
    }

    pub fn move_cursor(&self, x: i32, y: i32) -> Result<()> {
        self.check(unsafe { sys::lxt_move_cursor(self.raw(), x, y) })
    }

    /// Has the cursor drawn in `shape`; `fini` gives the terminal its own back
    pub fn set_cursor_shape(&self, shape: CursorShape) -> Result<()> {
        self.check(unsafe { sys::lxt_set_cursor_shape(self.raw(), shape.0.into()) })
    }

    /// Has the cursor in `rgb`, 0xRRGGBB, or for `None` in the terminal's own color, which
    /// `fini` gives back. At any rate of calls the last goes with the next frame, or on its
    /// own up to 60 times a second
    pub fn set_cursor_color(&self, rgb: Option<u32>) -> Result<()> {
        let on = rgb.is_some().into();
        self.check(unsafe { sys::lxt_set_cursor_color(self.raw(), rgb.unwrap_or(0), on) })
    }

    /// Asks the terminal for colors of its own: an `Event::Colors` follows once it has
    /// answered for those it has, or two seconds on where it never does, and again as it
    /// tells of a change and one is another
    pub fn ask_colors(&self, which: &[TermColor]) -> Result<()> {
        let which: Vec<c_int> = which.iter().map(|c| c.0.into()).collect();
        let n = which.len().try_into().unwrap_or(-1);
        self.check(unsafe { sys::lxt_ask_colors(self.raw(), which.as_ptr(), n) })
    }

    /// One of the terminal's own colors as it last answered, 0xRRGGBB, `None` where it has not
    pub fn color(&self, which: TermColor) -> Option<u32> {
        let mut rgb = 0;
        let known = unsafe { sys::lxt_color(self.raw(), which.0.into(), &mut rgb) } > 0;
        known.then_some(rgb)
    }

    /// Names the terminal's window, less control characters and cut at 1024 bytes;
    /// `fini` gives a terminal that keeps titles back the one it had
    pub fn set_title(&self, title: &str) -> Result<()> {
        let n = length(title)?;
        self.check(unsafe { sys::lxt_set_title(self.raw(), title.as_ptr().cast(), n) })
    }

    /// Hands `text` to `sel` by OSC 52 and returns whether it went: none does past
    /// 512 KiB, before `init` or after `fini`. That is no word of its arrival: a
    /// terminal may be set to refuse it, and none says
    pub fn copy(&self, sel: Selection, text: &str) -> bool {
        length(text).is_ok_and(|n| {
            let text = text.as_ptr().cast();
            unsafe { sys::lxt_copy(self.raw(), sel.0.into(), text, n) > 0 }
        })
    }

    pub fn bell(&self) -> Result<()> {
        self.check(unsafe { sys::lxt_bell(self.raw()) })
    }

    /// How long the write in flight has waited on the terminal
    pub fn blocked(&self) -> Duration {
        Duration::from_nanos(unsafe { sys::lxt_blocked_ns(self.raw()) }.max(0) as u64)
    }

    /// Appends the events waiting to `out` and returns how many: waits up to
    /// `timeout` for the first, forever with none; 0 after a timeout or `wake`.
    /// A poll while another runs fails at once.
    pub fn poll(&self, out: &mut Vec<Event>, timeout: Option<Duration>) -> Result<usize> {
        if self.polling.swap(true, Ordering::Acquire) {
            return Err(invalid("lxt: another poll is running"));
        }
        let ns = timeout.map_or(-1, |d| i64::try_from(d.as_nanos()).unwrap_or(i64::MAX));
        let mut raw: [sys::lxt_event; BATCH] = unsafe { std::mem::zeroed() };
        let rc = unsafe { sys::lxt_poll(self.raw(), raw.as_mut_ptr(), BATCH as c_int, ns) };
        let result = self.check(rc).map(|()| {
            out.extend(raw[..rc as usize].iter().map(Event::from));
            rc as usize
        });
        self.polling.store(false, Ordering::Release);
        result
    }

    /// Has the poll waiting return 0, or the next one if none waits
    pub fn wake(&self) -> Result<()> {
        self.check(unsafe { sys::lxt_wake(self.raw()) })
    }

    /// A descriptor readable while events wait, owned by the Terminal: for epoll,
    /// kqueue or an async runtime's watch
    #[cfg(unix)]
    pub fn ready(&self) -> Result<std::os::fd::RawFd> {
        let fd = unsafe { sys::lxt_ready(self.raw()) };
        self.check(fd.min(0) as c_int)?;
        Ok(fd as std::os::fd::RawFd)
    }

    /// A manual-reset event set while events wait, owned by the Terminal
    #[cfg(windows)]
    pub fn ready(&self) -> Result<std::os::windows::io::RawHandle> {
        let h = unsafe { sys::lxt_ready(self.raw()) };
        self.check(h.min(0) as c_int)?;
        Ok(h as std::os::windows::io::RawHandle)
    }

    /// Calls `f(cols, rows)` on a thread of the library's as the size changes: in
    /// place of a SIGWINCH handler, which the library takes while initialized.
    /// `f` must not poll, nor set the hook or finish this Terminal.
    pub fn on_resize(&self, f: impl FnMut(i32, i32) + Send + 'static) -> Result<()> {
        let mut hook = self.hook.lock().unwrap_or_else(|e| e.into_inner());
        let mut next: Box<Hook> = Box::new(Box::new(f));
        let ctx = (&mut *next as *mut Hook).cast::<c_void>();
        self.check(unsafe { sys::lxt_on_resize(self.raw(), Some(resized), ctx) })?;
        *hook = Some(next); // the old one is no longer called once lxt_on_resize returned
        Ok(())
    }

    /// Removes the resize hook
    pub fn clear_resize(&self) -> Result<()> {
        let mut hook = self.hook.lock().unwrap_or_else(|e| e.into_inner());
        self.check(unsafe { sys::lxt_on_resize(self.raw(), None, std::ptr::null_mut()) })?;
        *hook = None;
        Ok(())
    }

    pub fn set_mouse(&self, mode: MouseMode) -> Result<()> {
        self.check(unsafe { sys::lxt_set_mouse(self.raw(), mode.0.into()) })
    }

    pub fn set_paste(&self, on: bool) -> Result<()> {
        self.check(unsafe { sys::lxt_set_paste(self.raw(), on.into()) })
    }

    pub fn set_focus(&self, on: bool) -> Result<()> {
        self.check(unsafe { sys::lxt_set_focus(self.raw(), on.into()) })
    }

    /// On, as it is until turned off, SIGTERM and SIGHUP each arrive as an
    /// `Event::Closed` to end by; off, before `init` or after, they are the
    /// program's own to take
    pub fn set_signals(&self, on: bool) -> Result<()> {
        self.check(unsafe { sys::lxt_set_signals(self.raw(), on.into()) })
    }

    /// Asks for keys at `report` from the first source in `allow` the terminal
    /// has; an `Event::KeyReport` answers
    pub fn set_key_report(&self, report: KeyReport, allow: KeySource) -> Result<()> {
        self.check(unsafe { sys::lxt_set_key_report(self.raw(), report.0.into(), allow.0.into()) })
    }

    /// Gives the screen back as Ctrl+Z does, until the shell continues the process
    pub fn suspend(&self) -> Result<()> {
        self.check(unsafe { sys::lxt_suspend(self.raw()) })
    }

    /// Has a second process give the terminal back when the program dies by any means:
    /// a release's `lxt-guard`, at `path`, an absolute one. Before `init` or after, on
    /// Linux and FreeBSD; one that ends first is an `Event::GuardLost`
    pub fn guard(&self, path: impl AsRef<Path>) -> Result<()> {
        let path = path
            .as_ref()
            .to_str()
            .and_then(|p| CString::new(p).ok())
            .ok_or_else(|| invalid("lxt: the guard's path is no text"))?;
        self.check(unsafe { sys::lxt_guard(self.raw(), path.as_ptr()) })
    }
}

impl Drop for Terminal {
    fn drop(&mut self) {
        unsafe { sys::lxt_free(self.raw()) } // no hook runs past this; the field drops after
    }
}

// resized is the C hook; a panic in the closure aborts, never unwinding into C
unsafe extern "C" fn resized(ctx: *mut c_void, cols: c_int, rows: c_int) {
    let hook = unsafe { &mut *ctx.cast::<Hook>() };
    if std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| hook(cols, rows))).is_err() {
        std::process::abort();
    }
}

/// Restores the controlling terminal from a crash path, where `fini` cannot run
pub fn emergency_reset() {
    unsafe { sys::lxt_emergency_reset() }
}
