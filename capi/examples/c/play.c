// lxt-play in C over liblxt: a small game beside a panel of what the library
// reports. It waits on lxt_ready until a frame is due, then drains lxt_poll
// without waiting. ../README.md has the keys and the playtest checklist.
#ifndef _WIN32
#define _POSIX_C_SOURCE 200809L
#endif
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "lxt.h"
#ifdef _WIN32
#include <windows.h>
#else
#include <errno.h>
#include <poll.h>
#include <signal.h>
#include <stdatomic.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>
#endif

#define PANEL 46  // the panel's columns, the gap before it among them
#define SHOWN 12  // event lines shown
#define KEPT 200  // event lines kept for the wheel to scroll back to
#define LINE 48   // an event line's bytes
#define Q 16      // positions are in sixteenths of a cell
#define STEP_X 8  // a held key's step a frame, across
#define STEP_Y 4  // and down, a cell being about twice as tall as wide
#define DOTS 5
#define FOES 4
#define SEC 1000000000LL

static const uint8_t BG[3] = {16, 18, 24}, TEXT[3] = {205, 210, 220}, DIM[3] = {120, 128, 145},
                     HEAD[3] = {255, 200, 90}, EDGE[3] = {90, 100, 130}, PLAYER[3] = {255, 220, 80},
                     DOT[3] = {90, 220, 130}, FOE[3] = {240, 90, 90}, MARK[3] = {110, 170, 255},
                     PAL[3] = {196, 0, 0};
static const int FOE_SPEED[FOES] = {2, -3, 4, -1};
static const char *const MOUSE_NAMES[] = {"none", "click", "drag", "motion"};
static const int MOUSE_MODES[] = {LXT_MOUSE_MODE_NONE, LXT_MOUSE_MODE_CLICK, LXT_MOUSE_MODE_CLICK | LXT_MOUSE_MODE_DRAG,
                                  LXT_MOUSE_MODE_CLICK | LXT_MOUSE_MODE_DRAG | LXT_MOUSE_MODE_MOTION};
static const char *const COLORS[] = {"256", "truecolor", "16", "none"};
static const char *const BUTTONS[] = {"none", "left", "middle", "right", "wheel_up",
                                      "wheel_down", "back", "forward", "wheel_left", "wheel_right"};
static const char *const MOUSE_ACTIONS[] = {"none", "press", "release", "move", "drag"};
static const char *const KEY_ACTIONS[] = {"press", "repeat", "release"};
static const char *const SOURCES[] = {"none", "console", "protocol", "?", "host"};
static const char *const CODES[] = {"LXT_OK", "LXT_EFAIL", "LXT_EINVAL", "LXT_EFORK"}; // by -rc
static const char *const KEYS[] = {"none", "rune", "escape", "enter", "tab", "backtab", "backspace", "delete", "up",
                                   "down", "left", "right", "home", "end", "page_up", "page_down", "insert"};
static const char *const CTRL_KEYS[] = {"ctrl_space", "ctrl_backslash", "ctrl_bracket_left",
                                        "ctrl_bracket_right", "ctrl_caret", "ctrl_underscore"};
static const int32_t TEST_RUNES[] = {0x41, 0x253C, 0x4E2D, 0x1F600, 0x301, 0x7};
static const struct {
	const char *name;
	uint16_t attrs;
} SAMPLES[] = {{"bold", LXT_ATTR_BOLD},      {"dim", LXT_ATTR_DIM},   {"ital", LXT_ATTR_ITALIC},
               {"undr", LXT_ATTR_UNDERLINE}, {"blnk", LXT_ATTR_BLINK}, {"rvrs", LXT_ATTR_REVERSE},
               {"p196", LXT_ATTR_FG256},     {"dflt", LXT_ATTR_FG_DEFAULT | LXT_ATTR_BG_DEFAULT}};
#define NAME(table, i) ((size_t)(i) < sizeof(table) / sizeof *(table) ? (table)[i] : "?")

#ifdef _WIN32
static volatile LONG hooks;
static void hooked(void *ctx, int cols, int rows) { (void)ctx, (void)cols, (void)rows, InterlockedIncrement(&hooks); }
static long hook_calls(void) { return InterlockedCompareExchange(&hooks, 0, 0); }
#else
static atomic_long hooks;
static void hooked(void *ctx, int cols, int rows) { (void)ctx, (void)cols, (void)rows, atomic_fetch_add(&hooks, 1); }
static long hook_calls(void) { return atomic_load(&hooks); }
#endif

