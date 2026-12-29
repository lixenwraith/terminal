// addon.c: liblxt for Node, the native half of node.js beside it. A terminal is
// its handle and the watch that calls back, on the loop, once lxt_ready's
// descriptor has events: uv_poll, or on Windows, where libuv polls sockets alone,
// a wait on the event that a thread-safe function brings back to the loop.
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include <node_api.h>

#include "lxt.h"

#ifdef _WIN32
#include <windows.h>
#else
#include <uv.h>
#endif

typedef struct term {
	lxt_terminal *t;
	napi_env env;
	napi_async_context async;
	napi_ref waiting; // the callback of the watch that waits, NULL with none
#ifdef _WIN32
	HANDLE wait;
	napi_threadsafe_function woken;
#else
	uv_poll_t *poll;
#endif
} term;

#define MOST_ARGS 13

// args reads a call's arguments, throwing unless there are n of them
static int args(napi_env env, napi_callback_info info, size_t n, napi_value *argv) {
	size_t got = MOST_ARGS;
	if (napi_get_cb_info(env, info, &got, argv, NULL, NULL) != napi_ok || got != n) {
		napi_throw_type_error(env, NULL, "lxt: wrong arguments");
		return 0;
	}
	return 1;
}

static int32_t i32(napi_env env, napi_value v) {
	int32_t n = 0;
	napi_get_value_int32(env, v, &n);
	return n;
}

static uint32_t u32(napi_env env, napi_value v) {
	uint32_t n = 0;
	napi_get_value_uint32(env, v, &n);
	return n;
}

static napi_value number(napi_env env, double n) {
	napi_value v = NULL;
	napi_create_double(env, n, &v);
	return v;
}

// handle is the terminal v wraps, its handle NULL once closed
static term *handle(napi_env env, napi_value v) {
	void *h = NULL;
	if (napi_get_value_external(env, v, &h) != napi_ok || !h)
		napi_throw_type_error(env, NULL, "lxt: not a terminal");
	return h;
}

// bytes is a Uint8Array's memory when it holds at least need bytes, NULL after
// throwing when it is anything else: one detached holds none
static void *bytes(napi_env env, napi_value v, double need) {
	napi_typedarray_type type;
	size_t len = 0;
	void *data = NULL;
	if (napi_get_typedarray_info(env, v, &type, &len, &data, NULL, NULL) != napi_ok || type != napi_uint8_array ||
	    (double)len < need) {
		napi_throw_range_error(env, NULL, "lxt: a Uint8Array too short for the call");
		return NULL;
	}
	return data ? data : (void *)""; // an empty array's may be NULL
}

static void unwatch(term *h) {
	if (h->waiting) {
		napi_delete_reference(h->env, h->waiting);
		h->waiting = NULL;
	}
#ifdef _WIN32
	if (h->wait) {
		UnregisterWaitEx(h->wait, INVALID_HANDLE_VALUE);
		h->wait = NULL;
		napi_unref_threadsafe_function(h->env, h->woken);
	}
#else
	if (h->poll)
		uv_poll_stop(h->poll);
#endif
}

// fire calls the waiting watch's callback, once
static void fire(term *h) {
	napi_env env = h->env;
	napi_handle_scope scope;
	if (!h->waiting || napi_open_handle_scope(env, &scope) != napi_ok)
		return;
	napi_value fn, global, err;
	napi_get_reference_value(env, h->waiting, &fn);
	unwatch(h);
	napi_get_global(env, &global);
	if (napi_make_callback(env, h->async, global, fn, 0, NULL, NULL) == napi_pending_exception &&
	    napi_get_and_clear_last_exception(env, &err) == napi_ok)
		napi_fatal_exception(env, err);
	napi_close_handle_scope(env, scope);
}

#ifdef _WIN32
static void CALLBACK signaled(void *ctx, BOOLEAN timed_out) {
	(void)timed_out;
	napi_call_threadsafe_function(((term *)ctx)->woken, NULL, napi_tsfn_nonblocking);
}

