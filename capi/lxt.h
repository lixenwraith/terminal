/* lxt.h: the C ABI of github.com/lixenwraith/terminal, the library liblxt.
 * README.md beside it holds the contract: threads, events, fork and signals. */
#ifndef LXT_H
#define LXT_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* The ABI this header describes; lxt_abi() returns the library's */
#define LXT_ABI_MAJOR 1
#define LXT_ABI_MINOR 7

#if defined(_WIN32) && defined(LXT_BUILD)
#define LXT_API __declspec(dllexport)
#else
#define LXT_API
#endif

/* What a call returns past zero or a count */
#define LXT_OK 0
#define LXT_EFAIL (-1)  /* the call failed: lxt_error says why */
#define LXT_EINVAL (-2) /* an argument is invalid, the handle among them */
#define LXT_EFORK (-3)  /* called in a child forked after the library loaded */

/* A Terminal: the tty, its screen and its input */
typedef struct lxt_terminal lxt_terminal;

/* One glyph in one column, or under LXT_ATTR_WIDE a wide rune or a cluster in this
 * one and the next, an LXT_ATTR_SPACER with no rune; 12 bytes as Go's terminal.Cell.
 * attrs is LXT_ATTR_* bits, and with LXT_ATTR_FG256 or LXT_ATTR_BG256 fg[0] or bg[0]
 * is a palette index */
typedef struct lxt_cell {
	uint32_t rune;
	uint8_t fg[3];
	uint8_t bg[3];
	uint16_t attrs;
} lxt_cell;

/* A cell's rune from LXT_CLUSTER_FIRST on is a cluster's number, one of
 * LXT_CLUSTER_MOST that lxt_set_cluster names */
#define LXT_CLUSTER_FIRST 0x110000
#define LXT_CLUSTER_MOST 0x10000

/* What a cell holds past its 12 bytes, in the plane lxt_flush_extras takes: the link
 * it is part of, a number lxt_set_link names or 0, and its underline's color as kind
 * reads it; 8 bytes as Go's terminal.Extra */
typedef struct lxt_extra {
	uint32_t link;
	uint8_t under[3];
	uint8_t kind;
} lxt_extra;

/* An extra's kind: the text's color, under as RGB, or under[0] a palette index */
#define LXT_UNDER_TEXT 0
#define LXT_UNDER_RGB 1
#define LXT_UNDER_INDEX 2

/* An event from lxt_poll; which fields hold what follows its type. A key in full
 * (LXT_KEY_REPORT_FULL in report) is named apart from what it types: rune is its
 * character unshifted, 0 for text no key types, text what it types, and mods
 * every modifier held; shifted and base are 0 where the source cannot say. */
typedef struct lxt_event {
	uint8_t type;         /* LXT_EVENT_* */
	uint8_t mods;         /* LXT_MOD_* bits of a key or mouse event */
	uint8_t action;       /* LXT_KEY_PRESS, LXT_KEY_REPEAT or LXT_KEY_RELEASE */
	uint8_t flags;        /* LXT_FLAG_* bits */
	uint16_t key;         /* LXT_KEY_*; LXT_KEY_RUNE with rune set for text */
	uint8_t mouse_button; /* LXT_MOUSE_BTN_* */
	uint8_t mouse_action; /* LXT_MOUSE_ACTION_* */
	int32_t rune;
	int32_t shifted;      /* a key in full's character with Shift, while Shift is held */
	int32_t base;         /* a key in full's key in the base layout (US) where not rune */
	int32_t x;            /* a mouse event's column, a resize's columns */
	int32_t y;            /* a mouse event's row, a resize's rows */
	uint8_t report;       /* a key report's LXT_KEY_REPORT_* bits; LXT_KEY_REPORT_FULL on a key in full */
	uint8_t source;       /* a key report's LXT_KEY_SOURCE_* */
	uint16_t reserved;
	uint32_t text_len;    /* a paste's, an error's or a key in full's text, in bytes */
	const char *text;     /* NUL after text_len; valid until the next lxt_poll */
} lxt_event;

#define LXT_FLAG_LOST 1    /* a release made for a hold whose own cannot arrive */
#define LXT_FLAG_FOCUSED 2 /* a focus event: the screen has focus now */
#define LXT_FLAG_TOUCH 4   /* a mouse event from a touch */

/* The w by h cells at (x, y) of a frame, cells[row*cols + col] of cols by rows:
 * what lxt_text and lxt_fill draw in, cut to the frame */