static struct {
	lxt_terminal *t;
	int cols, rows, color, quit;
	lxt_cell *cells;
	int px, py;     // the player, in sixteenths
	unsigned held;  // movement keys held down, a bit each
	int releases;   // the terminal reports releases
	int dots[DOTS][2], foes[FOES][2], mark[2]; // a foe's x is in sixteenths
	int score, hits, want, mouse, paste, focus, cursor, runes, resizes, fps;
	char keys[32], err[256];
	const char *focused;
	unsigned long long frames, second_frames, stress_frames;
	int64_t second, stress_until, blocked, peak, peak_now;
	unsigned phase, rng;
	char lines[KEPT][LINE];
	int head, count, scroll;
} g;

static int64_t now_ns(void) {
#ifdef _WIN32
	LARGE_INTEGER f, c;
	QueryPerformanceFrequency(&f);
	QueryPerformanceCounter(&c);
	return (int64_t)((double)c.QuadPart * 1e9 / (double)f.QuadPart);
#else
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * SEC + ts.tv_nsec;
#endif
}

static unsigned rnd(unsigned n) {
	g.rng ^= g.rng << 13, g.rng ^= g.rng >> 17, g.rng ^= g.rng << 5;
	return g.rng % n;
}

static void add_line(const char *s) {
	g.head = (g.head + 1) % KEPT;
	snprintf(g.lines[g.head], LINE, "%s", s);
	if (g.count < KEPT)
		g.count++;
	if (g.scroll > 0 && g.scroll < g.count - SHOWN)
		g.scroll++; // a view scrolled back stays on its lines
}

static void note(const char *fmt, ...) {
	char s[LINE] = "* ";
	va_list ap;
	va_start(ap, fmt);
	vsnprintf(s + 2, sizeof s - 2, fmt, ap);
	va_end(ap);
	add_line(s);
}

// check notes a call that failed, with why
static int check(int rc, const char *call) {
	if (rc < 0)
		note("%s: %s", call, rc == LXT_EFAIL ? lxt_error(g.t) : NAME(CODES, -rc));
	return rc;
}

static void key_name(const lxt_event *e, char *s, size_t n) {
	int k = e->key;
	if (k == LXT_KEY_RUNE && e->rune >= 0x20 && e->rune < 0x7f)
		snprintf(s, n, "rune '%c'", (char)e->rune);
	else if (k == LXT_KEY_RUNE)
		snprintf(s, n, "rune U+%04X", (unsigned)e->rune);
	else if (k <= LXT_KEY_INSERT)
		snprintf(s, n, "%s", KEYS[k]);
	else if (k <= LXT_KEY_F12)
		snprintf(s, n, "f%d", k - LXT_KEY_F1 + 1);
	else if (k <= LXT_KEY_CTRL_Z)
		snprintf(s, n, "ctrl_%c", 'a' + k - LXT_KEY_CTRL_A);
	else
		snprintf(s, n, "%s", NAME(CTRL_KEYS, k - LXT_KEY_CTRL_SPACE));
}