static void woken(napi_env env, napi_value fn, void *ctx, void *data) {
	(void)fn, (void)data;
	if (env)
		fire(ctx);
}
#else
static void readable(uv_poll_t *poll, int status, int events) {
	(void)status, (void)events;
	fire(poll->data);
}

static void freed(uv_handle_t *poll) { free(poll); }
#endif

// release finishes and frees the terminal and its watch; the struct stays for
// the handle that wraps it, whose calls then find no terminal
static void release(term *h) {
	if (!h->t)
		return;
	unwatch(h);
#ifdef _WIN32
	if (h->woken)
		napi_release_threadsafe_function(h->woken, napi_tsfn_abort);
#else
	if (h->poll)
		uv_close((uv_handle_t *)h->poll, freed);
#endif
	if (h->async)
		napi_async_destroy(h->env, h->async);
	lxt_free(h->t);
	h->t = NULL;
}

static void collected(napi_env env, void *data, void *hint) {
	(void)env, (void)hint;
	release(data);
	free(data);
}

static napi_value js_open(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS], out = NULL;
	if (!args(env, info, 1, argv))
		return NULL;
	lxt_terminal *t = lxt_new(i32(env, argv[0]));
	term *h = t ? calloc(1, sizeof *h) : NULL;
	if (!h) {
		lxt_free(t);
		napi_get_null(env, &out);
		return out;
	}
	h->t = t, h->env = env;
	napi_create_external(env, h, collected, NULL, &out);
	return out;
}

static napi_value js_free(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	term *h;
	if (args(env, info, 1, argv) && (h = handle(env, argv[0])))
		release(h);
	return NULL;
}

static napi_value js_error(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS], out = NULL;
	term *h;
	if (args(env, info, 1, argv) && (h = handle(env, argv[0])))
		napi_create_string_utf8(env, lxt_error(h->t), NAPI_AUTO_LENGTH, &out);
	return out;
}

// CALL defines js_NAME over n arguments, the first a terminal's handle h, whose
// result is expr's number
#define CALL(name, n, expr)                                             \
	static napi_value js_##name(napi_env env, napi_callback_info info) { \
		napi_value argv[MOST_ARGS];                                      \
		term *h;                                                         \
		if (!args(env, info, n, argv) || !(h = handle(env, argv[0])))    \
			return NULL;                                                 \
		return number(env, (double)(expr));                              \
	}
#define I(k) i32(env, argv[k])

CALL(init, 1, lxt_init(h->t))
CALL(fini, 1, lxt_fini(h->t))
CALL(colorMode, 1, lxt_color_mode(h->t))
CALL(sync, 1, lxt_sync(h->t))
CALL(clear, 2, lxt_clear(h->t, u32(env, argv[1])))
CALL(showCursor, 2, lxt_show_cursor(h->t, I(1)))
CALL(moveCursor, 3, lxt_move_cursor(h->t, I(1), I(2)))
CALL(setCursorShape, 2, lxt_set_cursor_shape(h->t, I(1)))
CALL(setCursorColor, 3, lxt_set_cursor_color(h->t, u32(env, argv[1]), I(2)))
CALL(bell, 1, lxt_bell(h->t))
CALL(blockedNs, 1, lxt_blocked_ns(h->t))
CALL(wake, 1, lxt_wake(h->t))
CALL(setMouse, 2, lxt_set_mouse(h->t, I(1)))
CALL(setPaste, 2, lxt_set_paste(h->t, I(1)))
CALL(setFocus, 2, lxt_set_focus(h->t, I(1)))
CALL(setSignals, 2, lxt_set_signals(h->t, I(1)))
CALL(setKeyReport, 3, lxt_set_key_report(h->t, I(1), I(2)))
CALL(suspend, 1, lxt_suspend(h->t))

// ints is v's Int32Array of least at least, len of them; false once it threw for want of one
static int ints(napi_env env, napi_value v, size_t least, int32_t **data, size_t *len) {
	napi_typedarray_type type;
	void *at = NULL;
	if (napi_get_typedarray_info(env, v, &type, len, &at, NULL, NULL) != napi_ok || type != napi_int32_array ||
	    *len < least) {
		napi_throw_type_error(env, NULL, "lxt: the call wants an Int32Array with room for what it holds");
		return 0;
	}
	*data = at;
	return 1;
}