typedef struct lxt_region {
	lxt_cell *cells;
	int32_t cols, rows;
	int32_t x, y, w, h;
} lxt_region;

/* In a drawing call's attrs, past a cell's bits: the cells keep their background */
#define LXT_KEEP_BG 0x10000

/* Called on a thread of the library's as the screen's size changes */
typedef void (*lxt_resize_fn)(void *ctx, int cols, int rows);

/* BEGIN GENERATED: go test -run TestGeneratedFiles -update; do not edit */

/* EventType */
#define LXT_EVENT_KEY 0
#define LXT_EVENT_RESIZE 1
#define LXT_EVENT_PASTE 2
#define LXT_EVENT_MOUSE 3
#define LXT_EVENT_ERROR 4
#define LXT_EVENT_CLOSED 5
#define LXT_EVENT_FOCUS 6
#define LXT_EVENT_KEY_REPORT 7
#define LXT_EVENT_MOUSE_LEAVE 8
#define LXT_EVENT_GUARD_LOST 9
#define LXT_EVENT_COLORS 10

/* Key */
#define LXT_KEY_NONE 0
#define LXT_KEY_RUNE 1
#define LXT_KEY_ESCAPE 2
#define LXT_KEY_ENTER 3
#define LXT_KEY_TAB 4
#define LXT_KEY_BACKTAB 5
#define LXT_KEY_BACKSPACE 6
#define LXT_KEY_DELETE 7
#define LXT_KEY_UP 8
#define LXT_KEY_DOWN 9
#define LXT_KEY_LEFT 10
#define LXT_KEY_RIGHT 11
#define LXT_KEY_HOME 12
#define LXT_KEY_END 13
#define LXT_KEY_PAGE_UP 14
#define LXT_KEY_PAGE_DOWN 15
#define LXT_KEY_INSERT 16
#define LXT_KEY_F1 17
#define LXT_KEY_F2 18
#define LXT_KEY_F3 19
#define LXT_KEY_F4 20
#define LXT_KEY_F5 21
#define LXT_KEY_F6 22
#define LXT_KEY_F7 23
#define LXT_KEY_F8 24
#define LXT_KEY_F9 25
#define LXT_KEY_F10 26
#define LXT_KEY_F11 27
#define LXT_KEY_F12 28
#define LXT_KEY_CTRL_A 29
#define LXT_KEY_CTRL_B 30
#define LXT_KEY_CTRL_C 31
#define LXT_KEY_CTRL_D 32
#define LXT_KEY_CTRL_E 33
#define LXT_KEY_CTRL_F 34
#define LXT_KEY_CTRL_G 35
#define LXT_KEY_CTRL_H 36
#define LXT_KEY_CTRL_I 37
#define LXT_KEY_CTRL_J 38
#define LXT_KEY_CTRL_K 39
#define LXT_KEY_CTRL_L 40
#define LXT_KEY_CTRL_M 41
#define LXT_KEY_CTRL_N 42
#define LXT_KEY_CTRL_O 43
#define LXT_KEY_CTRL_P 44
#define LXT_KEY_CTRL_Q 45
#define LXT_KEY_CTRL_R 46
#define LXT_KEY_CTRL_S 47
#define LXT_KEY_CTRL_T 48
#define LXT_KEY_CTRL_U 49
#define LXT_KEY_CTRL_V 50
#define LXT_KEY_CTRL_W 51
#define LXT_KEY_CTRL_X 52
#define LXT_KEY_CTRL_Y 53
#define LXT_KEY_CTRL_Z 54
#define LXT_KEY_CTRL_SPACE 55
#define LXT_KEY_CTRL_BACKSLASH 56
#define LXT_KEY_CTRL_BRACKET_LEFT 57
#define LXT_KEY_CTRL_BRACKET_RIGHT 58
#define LXT_KEY_CTRL_CARET 59
#define LXT_KEY_CTRL_UNDERSCORE 60
#define LXT_KEY_CAPS_LOCK 61
#define LXT_KEY_SCROLL_LOCK 62
#define LXT_KEY_NUM_LOCK 63
#define LXT_KEY_PRINT_SCREEN 64
#define LXT_KEY_PAUSE 65
#define LXT_KEY_MENU 66
#define LXT_KEY_F13 67
#define LXT_KEY_F14 68
#define LXT_KEY_F15 69
#define LXT_KEY_F16 70
#define LXT_KEY_F17 71
#define LXT_KEY_F18 72
#define LXT_KEY_F19 73
#define LXT_KEY_F20 74
#define LXT_KEY_F21 75
#define LXT_KEY_F22 76
#define LXT_KEY_F23 77
#define LXT_KEY_F24 78
#define LXT_KEY_F25 79
#define LXT_KEY_F26 80
#define LXT_KEY_F27 81
#define LXT_KEY_F28 82
#define LXT_KEY_F29 83
#define LXT_KEY_F30 84
#define LXT_KEY_F31 85
#define LXT_KEY_F32 86
#define LXT_KEY_F33 87
#define LXT_KEY_F34 88
#define LXT_KEY_F35 89
#define LXT_KEY_KP0 90
#define LXT_KEY_KP1 91
#define LXT_KEY_KP2 92
#define LXT_KEY_KP3 93
#define LXT_KEY_KP4 94
#define LXT_KEY_KP5 95
#define LXT_KEY_KP6 96
#define LXT_KEY_KP7 97
#define LXT_KEY_KP8 98
#define LXT_KEY_KP9 99
#define LXT_KEY_KP_DECIMAL 100
#define LXT_KEY_KP_DIVIDE 101
#define LXT_KEY_KP_MULTIPLY 102
#define LXT_KEY_KP_SUBTRACT 103
#define LXT_KEY_KP_ADD 104
#define LXT_KEY_KP_ENTER 105
#define LXT_KEY_KP_EQUAL 106
#define LXT_KEY_KP_SEPARATOR 107
#define LXT_KEY_KP_LEFT 108
#define LXT_KEY_KP_RIGHT 109
#define LXT_KEY_KP_UP 110
#define LXT_KEY_KP_DOWN 111
#define LXT_KEY_KP_PAGE_UP 112
#define LXT_KEY_KP_PAGE_DOWN 113
#define LXT_KEY_KP_HOME 114
#define LXT_KEY_KP_END 115
#define LXT_KEY_KP_INSERT 116
#define LXT_KEY_KP_DELETE 117
#define LXT_KEY_KP_BEGIN 118
#define LXT_KEY_MEDIA_PLAY 119
#define LXT_KEY_MEDIA_PAUSE 120
#define LXT_KEY_MEDIA_PLAY_PAUSE 121
#define LXT_KEY_MEDIA_REVERSE 122
#define LXT_KEY_MEDIA_STOP 123
#define LXT_KEY_MEDIA_FAST_FORWARD 124
#define LXT_KEY_MEDIA_REWIND 125
#define LXT_KEY_MEDIA_TRACK_NEXT 126
#define LXT_KEY_MEDIA_TRACK_PREVIOUS 127
#define LXT_KEY_MEDIA_RECORD 128
#define LXT_KEY_VOLUME_DOWN 129
#define LXT_KEY_VOLUME_UP 130
#define LXT_KEY_VOLUME_MUTE 131
#define LXT_KEY_LEFT_SHIFT 132
#define LXT_KEY_LEFT_CTRL 133
#define LXT_KEY_LEFT_ALT 134
#define LXT_KEY_LEFT_SUPER 135
#define LXT_KEY_LEFT_HYPER 136
#define LXT_KEY_LEFT_META 137
#define LXT_KEY_RIGHT_SHIFT 138
#define LXT_KEY_RIGHT_CTRL 139
#define LXT_KEY_RIGHT_ALT 140
#define LXT_KEY_RIGHT_SUPER 141
#define LXT_KEY_RIGHT_HYPER 142
#define LXT_KEY_RIGHT_META 143
#define LXT_KEY_ISO_LEVEL3_SHIFT 144
#define LXT_KEY_ISO_LEVEL5_SHIFT 145