// describe writes every field an event carries in one line
static void describe(const lxt_event *e, char *s, size_t n) {
	char k[24], m[4] = {e->mods & LXT_MOD_CTRL ? 'C' : '-', e->mods & LXT_MOD_ALT ? 'A' : '-',
	                    e->mods & LXT_MOD_SHIFT ? 'S' : '-', 0};
	switch (e->type) {
	case LXT_EVENT_KEY:
		key_name(e, k, sizeof k);
		snprintf(s, n, "key %s %s %s%s", k, m, NAME(KEY_ACTIONS, e->action), e->flags & LXT_FLAG_LOST ? " lost" : "");
		break;
	case LXT_EVENT_MOUSE:
		snprintf(s, n, "mouse %d,%d %s %s %s%s", (int)e->x, (int)e->y, NAME(BUTTONS, e->mouse_button),
		         NAME(MOUSE_ACTIONS, e->mouse_action), m, e->flags & LXT_FLAG_TOUCH ? " touch" : "");
		break;
	case LXT_EVENT_RESIZE: snprintf(s, n, "resize %dx%d", (int)e->x, (int)e->y); break;
	case LXT_EVENT_PASTE: {
		char first[21];
		uint32_t i = 0;
		for (; i < 20 && i < e->text_len; i++)
			first[i] = e->text[i] >= 0x20 && e->text[i] < 0x7f ? e->text[i] : '.';
		first[i] = 0;
		snprintf(s, n, "paste %u \"%s\"", (unsigned)e->text_len, first);
		break;
	}
	case LXT_EVENT_FOCUS: snprintf(s, n, "focus %s", e->flags & LXT_FLAG_FOCUSED ? "in" : "out"); break;
	case LXT_EVENT_KEY_REPORT:
		snprintf(s, n, "report %s %s", e->report == LXT_KEY_REPORT_RELEASES ? "releases" : "presses",
		         NAME(SOURCES, e->source));
		break;
	case LXT_EVENT_ERROR: snprintf(s, n, "error %s", e->text ? e->text : ""); break;
	case LXT_EVENT_CLOSED: snprintf(s, n, "closed"); break;
	default: snprintf(s, n, "event %d", e->type);
	}
}

static int field_w(void) { return g.cols - PANEL; }
static int playable(void) { return field_w() >= 8 && g.rows >= 6; }
static int inside(int x, int y) { return x >= 1 && x <= field_w() - 2 && y >= 1 && y <= g.rows - 2; }

static void clamp_player(void) {
	int xmax = (field_w() - 2) * Q + Q - 1, ymax = (g.rows - 2) * Q + Q - 1;
	g.px = g.px < Q ? Q : g.px > xmax ? xmax : g.px;
	g.py = g.py < Q ? Q : g.py > ymax ? ymax : g.py;
}

static void place_dot(int i) {
	for (int tries = 0; tries < 100; tries++) {
		int x = 1 + (int)rnd((unsigned)field_w() - 2), y = 1 + (int)rnd((unsigned)g.rows - 2), taken = 0;
		for (int j = 0; j < DOTS; j++)
			taken |= j != i && g.dots[j][0] == x && g.dots[j][1] == y;
		if (!taken && !(x == g.px / Q && y == g.py / Q)) {
			g.dots[i][0] = x, g.dots[i][1] = y;
			return;
		}
	}
}

// spawn_foe starts foe i on a row, at the edge it enters from or anywhere
static void spawn_foe(int i, int edge) {
	int w = field_w() - 2;
	g.foes[i][1] = 1 + (int)rnd((unsigned)g.rows - 2);
	if (edge)
		g.foes[i][0] = FOE_SPEED[i] > 0 ? Q : w * Q + Q - 1;
	else
		g.foes[i][0] = (1 + (int)rnd((unsigned)w)) * Q;
}

// fit puts what the field lost in a resize back inside it
static void fit(void) {
	if (!playable())
		return;
	clamp_player();
	for (int i = 0; i < DOTS; i++)
		if (!inside(g.dots[i][0], g.dots[i][1]))
			place_dot(i);
	for (int i = 0; i < FOES; i++)
		if (!inside(g.foes[i][0] / Q, g.foes[i][1]))
			spawn_foe(i, 0);
}

static void resize(int cols, int rows) {
	lxt_cell *c = realloc(g.cells, (size_t)(cols > 0 ? cols : 1) * (size_t)(rows > 0 ? rows : 1) * sizeof *c);
	if (!c) {
		note("out of memory for %dx%d", cols, rows);
		return;
	}
	g.cells = c, g.cols = cols, g.rows = rows;
	fit();
}

// step moves the player by the keys in held: up 0x11, down 0x22, left 0x44, right 0x88
static void step(unsigned held, int sx, int sy) {
	if (!playable())
		return;
	g.px += ((held & 0x88) != 0) * sx - ((held & 0x44) != 0) * sx;
	g.py += ((held & 0x22) != 0) * sy - ((held & 0x11) != 0) * sy;
	clamp_player();
}