// askColors(h, which): the colors in an Int32Array
static napi_value js_askColors(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	int32_t *which;
	size_t n = 0;
	term *h;
	if (!args(env, info, 2, argv) || !(h = handle(env, argv[0])) || !ints(env, argv[1], 0, &which, &n))
		return NULL;
	return number(env, lxt_ask_colors(h->t, which, (int)n));
}

// color(h, which, out): the color into an Int32Array of one
static napi_value js_color(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	int32_t *out;
	size_t n = 0;
	uint32_t rgb = 0;
	term *h;
	if (!args(env, info, 3, argv) || !(h = handle(env, argv[0])) || !ints(env, argv[2], 1, &out, &n))
		return NULL;
	int rc = lxt_color(h->t, I(1), &rgb);
	out[0] = (int32_t)rgb;
	return number(env, rc);
}

// size(h, out): the columns and rows into an Int32Array of two
static napi_value js_size(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	int32_t *out;
	size_t n = 0;
	term *h;
	if (!args(env, info, 2, argv) || !(h = handle(env, argv[0])) || !ints(env, argv[1], 2, &out, &n))
		return NULL;
	int cols = 0, rows = 0, rc = lxt_size(h->t, &cols, &rows);
	out[0] = cols, out[1] = rows;
	return number(env, rc);
}

// flush(h, cells, cols, rows): cells a Uint8Array of cols by rows 12-byte cells
static napi_value js_flush(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	term *h;
	if (!args(env, info, 4, argv) || !(h = handle(env, argv[0])))
		return NULL;
	int cols = I(2), rows = I(3);
	const lxt_cell *cells = bytes(env, argv[1], cols < 0 || rows < 0 ? 0 : (double)cols * rows * sizeof(lxt_cell));
	return cells ? number(env, lxt_flush(h->t, cells, cols, rows)) : NULL;
}

// flushExtras(h, cells, extras, cols, rows): extras a Uint8Array of as many 8 bytes
static napi_value js_flushExtras(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	term *h;
	if (!args(env, info, 5, argv) || !(h = handle(env, argv[0])))
		return NULL;
	int cols = I(3), rows = I(4);
	double n = cols < 0 || rows < 0 ? 0 : (double)cols * rows;
	const lxt_cell *cells = bytes(env, argv[1], n * sizeof(lxt_cell));
	const lxt_extra *extras = cells ? bytes(env, argv[2], n * sizeof(lxt_extra)) : NULL;
	return extras ? number(env, lxt_flush_extras(h->t, cells, extras, cols, rows)) : NULL;
}

// take(h, out): the events waiting, as lxt_event lays them out, into out, a
// Uint8Array; the result is each one's text, a Buffer, or a negative number
static napi_value js_take(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS], out = NULL, text;
	napi_typedarray_type type;
	size_t len = 0;
	void *data = NULL;
	term *h;
	if (!args(env, info, 2, argv) || !(h = handle(env, argv[0])))
		return NULL;
	lxt_event ev[64];
	if (napi_get_typedarray_info(env, argv[1], &type, &len, &data, NULL, NULL) != napi_ok || type != napi_uint8_array ||
	    len < sizeof ev) {
		napi_throw_range_error(env, NULL, "lxt: take wants room for 64 events");
		return NULL;
	}
	int n = lxt_poll(h->t, ev, 64, 0);
	if (n < 0)
		return number(env, n);
	memcpy(data, ev, (size_t)n * sizeof *ev);
	napi_create_array_with_length(env, (size_t)n, &out);
	for (int i = 0; i < n; i++) {
		napi_create_buffer_copy(env, ev[i].text_len, ev[i].text, NULL, &text);
		napi_set_element(env, out, (uint32_t)i, text);
	}
	return out;
}