/* Modifier */
#define LXT_MOD_NONE 0x0
#define LXT_MOD_SHIFT 0x1
#define LXT_MOD_ALT 0x2
#define LXT_MOD_CTRL 0x4
#define LXT_MOD_SUPER 0x8
#define LXT_MOD_HYPER 0x10
#define LXT_MOD_META 0x20
#define LXT_MOD_CAPS_LOCK 0x40
#define LXT_MOD_NUM_LOCK 0x80

/* KeyAction */
#define LXT_KEY_PRESS 0
#define LXT_KEY_REPEAT 1
#define LXT_KEY_RELEASE 2

/* KeyReport */
#define LXT_KEY_REPORT_PRESSES 0x0
#define LXT_KEY_REPORT_RELEASES 0x1
#define LXT_KEY_REPORT_FULL 0x2

/* KeySource */
#define LXT_KEY_SOURCE_CONSOLE 0x1
#define LXT_KEY_SOURCE_PROTOCOL 0x2
#define LXT_KEY_SOURCE_HOST 0x4

/* MouseButton */
#define LXT_MOUSE_BTN_NONE 0
#define LXT_MOUSE_BTN_LEFT 1
#define LXT_MOUSE_BTN_MIDDLE 2
#define LXT_MOUSE_BTN_RIGHT 3
#define LXT_MOUSE_BTN_WHEEL_UP 4
#define LXT_MOUSE_BTN_WHEEL_DOWN 5
#define LXT_MOUSE_BTN_BACK 6
#define LXT_MOUSE_BTN_FORWARD 7
#define LXT_MOUSE_BTN_WHEEL_LEFT 8
#define LXT_MOUSE_BTN_WHEEL_RIGHT 9