// move_bit is a movement key's bit: the arrows up, down, left and right, then w, s, a and d
static int move_bit(const lxt_event *e) {
	const char *wasd = "wsad", *at = e->rune > 0 && e->rune < 0x80 ? strchr(wasd, (int)e->rune) : NULL;
	if (e->key >= LXT_KEY_UP && e->key <= LXT_KEY_RIGHT)
		return e->key - LXT_KEY_UP;
	return e->key == LXT_KEY_RUNE && at ? 4 + (int)(at - wasd) : -1;
}

static void suspend(void) {
	if (check(lxt_suspend(g.t), "suspend") == LXT_OK)
		note("suspend: back");
}

// fork_child forks a child that asks the library for the size and exits with
// what it returned, and waits two seconds for it, killing it should it hang
static void fork_child(void) {
#ifdef _WIN32
	note("fork: none on Windows");
#else
	int st = 0, ended = 0, rc;
	pid_t pid = fork();
	if (pid == 0) {
		int cols, rows;
		_exit(lxt_size(g.t, &cols, &rows) & 0xff);
	}
	for (int i = 0; i < 200 && pid > 0 && !ended; i++)
		poll(NULL, 0, 10), ended = waitpid(pid, &st, WNOHANG) == pid;
	rc = WEXITSTATUS(st) > 127 ? WEXITSTATUS(st) - 256 : WEXITSTATUS(st); // the exit status, a byte
	if (pid < 0)
		note("fork: %s", strerror(errno));
	else if (!ended)
		kill(pid, SIGKILL), waitpid(pid, &st, 0), note("fork: the child hung and was killed");
	else if (WIFSIGNALED(st))
		note("fork: the child died of signal %d", WTERMSIG(st));
	else
		note("fork: child's size returned %d %s", rc, NAME(CODES, -rc));
#endif
}

static void command(const lxt_event *e) {
	if (e->key == LXT_KEY_ESCAPE)
		g.quit = 1;
	if (e->key == LXT_KEY_CTRL_Z)
		suspend();
	if (e->key != LXT_KEY_RUNE)
		return;
	switch (e->rune) {
	case 'q': g.quit = 1; break;
	case 'r':
		g.want = !g.want;
		snprintf(g.keys, sizeof g.keys, "asking for %s", g.want ? "releases" : "presses");
		check(g.want ? lxt_set_key_report(g.t, LXT_KEY_REPORT_RELEASES, LXT_KEY_SOURCE_CONSOLE | LXT_KEY_SOURCE_PROTOCOL)
		             : lxt_set_key_report(g.t, LXT_KEY_REPORT_PRESSES, 0),
		      "set_key_report");
		break;
	case 'm': check(lxt_set_mouse(g.t, MOUSE_MODES[g.mouse = (g.mouse + 1) % 4]), "set_mouse"); break;
	case 'v': check(lxt_set_paste(g.t, g.paste = !g.paste), "set_paste"); break;
	case 'f':
		check(lxt_set_focus(g.t, g.focus = !g.focus), "set_focus");
		g.focused = g.focus ? "on" : "off";
		break;
	case 'c': check(lxt_show_cursor(g.t, g.cursor = !g.cursor), "show_cursor"); break;
	case 'S': check(lxt_sync(g.t), "sync"); break;
	case 't': g.stress_until = now_ns() + 3 * SEC; break;
	case 'z': suspend(); break;
	case 'u': g.runes = !g.runes; break;
	case 'e':
		lxt_emergency_reset();
		exit(3);
	case 'k': fork_child(); break;
	}
}

// mouse scrolls the log by the wheel, one line a step, and marks a click
static void mouse(const lxt_event *e) {
	int most = g.count > SHOWN ? g.count - SHOWN : 0, up = g.scroll + 1 + (g.scroll == 0); // past its own line
	if (e->mouse_button == LXT_MOUSE_BTN_WHEEL_UP)
		g.scroll = up < most ? up : most;
	if (e->mouse_button == LXT_MOUSE_BTN_WHEEL_DOWN && g.scroll > 0)
		g.scroll--;
	if ((e->mouse_action == LXT_MOUSE_ACTION_PRESS || e->mouse_action == LXT_MOUSE_ACTION_DRAG) &&
	    e->mouse_button >= LXT_MOUSE_BTN_LEFT && e->mouse_button <= LXT_MOUSE_BTN_RIGHT && inside(e->x, e->y))
		g.mark[0] = e->x, g.mark[1] = e->y;
}

