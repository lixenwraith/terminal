#include <limits.h>
#include <stddef.h>
#include "lxt.h"
#include "_cgo_export.h"

#ifndef _WIN32
#include <pthread.h>

// A child forked after the library loaded has none of Go's threads, and a call
// that enters Go there hangs: every call in it fails here instead
static volatile int forked;
static void in_child(void) { forked = 1; }
__attribute__((constructor)) static void watch_fork(void) { pthread_atfork(NULL, NULL, in_child); }
#define FORKED forked
#else
#define FORKED 0
#endif

// Go's threads run from the load until the process ends, on code a free would unmap, so
// the module that holds it stays: the library, or the one an archive is linked into. An
// ELF library stays as Go links it, nodelete
#ifdef _WIN32
#include <windows.h>
__attribute__((constructor)) static void stay(void) {
	HMODULE self;
	GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_PIN | GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS, (LPCWSTR)stay, &self);
}
#elif defined(__APPLE__)
#include <dlfcn.h>
__attribute__((constructor)) static void stay(void) {
	Dl_info self;
	// local, or a library its host loaded so would open to every other
	if (dladdr((void *)stay, &self))
		dlopen(self.dli_fname, RTLD_LAZY | RTLD_LOCAL | RTLD_NOLOAD | RTLD_NODELETE);
}
#endif

#define CHECK(t)                \
	do {                        \
		if (FORKED)             \
			return LXT_EFORK;   \
		if (!(t))               \
			return LXT_EINVAL;  \
	} while (0)
#define H(t) ((uintptr_t)(t))

#ifndef _WIN32
__attribute__((visibility("hidden")))
#endif
void lxt__call_resize(lxt_resize_fn fn, void *ctx, int cols, int rows) { fn(ctx, cols, rows); }

LXT_API uint32_t lxt_abi(void) { return (uint32_t)LXT_ABI_MAJOR << 16 | LXT_ABI_MINOR; }

LXT_API lxt_terminal *lxt_new(int color_mode) {
	if (FORKED || color_mode < -1 || color_mode > LXT_COLOR_MODE_NONE)
		return NULL;
	return (lxt_terminal *)lxtgo_new(color_mode);
}

LXT_API int lxt_init(lxt_terminal *t) { CHECK(t); return lxtgo_init(H(t)); }
LXT_API int lxt_fini(lxt_terminal *t) { CHECK(t); return lxtgo_fini(H(t)); }

LXT_API void lxt_free(lxt_terminal *t) {
	if (!FORKED && t)
		lxtgo_free(H(t));
}

LXT_API const char *lxt_error(lxt_terminal *t) {
	if (FORKED)
		return "lxt: called in a child forked after the library loaded";
	if (!t)
		return "lxt: no handle";
	return lxtgo_error(H(t));
}

LXT_API int lxt_size(lxt_terminal *t, int *cols, int *rows) {
	CHECK(t);
	if (!cols || !rows)
		return LXT_EINVAL;
	return lxtgo_size(H(t), cols, rows);
}

LXT_API int lxt_color_mode(lxt_terminal *t) { CHECK(t); return lxtgo_color_mode(H(t)); }

LXT_API int lxt_flush(lxt_terminal *t, const lxt_cell *cells, int cols, int rows) {
	CHECK(t);
	if (cols < 0 || rows < 0 || (cols > 0 && rows > INT_MAX / cols) || (!cells && cols && rows))
		return LXT_EINVAL;
	return lxtgo_flush(H(t), (lxt_cell *)cells, cols, rows);
}

LXT_API int lxt_flush_extras(lxt_terminal *t, const lxt_cell *cells, const lxt_extra *extras, int cols, int rows) {
	CHECK(t);
	if (cols < 0 || rows < 0 || (cols > 0 && rows > INT_MAX / cols) || (!cells && cols && rows))
		return LXT_EINVAL;
	return lxtgo_flush_extras(H(t), (lxt_cell *)cells, (lxt_extra *)extras, cols, rows);
}

LXT_API int lxt_set_cluster(lxt_terminal *t, uint32_t n, const char *runes, int len) {
	CHECK(t);
	if (n < LXT_CLUSTER_FIRST || n - LXT_CLUSTER_FIRST >= LXT_CLUSTER_MOST || len < 0 || (!runes && len))
		return LXT_EINVAL;
	return lxtgo_set_cluster(H(t), n, (char *)runes, len);
}

LXT_API int lxt_set_link(lxt_terminal *t, uint32_t n, const char *uri, int len) {
	CHECK(t);
	if (!n || len < 0 || (!uri && len))
		return LXT_EINVAL;
	return lxtgo_set_link(H(t), n, (char *)uri, len);
}

LXT_API int lxt_sync(lxt_terminal *t) { CHECK(t); return lxtgo_sync(H(t)); }
LXT_API int lxt_clear(lxt_terminal *t, uint32_t rgb) { CHECK(t); return lxtgo_clear(H(t), rgb); }
LXT_API int lxt_show_cursor(lxt_terminal *t, int visible) { CHECK(t); return lxtgo_show_cursor(H(t), visible != 0); }
LXT_API int lxt_move_cursor(lxt_terminal *t, int x, int y) { CHECK(t); return lxtgo_move_cursor(H(t), x, y); }