// watch(h, fn): calls fn once, from the loop, when events wait; the loop lives
// until then
static napi_value js_watch(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS], name;
	term *h;
	if (!args(env, info, 2, argv) || !(h = handle(env, argv[0])))
		return NULL;
	intptr_t ready = lxt_ready(h->t);
	if (ready < 0 || h->waiting)
		return number(env, ready < 0 ? (double)ready : LXT_EINVAL);
	napi_create_string_utf8(env, "lxt", NAPI_AUTO_LENGTH, &name);
	if (!h->async && napi_async_init(env, NULL, name, &h->async) != napi_ok)
		return number(env, LXT_EINVAL);
#ifdef _WIN32
	if (!h->woken && napi_create_threadsafe_function(env, NULL, NULL, name, 0, 1, NULL, NULL, h, woken, &h->woken) != napi_ok)
		return number(env, LXT_EINVAL);
	napi_ref_threadsafe_function(env, h->woken);
	if (!RegisterWaitForSingleObject(&h->wait, (HANDLE)ready, signaled, h, INFINITE, WT_EXECUTEONLYONCE)) {
		h->wait = NULL;
		napi_unref_threadsafe_function(env, h->woken);
		return number(env, LXT_EINVAL);
	}
#else
	uv_loop_t *loop = NULL;
	if (!h->poll) {
		uv_poll_t *poll = malloc(sizeof *poll);
		if (!poll || napi_get_uv_event_loop(env, &loop) != napi_ok || uv_poll_init(loop, poll, (int)ready) != 0) {
			free(poll);
			return number(env, LXT_EINVAL);
		}
		poll->data = h;
		h->poll = poll;
	}
	if (uv_poll_start(h->poll, UV_READABLE, readable) != 0)
		return number(env, LXT_EINVAL);
#endif
	napi_create_reference(env, argv[1], 1, &h->waiting);
	return number(env, LXT_OK);
}

static napi_value js_unwatch(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	term *h;
	if (args(env, info, 1, argv) && (h = handle(env, argv[0])))
		unwatch(h);
	return NULL;
}

// string is v's UTF-8 and its length: in small, of size bytes, or where that has no
// room in memory of its own, which let frees; NULL once it threw
static char *string(napi_env env, napi_value v, char *small, size_t size, size_t *len) {
	char *s = small;
	if (napi_get_value_string_utf8(env, v, NULL, 0, len) != napi_ok || *len > INT32_MAX) {
		napi_throw_type_error(env, NULL, "lxt: the call wants a string");
		return NULL;
	}
	if (*len >= size && !(s = malloc(*len + 1))) {
		napi_throw_error(env, NULL, "lxt: out of memory");
		return NULL;
	}
	napi_get_value_string_utf8(env, v, s, *len + 1, len);
	return s;
}

static void let(char *s, char *small) {
	if (s != small)
		free(s);
}

// setTitle(h, title)
static napi_value js_setTitle(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	term *h;
	char small[256], *s;
	size_t len = 0;
	if (!args(env, info, 2, argv) || !(h = handle(env, argv[0])) || !(s = string(env, argv[1], small, sizeof small, &len)))
		return NULL;
	int rc = lxt_set_title(h->t, s, (int)len);
	let(s, small);
	return number(env, rc);
}

// guard(h, path)
static napi_value js_guard(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	term *h;
	char small[256], *s;
	size_t len = 0;
	if (!args(env, info, 2, argv) || !(h = handle(env, argv[0])) || !(s = string(env, argv[1], small, sizeof small, &len)))
		return NULL;
	int rc = lxt_guard(h->t, s);
	let(s, small);
	return number(env, rc);
}

// copy(h, selection, text)
static napi_value js_copy(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	term *h;
	char small[256], *s;
	size_t len = 0;
	if (!args(env, info, 3, argv) || !(h = handle(env, argv[0])) || !(s = string(env, argv[2], small, sizeof small, &len)))
		return NULL;
	int rc = lxt_copy(h->t, I(1), s, (int)len);
	let(s, small);
	return number(env, rc);
}