// handle logs an event, a wheel step only at the log's end, and acts on it
static void handle(const lxt_event *e) {
	char s[LINE];
	int wheel = e->type == LXT_EVENT_MOUSE &&
	            (e->mouse_button == LXT_MOUSE_BTN_WHEEL_UP || e->mouse_button == LXT_MOUSE_BTN_WHEEL_DOWN);
	describe(e, s, sizeof s);
	if (!wheel || g.scroll == 0)
		add_line(s);
	switch (e->type) {
	case LXT_EVENT_RESIZE:
		g.resizes++;
		resize(e->x, e->y);
		break;
	case LXT_EVENT_KEY_REPORT:
		g.releases = e->report == LXT_KEY_REPORT_RELEASES, g.held = 0;
		snprintf(g.keys, sizeof g.keys, "%s%s%s", g.releases ? "releases" : "presses", e->source ? " from " : "",
		         e->source ? NAME(SOURCES, e->source) : "");
		break;
	case LXT_EVENT_FOCUS: g.focused = e->flags & LXT_FLAG_FOCUSED ? "in" : "out"; break;
	case LXT_EVENT_MOUSE: mouse(e); break;
	case LXT_EVENT_ERROR:
		snprintf(g.err, sizeof g.err, "%s", e->text ? e->text : "");
		g.quit = 1;
		break;
	case LXT_EVENT_CLOSED: g.quit = 1; break;
	case LXT_EVENT_KEY: {
		int bit = move_bit(e);
		if (bit < 0 && e->action == LXT_KEY_PRESS)
			command(e);
		else if (bit >= 0 && g.releases && e->action != LXT_KEY_REPEAT)
			g.held = e->action == LXT_KEY_PRESS ? g.held | 1u << bit : g.held & ~(1u << bit);
		else if (bit >= 0 && !g.releases && e->action != LXT_KEY_RELEASE)
			step(1u << bit, Q, Q);
	}
	}
}

// update moves what moves a frame: the keys held, the foes, and what touches
static void update(void) {
	if (!playable())
		return;
	if (g.releases)
		step(g.held, STEP_X, STEP_Y);
	int x = g.px / Q, y = g.py / Q;
	for (int i = 0; i < DOTS; i++)
		if (g.dots[i][0] == x && g.dots[i][1] == y)
			g.score++, place_dot(i);
	for (int i = 0; i < FOES; i++) {
		g.foes[i][0] += FOE_SPEED[i];
		if (!inside(g.foes[i][0] / Q, g.foes[i][1]))
			spawn_foe(i, 1);
		if (g.foes[i][0] / Q == x && g.foes[i][1] == y)
			g.score = 0, g.hits++, spawn_foe(i, 1);
	}
}

static void put(int x, int y, uint32_t r, const uint8_t *fg, uint16_t attrs) {
	if (x < 0 || y < 0 || x >= g.cols || y >= g.rows)
		return;
	lxt_cell *c = &g.cells[y * g.cols + x];
	c->rune = r, c->attrs = attrs;
	memcpy(c->fg, fg, 3);
}

// text draws ASCII, anything else as '?', and returns the column after it
static int text(int x, int y, const char *s, const uint8_t *fg, uint16_t attrs) {
	for (; *s; s++, x++)
		put(x, y, *s >= 0x20 && *s < 0x7f ? (uint32_t)*s : '?', fg, attrs);
	return x;
}

// row draws a line of the panel, formatted
static void row(int y, const uint8_t *fg, const char *fmt, ...) {
	char s[LINE + 32];
	va_list ap;
	va_start(ap, fmt);
	vsnprintf(s, sizeof s, fmt, ap);
	va_end(ap);
	text(g.cols > PANEL ? g.cols - PANEL + 1 : 1, y, s, fg, 0);
}

static int tri(unsigned v) { return (v & 511) < 256 ? (int)(v & 511) : 511 - (int)(v & 511); }