LXT_API int lxt_set_cursor_shape(lxt_terminal *t, int shape) {
	CHECK(t);
	if (shape < LXT_CURSOR_DEFAULT || shape > LXT_CURSOR_HOLLOW)
		return LXT_EINVAL;
	return lxtgo_set_cursor_shape(H(t), shape);
}

LXT_API int lxt_set_cursor_color(lxt_terminal *t, uint32_t rgb, int on) {
	CHECK(t);
	return lxtgo_set_cursor_color(H(t), rgb, on != 0);
}

static int colored(int which) { return which >= 0 && which <= LXT_COLOR_BACKGROUND; }

LXT_API int lxt_ask_colors(lxt_terminal *t, const int *which, int n) {
	CHECK(t);
	if (n < 0 || (!which && n))
		return LXT_EINVAL;
	for (int i = 0; i < n; i++)
		if (!colored(which[i]))
			return LXT_EINVAL;
	return lxtgo_ask_colors(H(t), (int *)which, n);
}

LXT_API int lxt_color(lxt_terminal *t, int which, uint32_t *rgb) {
	CHECK(t);
	if (!colored(which) || !rgb)
		return LXT_EINVAL;
	return lxtgo_color(H(t), which, rgb);
}

LXT_API int lxt_set_title(lxt_terminal *t, const char *title, int len) {
	CHECK(t);
	if (len < 0 || (!title && len))
		return LXT_EINVAL;
	return lxtgo_set_title(H(t), (char *)title, len);
}

LXT_API int lxt_copy(lxt_terminal *t, int selection, const char *text, int len) {
	CHECK(t);
	if (selection < LXT_SELECTION_CLIPBOARD || selection > LXT_SELECTION_PRIMARY || len < 0 || (!text && len))
		return LXT_EINVAL;
	return lxtgo_copy(H(t), selection, (char *)text, len);
}

LXT_API int lxt_bell(lxt_terminal *t) { CHECK(t); return lxtgo_bell(H(t)); }
LXT_API int64_t lxt_blocked_ns(lxt_terminal *t) { CHECK(t); return lxtgo_blocked_ns(H(t)); }

LXT_API int lxt_poll(lxt_terminal *t, lxt_event *out, int cap, int64_t timeout_ns) {
	CHECK(t);
	if (!out || cap < 1)
		return LXT_EINVAL;
	return lxtgo_poll(H(t), out, cap, timeout_ns);
}

LXT_API int lxt_wake(lxt_terminal *t) { CHECK(t); return lxtgo_wake(H(t)); }
LXT_API intptr_t lxt_ready(lxt_terminal *t) { CHECK(t); return lxtgo_ready(H(t)); }

LXT_API int lxt_on_resize(lxt_terminal *t, lxt_resize_fn fn, void *ctx) {
	CHECK(t);
	return lxtgo_on_resize(H(t), fn, ctx);
}

LXT_API int lxt_set_mouse(lxt_terminal *t, int mode) { CHECK(t); return lxtgo_set_mouse(H(t), mode); }
LXT_API int lxt_set_paste(lxt_terminal *t, int on) { CHECK(t); return lxtgo_set_paste(H(t), on != 0); }
LXT_API int lxt_set_focus(lxt_terminal *t, int on) { CHECK(t); return lxtgo_set_focus(H(t), on != 0); }
LXT_API int lxt_set_signals(lxt_terminal *t, int on) { CHECK(t); return lxtgo_set_signals(H(t), on != 0); }

LXT_API int lxt_set_key_report(lxt_terminal *t, int report, int allow) {
	CHECK(t);
	return lxtgo_set_key_report(H(t), report, allow);
}

LXT_API int lxt_suspend(lxt_terminal *t) { CHECK(t); return lxtgo_suspend(H(t)); }

LXT_API int lxt_guard(lxt_terminal *t, const char *path) {
	CHECK(t);
	if (!path)
		return LXT_EINVAL;
	return lxtgo_guard(H(t), (char *)path);
}

LXT_API int32_t lxt_cell_rune(int32_t r) { return FORKED ? LXT_EFORK : lxtgo_cell_rune(r); }

// drawable is whether r names cells a call may write and attrs only what it reads
static int drawable(const lxt_region *r, uint32_t attrs) {
	return r && r->cols >= 0 && r->rows >= 0 && (r->cols == 0 || r->rows <= INT_MAX / r->cols) &&
	       (r->cells || !r->cols || !r->rows) &&
	       !(attrs & ~(uint32_t)(LXT_ATTR_STYLE | LXT_ATTR_FG_COLOR | LXT_ATTR_BG_COLOR | LXT_KEEP_BG));
}

LXT_API int lxt_text(const lxt_region *r, int x, int y, const char *s, int len, uint32_t fg, uint32_t bg,
                     uint32_t attrs) {
	if (FORKED)
		return LXT_EFORK;
	if (!drawable(r, attrs) || len < 0 || (!s && len))
		return LXT_EINVAL;
	return lxtgo_text((lxt_region *)r, x, y, (char *)s, len, fg, bg, attrs);
}

LXT_API int lxt_fill(const lxt_region *r, uint32_t fg, uint32_t bg, uint32_t attrs) {
	if (FORKED)
		return LXT_EFORK;
	if (!drawable(r, attrs))
		return LXT_EINVAL;
	return lxtgo_fill((lxt_region *)r, fg, bg, attrs);
}

LXT_API void lxt_emergency_reset(void) {
	if (!FORKED)
		lxtgo_emergency_reset();
}