// NAMING defines js_NAME(h, n, text), whose result is call's number
#define NAMING(name, call)                                                                                   \
	static napi_value js_##name(napi_env env, napi_callback_info info) {                                     \
		napi_value argv[MOST_ARGS];                                                                          \
		term *h;                                                                                             \
		char small[256], *s;                                                                                 \
		size_t len = 0;                                                                                      \
		if (!args(env, info, 3, argv) || !(h = handle(env, argv[0])) ||                                      \
		    !(s = string(env, argv[2], small, sizeof small, &len)))                                          \
			return NULL;                                                                                     \
		int rc = call(h->t, u32(env, argv[1]), s, (int)len);                                                 \
		let(s, small);                                                                                       \
		return number(env, rc);                                                                              \
	}

NAMING(setCluster, lxt_set_cluster)
NAMING(setLink, lxt_set_link)

// region reads the frame and the rectangle a drawing call's first seven
// arguments name: a Uint8Array of cells, cols, rows, x, y, w, h
static int region(napi_env env, napi_value *argv, lxt_region *r) {
	*r = (lxt_region){NULL, I(1), I(2), I(3), I(4), I(5), I(6)};
	r->cells = bytes(env, argv[0], r->cols < 0 || r->rows < 0 ? 0 : (double)r->cols * r->rows * sizeof(lxt_cell));
	return r->cells != NULL;
}

// text(cells, cols, rows, x, y, w, h, tx, ty, string, fg, bg, attrs)
static napi_value js_text(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	lxt_region r;
	char small[256], *s;
	size_t len = 0;
	if (!args(env, info, 13, argv) || !region(env, argv, &r) || !(s = string(env, argv[9], small, sizeof small, &len)))
		return NULL;
	int rc = lxt_text(&r, I(7), I(8), s, (int)len, u32(env, argv[10]), u32(env, argv[11]), u32(env, argv[12]));
	let(s, small);
	return number(env, rc);
}

// fill(cells, cols, rows, x, y, w, h, fg, bg, attrs)
static napi_value js_fill(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	lxt_region r;
	if (!args(env, info, 10, argv) || !region(env, argv, &r))
		return NULL;
	return number(env, lxt_fill(&r, u32(env, argv[7]), u32(env, argv[8]), u32(env, argv[9])));
}

static napi_value js_abi(napi_env env, napi_callback_info info) {
	(void)info;
	return number(env, lxt_abi());
}

static napi_value js_cellRune(napi_env env, napi_callback_info info) {
	napi_value argv[MOST_ARGS];
	return args(env, info, 1, argv) ? number(env, lxt_cell_rune(I(0))) : NULL;
}

static napi_value js_emergencyReset(napi_env env, napi_callback_info info) {
	(void)env, (void)info;
	lxt_emergency_reset();
	return NULL;
}

NAPI_MODULE_INIT() {
#define EXPORT(name) {#name, NULL, js_##name, NULL, NULL, NULL, napi_enumerable, NULL}
	static const napi_property_descriptor calls[] = {
		EXPORT(abi), EXPORT(open), EXPORT(init), EXPORT(fini), EXPORT(free), EXPORT(error), EXPORT(size),
		EXPORT(colorMode), EXPORT(flush), EXPORT(sync), EXPORT(clear), EXPORT(showCursor), EXPORT(moveCursor),
		EXPORT(setCursorShape), EXPORT(setCursorColor), EXPORT(setTitle), EXPORT(copy), EXPORT(bell),
		EXPORT(blockedNs), EXPORT(take), EXPORT(watch), EXPORT(unwatch), EXPORT(wake), EXPORT(setMouse),
		EXPORT(setPaste), EXPORT(setFocus), EXPORT(setSignals), EXPORT(setKeyReport), EXPORT(suspend),
		EXPORT(guard),
		EXPORT(cellRune), EXPORT(emergencyReset), EXPORT(text), EXPORT(fill), EXPORT(flushExtras),
		EXPORT(setCluster), EXPORT(setLink), EXPORT(askColors), EXPORT(color),
	};
	napi_value size;
	napi_create_uint32(env, sizeof(lxt_event), &size);
	napi_set_named_property(env, exports, "eventSize", size);
	napi_define_properties(env, exports, sizeof calls / sizeof *calls, calls);
	return exports;
}