static void draw(int stress) {
	for (int y = 0; y < g.rows; y++)
		for (int x = 0; x < g.cols; x++) {
			lxt_cell *c = &g.cells[y * g.cols + x];
			unsigned u = (unsigned)x, v = (unsigned)y;
			*c = (lxt_cell){' ', {TEXT[0], TEXT[1], TEXT[2]}, {BG[0], BG[1], BG[2]}, 0};
			if (stress) // every cell another color each frame
				c->bg[0] = (uint8_t)tri(u * 4 + g.phase * 6), c->bg[1] = (uint8_t)(tri(v * 8 + g.phase * 4) / 3),
				c->bg[2] = (uint8_t)(40 + tri((u + v) * 3 + g.phase * 2) / 4);
		}
	int w = field_w(), x = (w > 0 ? w : 0) + 1;
	if (playable()) {
		for (int i = 1; i < w - 1; i++)
			put(i, 0, 0x2500, EDGE, 0), put(i, g.rows - 1, 0x2500, EDGE, 0);
		for (int i = 1; i < g.rows - 1; i++)
			put(0, i, 0x2502, EDGE, 0), put(w - 1, i, 0x2502, EDGE, 0);
		put(0, 0, 0x250C, EDGE, 0), put(w - 1, 0, 0x2510, EDGE, 0);
		put(0, g.rows - 1, 0x2514, EDGE, 0), put(w - 1, g.rows - 1, 0x2518, EDGE, 0);
		for (int i = 0; i < DOTS; i++)
			put(g.dots[i][0], g.dots[i][1], 0x2022, DOT, 0);
		for (int i = 0; i < FOES; i++)
			put(g.foes[i][0] / Q, g.foes[i][1], 0x25A0, FOE, 0);
		if (inside(g.mark[0], g.mark[1]))
			put(g.mark[0], g.mark[1], '+', MARK, LXT_ATTR_BOLD);
		put(g.px / Q, g.py / Q, '@', PLAYER, LXT_ATTR_BOLD);
	}

	char s[16];
	text(x, 0, "lxt-play C", HEAD, LXT_ATTR_BOLD);
	row(1, TEXT, "size %dx%d  color %s", g.cols, g.rows, NAME(COLORS, g.color));
	row(2, TEXT, "keys %s", g.keys);
	row(3, TEXT, "mouse %s  paste %s  focus %s", MOUSE_NAMES[g.mouse], g.paste ? "on" : "off", g.focused);
	row(4, TEXT, "fps %d  flushed %llu%s", g.fps, g.frames, stress ? "  stress" : "");
	row(5, TEXT, "blocked %.1f ms  peak %.1f ms", (double)g.blocked / 1e6, (double)g.peak / 1e6);
	row(6, TEXT, "resizes %d  hook calls %ld", g.resizes, hook_calls());
	row(7, TEXT, "score %d  hits %d  cursor %s", g.score, g.hits, g.cursor ? "on" : "off");
	row(8, HEAD, g.scroll > 0 ? "events back %d" : "events", g.scroll);
	for (int i = 0, age; i < SHOWN; i++)
		if ((age = g.scroll + SHOWN - 1 - i) < g.count)
			text(x, 9 + i, g.lines[(g.head - age + KEPT) % KEPT], TEXT, 0);
	int end;
	if (g.runes) {
		end = text(x, 21, "runes", TEXT, 0);
		for (size_t i = 0; i < sizeof TEST_RUNES / sizeof *TEST_RUNES; i++) {
			snprintf(s, sizeof s, " %X:", (unsigned)TEST_RUNES[i]);
			end = text(end, 21, s, TEXT, 0);
			put(end++, 21, (uint32_t)lxt_cell_rune(TEST_RUNES[i]), TEXT, LXT_ATTR_REVERSE);
		}
		end = text(x, 22, "attrs", TEXT, 0);
		for (size_t i = 0; i < sizeof SAMPLES / sizeof *SAMPLES; i++) {
			end = text(end, 22, " ", TEXT, 0);
			end = text(end, 22, SAMPLES[i].name, SAMPLES[i].attrs & LXT_ATTR_FG256 ? PAL : TEXT, SAMPLES[i].attrs);
		}
	} else {
		row(21, DIM, "q quit  r keys  m mouse  v paste  f focus");
		row(22, DIM, "c cursor  S sync  t stress  z suspend");
	}
	row(23, DIM, "u runes  e crash  k fork  arrows/wasd");
}