/* MouseAction */
#define LXT_MOUSE_ACTION_NONE 0
#define LXT_MOUSE_ACTION_PRESS 1
#define LXT_MOUSE_ACTION_RELEASE 2
#define LXT_MOUSE_ACTION_MOVE 3
#define LXT_MOUSE_ACTION_DRAG 4

/* MouseMode */
#define LXT_MOUSE_MODE_NONE 0x0
#define LXT_MOUSE_MODE_CLICK 0x1
#define LXT_MOUSE_MODE_DRAG 0x2
#define LXT_MOUSE_MODE_MOTION 0x4

/* ColorMode */
#define LXT_COLOR_MODE256 0
#define LXT_COLOR_MODE_TRUE_COLOR 1
#define LXT_COLOR_MODE16 2
#define LXT_COLOR_MODE_NONE 3

/* TermColor */
#define LXT_COLOR_FOREGROUND 256
#define LXT_COLOR_BACKGROUND 257

/* CursorShape */
#define LXT_CURSOR_DEFAULT 0
#define LXT_CURSOR_BLOCK_BLINK 1
#define LXT_CURSOR_BLOCK 2
#define LXT_CURSOR_UNDERLINE_BLINK 3
#define LXT_CURSOR_UNDERLINE 4
#define LXT_CURSOR_BAR_BLINK 5
#define LXT_CURSOR_BAR 6
#define LXT_CURSOR_HOLLOW_BLINK 7
#define LXT_CURSOR_HOLLOW 8

/* Selection */
#define LXT_SELECTION_CLIPBOARD 0
#define LXT_SELECTION_PRIMARY 1

/* Attr */
#define LXT_ATTR_NONE 0x0
#define LXT_ATTR_BOLD 0x1
#define LXT_ATTR_DIM 0x2
#define LXT_ATTR_ITALIC 0x4
#define LXT_ATTR_UNDERLINE 0x8
#define LXT_ATTR_BLINK 0x10
#define LXT_ATTR_REVERSE 0x20
#define LXT_ATTR_FG256 0x40
#define LXT_ATTR_BG256 0x80
#define LXT_ATTR_FG_DEFAULT 0x100
#define LXT_ATTR_FG_COLOR 0x140
#define LXT_ATTR_BG_DEFAULT 0x200
#define LXT_ATTR_BG_COLOR 0x280
#define LXT_ATTR_STRIKETHROUGH 0x400
#define LXT_ATTR_UNDERLINE_DOUBLE 0x808
#define LXT_ATTR_UNDERLINE_CURLY 0x1008
#define LXT_ATTR_UNDERLINE_SHAPE 0x1800
#define LXT_ATTR_UNDERLINE_DOTTED 0x1808
#define LXT_ATTR_STYLE 0x1C3F
#define LXT_ATTR_WIDE 0x2000
#define LXT_ATTR_SPACER 0x4000
/* END GENERATED */

#if defined(__cplusplus)
static_assert(sizeof(lxt_cell) == 12, "lxt_cell is 12 bytes");
static_assert(sizeof(lxt_extra) == 8, "lxt_extra is 8 bytes");
#elif defined(__STDC_VERSION__) && __STDC_VERSION__ >= 201112L
_Static_assert(sizeof(lxt_cell) == 12, "lxt_cell is 12 bytes");
_Static_assert(sizeof(lxt_extra) == 8, "lxt_extra is 8 bytes");
#endif

