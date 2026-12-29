//! liblxt's calls, types and constants as lxt.h declares them: the C ABI of the Go
//! module github.com/lixenwraith/terminal. Its README states the contract these
//! bindings inherit; `lxt` is the safe API over them.
#![cfg_attr(not(test), no_std)]
#![allow(non_camel_case_types)]

use core::ffi::{c_char, c_int, c_void};
use core::marker::{PhantomData, PhantomPinned};

pub const LXT_ABI_MAJOR: u32 = 1;
pub const LXT_ABI_MINOR: u32 = 7;

pub const LXT_OK: c_int = 0;
pub const LXT_EFAIL: c_int = -1;
pub const LXT_EINVAL: c_int = -2;
pub const LXT_EFORK: c_int = -3;

pub const LXT_FLAG_LOST: u8 = 1;
pub const LXT_FLAG_FOCUSED: u8 = 2;
pub const LXT_FLAG_TOUCH: u8 = 4;

pub const LXT_KEEP_BG: u32 = 0x10000;

pub const LXT_CLUSTER_FIRST: u32 = 0x110000;
pub const LXT_CLUSTER_MOST: u32 = 0x10000;

pub const LXT_UNDER_TEXT: u8 = 0;
pub const LXT_UNDER_RGB: u8 = 1;
pub const LXT_UNDER_INDEX: u8 = 2;

include!("consts.rs");

/// A Terminal, opaque: only ever behind a pointer from `lxt_new`
#[repr(C)]
pub struct lxt_terminal {
    _private: [u8; 0],
    _marker: PhantomData<(*mut u8, PhantomPinned)>,
}

#[repr(C)]
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct lxt_cell {
    pub rune: u32,
    pub fg: [u8; 3],
    pub bg: [u8; 3],
    pub attrs: u16,
}

#[repr(C)]
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Hash)]
pub struct lxt_extra {
    pub link: u32,
    pub under: [u8; 3],
    pub kind: u8,
}

#[repr(C)]
#[derive(Clone, Copy, Debug)]
pub struct lxt_event {
    pub type_: u8,
    pub mods: u8,
    pub action: u8,
    pub flags: u8,
    pub key: u16,
    pub mouse_button: u8,
    pub mouse_action: u8,
    pub rune: i32,
    pub shifted: i32,
    pub base: i32,
    pub x: i32,
    pub y: i32,
    pub report: u8,
    pub source: u8,
    pub reserved: u16,
    pub text_len: u32,
    pub text: *const c_char,
}

#[repr(C)]
#[derive(Clone, Copy, Debug)]
pub struct lxt_region {
    pub cells: *mut lxt_cell,
    pub cols: i32,
    pub rows: i32,
    pub x: i32,
    pub y: i32,
    pub w: i32,
    pub h: i32,
}

pub type lxt_resize_fn = Option<unsafe extern "C" fn(ctx: *mut c_void, cols: c_int, rows: c_int)>;