// frame moves the game a frame, draws it and hands it over, and keeps the counts
static void frame(int64_t now, int stress) {
	update();
	draw(stress);
	lxt_flush(g.t, g.cells, g.cols, g.rows);
	if (g.cursor && playable())
		lxt_move_cursor(g.t, g.px / Q, g.py / Q);
	g.frames++, g.second_frames++;
	g.blocked = lxt_blocked_ns(g.t);
	g.peak_now = g.blocked > g.peak_now ? g.blocked : g.peak_now;
	if (now - g.second >= SEC) {
		g.fps = (int)(g.second_frames * SEC / (unsigned long long)(now - g.second));
		g.peak = g.peak_now, g.peak_now = 0, g.second_frames = 0, g.second = now;
	}
	if (stress)
		g.stress_frames++, g.phase++;
	else if (g.stress_frames)
		note("stress: %llu frames in 3 s", g.stress_frames), g.stress_frames = 0;
}

static int usage(void) {
	fprintf(stderr, "usage: lxt-play [--mode=detect|256|true|16|none] [--fps=N]\n");
	return 2;
}

int main(int argc, char **argv) {
	int mode = -1, fps = 60;
	for (int i = 1; i < argc; i++) {
		const char *a = argv[i], *names[] = {"detect", "256", "true", "16", "none"}; // detect, then LXT_COLOR_MODE_*
		int m = 0;
		if (strncmp(a, "--fps=", 6) == 0 && (fps = atoi(a + 6)) >= 1 && fps <= 1000)
			continue;
		while (strncmp(a, "--mode=", 7) == 0 && m < 5 && strcmp(a + 7, names[m]) != 0)
			m++;
		if (strncmp(a, "--mode=", 7) != 0 || m == 5)
			return usage();
		mode = m - 1;
	}

	g.t = lxt_new(mode);
	if (!g.t) {
		fprintf(stderr, "lxt-play: no terminal\n");
		return 1;
	}
	lxt_on_resize(g.t, hooked, NULL); // before init, so no resize goes uncounted
	fflush(stdout);
	if (lxt_init(g.t) != LXT_OK) {
		fprintf(stderr, "lxt-play: %s\n", lxt_error(g.t));
		lxt_free(g.t);
		return 1;
	}
	int cols = 0, rows = 0;
	lxt_size(g.t, &cols, &rows);
	g.color = lxt_color_mode(g.t), g.rng = 0x9E3779B9u, g.focused = "off";
	snprintf(g.keys, sizeof g.keys, "presses");
	g.px = (cols - PANEL) / 2 * Q, g.py = rows / 2 * Q;
	resize(cols, rows); // places the dots and foes, all at 0, off the field

	intptr_t ready = lxt_ready(g.t);
	if (ready < 0)
		g.quit = 1, snprintf(g.err, sizeof g.err, "ready: %s", lxt_error(g.t));
	int64_t period = SEC / fps, now = now_ns(), next = now;
	g.second = now;
	lxt_event ev[64];
	while (!g.quit) {
		now = now_ns();
		int stress = now < g.stress_until;
		if (!stress && next > now) { // wait for events until the frame is due
#ifdef _WIN32
			WaitForSingleObject((HANDLE)ready, (DWORD)((next - now + 999999) / 1000000));
#else
			struct pollfd p = {(int)ready, POLLIN, 0};
			poll(&p, 1, (int)((next - now + 999999) / 1000000));
#endif
		}
		for (int n = 1; n > 0 && !g.quit;) {
			n = lxt_poll(g.t, ev, 64, 0);
			for (int i = 0; i < n; i++)
				handle(&ev[i]);
			if (n < 0)
				g.quit = 1, snprintf(g.err, sizeof g.err, "poll: %s", lxt_error(g.t));
		}
		now = now_ns();
		if (!g.quit && (stress || now >= next)) {
			frame(now, stress);
			next = !stress && next + period > now ? next + period : now + period;
		}
	}

	lxt_fini(g.t);
	printf("lxt-play C: %llu frames, %d resizes, %ld hook calls\n", g.frames, g.resizes, hook_calls());
	lxt_free(g.t);
	free(g.cells);
	if (g.err[0]) {
		fprintf(stderr, "lxt-play: %s\n", g.err);
		return 1;
	}
	return 0;
}