/* The library's ABI, major << 16 | minor: a major that differs is no match */
LXT_API uint32_t lxt_abi(void);

/* A Terminal in color_mode, an LXT_COLOR_MODE_* or -1 to detect one (NO_COLOR
 * honored); NULL for a mode out of range or in a forked child */
LXT_API lxt_terminal *lxt_new(int color_mode);

/* Init enters raw mode and the alternate screen and starts reading input */
LXT_API int lxt_init(lxt_terminal *t);

/* Fini restores the terminal; a poll waiting returns LXT_EVENT_CLOSED, and so does
 * every later one */
LXT_API int lxt_fini(lxt_terminal *t);

/* Free finishes t if it was not and releases it; no call on t may follow */
LXT_API void lxt_free(lxt_terminal *t);

/* The reason of the last call on t that returned LXT_EFAIL, "" for none */
LXT_API const char *lxt_error(lxt_terminal *t);

LXT_API int lxt_size(lxt_terminal *t, int *cols, int *rows);

/* An LXT_COLOR_MODE_*, or an error */
LXT_API int lxt_color_mode(lxt_terminal *t);

/* Flush hands over a frame, cells[y*cols + x]: it never waits on the terminal, and
 * the cells are the caller's again once it returns. A frame of another size than
 * the terminal's is dropped. */
LXT_API int lxt_flush(lxt_terminal *t, const lxt_cell *cells, int cols, int rows);

/* Flush with extras[y*cols + x] beside each cell, or NULL for a frame with none, which
 * lxt_flush is: after it no underline has a color of its own and no cell a link */
LXT_API int lxt_flush_extras(lxt_terminal *t, const lxt_cell *cells, const lxt_extra *extras, int cols, int rows);

/* Has a cell whose rune is n draw the len bytes of UTF-8 at runes, one grapheme cluster
 * less what is past 32 runes and its controls, none for a len of 0, and returns 1 where
 * n names one now, else 0. The program numbers its clusters and may name a number again:
 * the next frame draws anew each cell on the screen that holds n. */
LXT_API int lxt_set_cluster(lxt_terminal *t, uint32_t n, const char *runes, int len);

/* Has an extra whose link is n, any but 0, lead to the len bytes at uri as
 * lxt_set_cluster names a cluster: none past 2048 bytes, and the 4096 named last are
 * held. A cell whose link has no name sends none. */
LXT_API int lxt_set_link(lxt_terminal *t, uint32_t n, const char *uri, int len);

/* The next frame clears the screen and draws every cell */
LXT_API int lxt_sync(lxt_terminal *t);

/* Fills the screen with rgb, 0xRRGGBB */
LXT_API int lxt_clear(lxt_terminal *t, uint32_t rgb);

/* The cursor's calls hold from frame to frame: while it is shown a frame ends at it,
 * inside its own update, so place it ahead of lxt_flush. shape is an LXT_CURSOR_*, a
 * hollow one a block to a terminal, and its color rgb, 0xRRGGBB, while on is not 0:
 * called at any rate, the last goes with the next frame, or on its own up to 60 times
 * a second. lxt_fini gives the terminal its own of both back. */
LXT_API int lxt_show_cursor(lxt_terminal *t, int visible);
LXT_API int lxt_move_cursor(lxt_terminal *t, int x, int y);
LXT_API int lxt_set_cursor_shape(lxt_terminal *t, int shape);
LXT_API int lxt_set_cursor_color(lxt_terminal *t, uint32_t rgb, int on);

/* Asks the terminal for the n colors of its own at which: 0 to 255 its palette's, and
 * LXT_COLOR_FOREGROUND and LXT_COLOR_BACKGROUND. An LXT_EVENT_COLORS follows once it has
 * answered for those it has, or two seconds on where it never does, and again as it tells
 * of a change and one is another. Nothing waits for it, and nothing is sent until asked. */
LXT_API int lxt_ask_colors(lxt_terminal *t, const int *which, int n);

/* Gives which of them as the terminal last answered, 0xRRGGBB in rgb, and returns 1, or 0
 * where it is not known */
LXT_API int lxt_color(lxt_terminal *t, int which, uint32_t *rgb);

/* Names the terminal's window by the len bytes of UTF-8 at title, less their control
 * characters and cut at 1024; lxt_fini gives a terminal that keeps titles back the
 * one it had */