extern "C" {
    pub fn lxt_abi() -> u32;
    pub fn lxt_new(color_mode: c_int) -> *mut lxt_terminal;
    pub fn lxt_init(t: *mut lxt_terminal) -> c_int;
    pub fn lxt_fini(t: *mut lxt_terminal) -> c_int;
    pub fn lxt_free(t: *mut lxt_terminal);
    pub fn lxt_error(t: *mut lxt_terminal) -> *const c_char;
    pub fn lxt_size(t: *mut lxt_terminal, cols: *mut c_int, rows: *mut c_int) -> c_int;
    pub fn lxt_color_mode(t: *mut lxt_terminal) -> c_int;
    pub fn lxt_flush(
        t: *mut lxt_terminal,
        cells: *const lxt_cell,
        cols: c_int,
        rows: c_int,
    ) -> c_int;
    pub fn lxt_flush_extras(
        t: *mut lxt_terminal,
        cells: *const lxt_cell,
        extras: *const lxt_extra,
        cols: c_int,
        rows: c_int,
    ) -> c_int;
    pub fn lxt_set_cluster(t: *mut lxt_terminal, n: u32, runes: *const c_char, len: c_int)
        -> c_int;
    pub fn lxt_set_link(t: *mut lxt_terminal, n: u32, uri: *const c_char, len: c_int) -> c_int;
    pub fn lxt_sync(t: *mut lxt_terminal) -> c_int;
    pub fn lxt_clear(t: *mut lxt_terminal, rgb: u32) -> c_int;
    pub fn lxt_show_cursor(t: *mut lxt_terminal, visible: c_int) -> c_int;
    pub fn lxt_move_cursor(t: *mut lxt_terminal, x: c_int, y: c_int) -> c_int;
    pub fn lxt_set_cursor_shape(t: *mut lxt_terminal, shape: c_int) -> c_int;
    pub fn lxt_set_cursor_color(t: *mut lxt_terminal, rgb: u32, on: c_int) -> c_int;
    pub fn lxt_ask_colors(t: *mut lxt_terminal, which: *const c_int, n: c_int) -> c_int;
    pub fn lxt_color(t: *mut lxt_terminal, which: c_int, rgb: *mut u32) -> c_int;
    pub fn lxt_set_title(t: *mut lxt_terminal, title: *const c_char, len: c_int) -> c_int;
    pub fn lxt_copy(
        t: *mut lxt_terminal,
        selection: c_int,
        text: *const c_char,
        len: c_int,
    ) -> c_int;
    pub fn lxt_bell(t: *mut lxt_terminal) -> c_int;
    pub fn lxt_blocked_ns(t: *mut lxt_terminal) -> i64;
    pub fn lxt_poll(
        t: *mut lxt_terminal,
        out: *mut lxt_event,
        cap: c_int,
        timeout_ns: i64,
    ) -> c_int;
    pub fn lxt_wake(t: *mut lxt_terminal) -> c_int;
    pub fn lxt_ready(t: *mut lxt_terminal) -> isize;
    pub fn lxt_on_resize(t: *mut lxt_terminal, fn_: lxt_resize_fn, ctx: *mut c_void) -> c_int;
    pub fn lxt_set_mouse(t: *mut lxt_terminal, mode: c_int) -> c_int;
    pub fn lxt_set_paste(t: *mut lxt_terminal, on: c_int) -> c_int;
    pub fn lxt_set_focus(t: *mut lxt_terminal, on: c_int) -> c_int;
    pub fn lxt_set_signals(t: *mut lxt_terminal, on: c_int) -> c_int;
    pub fn lxt_set_key_report(t: *mut lxt_terminal, report: c_int, allow: c_int) -> c_int;
    pub fn lxt_suspend(t: *mut lxt_terminal) -> c_int;
    pub fn lxt_guard(t: *mut lxt_terminal, path: *const c_char) -> c_int;
    pub fn lxt_cell_rune(r: i32) -> i32;
    pub fn lxt_text(
        r: *const lxt_region,
        x: c_int,
        y: c_int,
        s: *const c_char,
        len: c_int,
        fg: u32,
        bg: u32,
        attrs: u32,
    ) -> c_int;
    pub fn lxt_fill(r: *const lxt_region, fg: u32, bg: u32, attrs: u32) -> c_int;
    pub fn lxt_emergency_reset();
}

#[cfg(test)]
mod tests {
    use super::*;
    use core::mem::{align_of, offset_of, size_of};

    // The structs are lxt.h's, field for field, on every target
    #[test]
    fn layouts_are_the_c_ones() {
        assert_eq!((size_of::<lxt_cell>(), align_of::<lxt_cell>()), (12, 4));
        assert_eq!(
            (
                offset_of!(lxt_cell, fg),
                offset_of!(lxt_cell, bg),
                offset_of!(lxt_cell, attrs)
            ),
            (4, 7, 10)
        );
        assert_eq!((size_of::<lxt_extra>(), align_of::<lxt_extra>()), (8, 4));
        assert_eq!(
            (offset_of!(lxt_extra, under), offset_of!(lxt_extra, kind)),
            (4, 7)
        );
        assert_eq!(
            (
                offset_of!(lxt_event, rune),
                offset_of!(lxt_event, base),
                offset_of!(lxt_event, text_len)
            ),
            (8, 16, 32)
        );
        let text = if size_of::<usize>() == 8 { 40 } else { 36 };
        assert_eq!(
            (offset_of!(lxt_event, text), size_of::<lxt_event>()),
            (text, text + size_of::<usize>())
        );
        assert_eq!(unsafe { lxt_abi() }, LXT_ABI_MAJOR << 16 | LXT_ABI_MINOR);
    }
}