LXT_API int lxt_set_title(lxt_terminal *t, const char *title, int len);

/* Hands the len bytes at text to selection, an LXT_SELECTION_*, by OSC 52, and returns
 * 1 where it went or 0 where nothing did, as past 512 KiB, before lxt_init and after
 * lxt_fini. 1 is no word of its arrival: a terminal may refuse it, and none says. */
LXT_API int lxt_copy(lxt_terminal *t, int selection, const char *text, int len);

LXT_API int lxt_bell(lxt_terminal *t);

/* How long the write in flight has waited on the terminal, in nanoseconds */
LXT_API int64_t lxt_blocked_ns(lxt_terminal *t);

/* Poll moves up to cap events into out and returns how many: waiting up to
 * timeout_ns for the first, forever when negative, not at all when zero. It
 * returns 0 on a timeout or after lxt_wake. One thread polls a handle. An
 * LXT_EVENT_CLOSED is the last event, and what every poll after it returns. */
LXT_API int lxt_poll(lxt_terminal *t, lxt_event *out, int cap, int64_t timeout_ns);

/* Wake has the poll waiting on t return 0, or the next one if none waits */
LXT_API int lxt_wake(lxt_terminal *t);

/* A descriptor readable while events wait, for epoll, kqueue or a loop's own
 * watch; a manual-reset event HANDLE on Windows. Owned by t. */
LXT_API intptr_t lxt_ready(lxt_terminal *t);

/* Calls fn(ctx, cols, rows) on each size change, a NULL fn none; once it returns,
 * no call to an earlier fn runs. fn must not wait on t's events, nor set the hook,
 * finish or free t. */
LXT_API int lxt_on_resize(lxt_terminal *t, lxt_resize_fn fn, void *ctx);

/* mode is LXT_MOUSE_MODE_* bits */
LXT_API int lxt_set_mouse(lxt_terminal *t, int mode);
LXT_API int lxt_set_paste(lxt_terminal *t, int on);
LXT_API int lxt_set_focus(lxt_terminal *t, int on);

/* On, as it is until turned off, the library takes SIGTERM and SIGHUP from
 * lxt_init to lxt_fini, and each arrives as an LXT_EVENT_CLOSED to end by. Off,
 * before lxt_init or after, they are the program's own. */
LXT_API int lxt_set_signals(lxt_terminal *t, int on);

/* Asks for keys at report (LXT_KEY_REPORT_* bits: releases, keys in full) from
 * the first of allow's LXT_KEY_SOURCE_* the terminal has; an
 * LXT_EVENT_KEY_REPORT answers */
LXT_API int lxt_set_key_report(lxt_terminal *t, int report, int allow);

/* Gives the screen back as Ctrl+Z does, until the shell continues the process */
LXT_API int lxt_suspend(lxt_terminal *t);

/* Has a second process give the terminal back when the program dies by any means, a
 * SIGKILL among them: lxt-guard, from a release archive's bin/, at path, an absolute
 * one. Before lxt_init or after, on Linux and FreeBSD, LXT_EFAIL elsewhere; one that
 * ends first is an LXT_EVENT_GUARD_LOST, its text why. */
LXT_API int lxt_guard(lxt_terminal *t, const char *path);

/* The rune a cell draws for r: r itself, or a space or U+FFFD in its place;
 * LXT_EFORK in a forked child */
LXT_API int32_t lxt_cell_rune(int32_t r);

/* Text draws the len bytes of UTF-8 at s from column x of r's row y, a rune a
 * cell, cut at r's edges: in fg on bg, each 0xRRGGBB or under LXT_ATTR_FG256 and
 * LXT_ATTR_BG256 a palette index, with attrs' style and color bits. It returns the
 * runes of s, the columns it takes uncut. No terminal is needed, on any thread. */
LXT_API int lxt_text(const lxt_region *r, int x, int y, const char *s, int len, uint32_t fg, uint32_t bg,
                     uint32_t attrs);

/* Fill draws a space in every cell of r, styled as lxt_text styles its runes */
LXT_API int lxt_fill(const lxt_region *r, uint32_t fg, uint32_t bg, uint32_t attrs);

/* Restores the controlling terminal from a crash path, where lxt_fini cannot run */
LXT_API void lxt_emergency_reset(void);

#ifdef __cplusplus
}
#endif

#endif
