// The library on a pseudo-terminal, the parent playing the terminal: the child draws a
// frame with a cluster and a plane, names the window, copies and rings, reads a key,
// is told the terminal's background, follows a resize through the hook and the queue, watches the ready descriptor, takes a
// kill itself or as an event, restores the screen, and calls from three threads at once.
// It runs this program again, as the library refuses a forked child. --guard PATH has one
// under a shell die of a SIGKILL instead, lxt-guard at PATH its guard.
#define _DEFAULT_SOURCE
#define _DARWIN_C_SOURCE
#include <errno.h>
#include <poll.h>
#include <pthread.h>
#include <signal.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/wait.h>
#include <termios.h>
#include <time.h>
#include <unistd.h>
#if defined(__linux__)
#include <pty.h>
#elif defined(__APPLE__)
#include <util.h>
#else
#include <libutil.h>
#endif
#include "lxt.h"

static int out = -1; // the child's report to the parent

static void say(const char *fmt, ...) {
	char b[512];
	va_list ap;
	va_start(ap, fmt);
	int n = vsnprintf(b, sizeof b, fmt, ap);
	va_end(ap);
	if (write(out, b, (size_t)n) < 0)
		_exit(3);
}

#define REQUIRE(c, ...)          \
	do {                         \
		if (!(c)) {              \
			say("fail " __VA_ARGS__); \
			_exit(1);            \
		}                        \
	} while (0)

static volatile int seen_cols, seen_rows;

static void hook(void *ctx, int cols, int rows) {
	(void)ctx;
	seen_cols = cols;
	seen_rows = rows;
}

static volatile sig_atomic_t kills; // the SIGTERMs the program's own handler took

static void killed(int sig) {
	(void)sig;
	kills++;
}

// next is the first event of type within ten seconds
static lxt_event next(lxt_terminal *t, int type) {
	lxt_event ev[8];
	for (int tries = 0; tries < 100; tries++) {
		int n = lxt_poll(t, ev, 8, 100000000);
		REQUIRE(n >= 0, "poll: %d %s\n", n, lxt_error(t));
		for (int i = 0; i < n; i++)
			if (ev[i].type == type)
				return ev[i];
	}
	say("fail no event of type %d\n", type);
	_exit(1);
}

// A round's three threads wait at the gate until all are made, so their calls race
static pthread_mutex_t gate_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t gate_cv = PTHREAD_COND_INITIALIZER;
static int gate_in, gate_round;

static void gate(void) {
	pthread_mutex_lock(&gate_mu);
	int round = gate_round;
	if (++gate_in == 3) {
		gate_in = 0;
		gate_round++;
		pthread_cond_broadcast(&gate_cv);
	}
	while (round == gate_round)
		pthread_cond_wait(&gate_cv, &gate_mu);
	pthread_mutex_unlock(&gate_mu);
}

static lxt_cell frame[80 * 24];
static lxt_extra plane[80 * 24];

static void *drawing(void *t) {
	gate();
	lxt_init(t);
	for (int i = 0; i < 20; i++) {
		lxt_set_cluster(t, LXT_CLUSTER_FIRST + i % 3, "e\xcc\x81", i % 4 ? 3 : 1);
		lxt_set_link(t, 1 + i % 5, "u:drawn", 2 + i % 6);
		lxt_flush_extras(t, frame, i % 5 ? plane : NULL, 80, 24);
		lxt_show_cursor(t, i % 2);
		lxt_move_cursor(t, i, 0);
		lxt_set_cursor_shape(t, i % 9);
		lxt_set_cursor_color(t, i, i % 3);
	}
	lxt_set_title(t, "drawn", 5);
	lxt_copy(t, LXT_SELECTION_CLIPBOARD, "drawn", 5);
	lxt_bell(t);
	lxt_ask_colors(t, (int[]){1, LXT_COLOR_BACKGROUND}, 2);
	return NULL;
}

// A suspend here is refused, the child leading its session, once the screen is left
static void *stopping(void *t) {
	gate();
	lxt_init(t);
	lxt_flush_extras(t, frame, plane, 80, 24);
	lxt_set_mouse(t, LXT_MOUSE_MODE_CLICK);
	lxt_suspend(t);
	lxt_set_mouse(t, LXT_MOUSE_MODE_NONE);
	return NULL;
}

static long pause_ns; // how long the round's finish waits after the gate

static void *finishing(void *t) {
	gate();
	nanosleep(&(struct timespec){0, pause_ns}, NULL);
	lxt_fini(t);
	return NULL;
}

// same is whether a and b are one mode; a BSD kernel sets PENDIN itself as a tty
// goes canonical again, until the next read
static int same(const struct termios *a, const struct termios *b) {
	return a->c_iflag == b->c_iflag && a->c_oflag == b->c_oflag && a->c_cflag == b->c_cflag &&
	       (a->c_lflag & ~(tcflag_t)PENDIN) == (b->c_lflag & ~(tcflag_t)PENDIN);
}

static int child(void) {
	setenv("TERM", "xterm-256color", 1);
	struct termios found, now;
	REQUIRE(tcgetattr(0, &found) == 0, "tcgetattr\n");
	struct sigaction sa = {.sa_handler = killed, .sa_flags = SA_ONSTACK};
	REQUIRE(sigaction(SIGTERM, &sa, NULL) == 0, "sigaction\n");
	lxt_terminal *t = lxt_new(LXT_COLOR_MODE_TRUE_COLOR);
	REQUIRE(t && lxt_init(t) == LXT_OK, "init: %s\n", lxt_error(t));
	REQUIRE(lxt_on_resize(t, hook, NULL) == LXT_OK, "hook\n");

	int cols = 0, rows = 0;
	REQUIRE(lxt_size(t, &cols, &rows) == LXT_OK && cols == 80 && rows == 24, "size %dx%d\n", cols, rows);
	static lxt_cell cells[80 * 24];
	for (int i = 0; i < cols * rows; i++)
		cells[i] = (lxt_cell){' ', {200, 200, 200}, {0, 0, 0}, 0};
	cells[0].rune = 'X';
	static lxt_extra extras[80 * 24];
	cells[1].rune = LXT_CLUSTER_FIRST;
	cells[2].attrs = LXT_ATTR_UNDERLINE;
	extras[2] = (lxt_extra){0, {1, 2, 3}, LXT_UNDER_RGB};
	extras[3].link = 7;
	REQUIRE(lxt_set_cluster(t, LXT_CLUSTER_FIRST, "e\xcc\x81", 3) == 1 && lxt_set_link(t, 7, "u:7", 3) == 1, "names\n");
	static char longer[(512 << 10) + 1]; // than a terminal is sent
	REQUIRE(lxt_copy(t, LXT_SELECTION_CLIPBOARD, longer, sizeof longer) == 0, "a copy past 512 KiB went\n");
	REQUIRE(lxt_set_title(t, "a\x1b title", 8) == LXT_OK && lxt_copy(t, LXT_SELECTION_PRIMARY, "hi", 2) == 1 &&
	            lxt_bell(t) == LXT_OK && lxt_set_cursor_shape(t, LXT_CURSOR_BAR) == LXT_OK && lxt_show_cursor(t, 1) == LXT_OK &&
	            lxt_set_cursor_color(t, 0xff8000, 1) == LXT_OK,
	        "title, copy, bell and cursor\n");
	REQUIRE(lxt_flush_extras(t, cells, extras, cols, rows) == LXT_OK, "flush\n");
	uint32_t rgb = 0;
	REQUIRE(lxt_ask_colors(t, (int[]){1, LXT_COLOR_BACKGROUND}, 2) == LXT_OK, "ask_colors: %s\n", lxt_error(t));
	next(t, LXT_EVENT_COLORS); // the terminal has the second alone
	REQUIRE(lxt_color(t, LXT_COLOR_BACKGROUND, &rgb) == 1 && rgb == 0xfffff0, "the background is %06x\n", (unsigned)rgb);
	REQUIRE(lxt_color(t, 1, &rgb) == 0, "a color never answered is %06x\n", (unsigned)rgb);
	say("drawn\n");

	lxt_event ev = next(t, LXT_EVENT_KEY);
	REQUIRE(ev.key == LXT_KEY_RUNE && ev.rune == 'q' && ev.action == LXT_KEY_PRESS, "key %d %d\n", ev.key, ev.rune);
	say("key\n");

	ev = next(t, LXT_EVENT_RESIZE);
	REQUIRE(ev.x == 100 && ev.y == 30, "resize %dx%d\n", ev.x, ev.y);
	REQUIRE(seen_cols == 100 && seen_rows == 30, "hook saw %dx%d\n", seen_cols, seen_rows);
	// Keys in full from the terminal's bytes, a capital its letter with Shift
	REQUIRE(lxt_set_key_report(t, LXT_KEY_REPORT_FULL, 0) == LXT_OK, "set_key_report: %s\n", lxt_error(t));
	ev = next(t, LXT_EVENT_KEY_REPORT);
	REQUIRE(ev.report == LXT_KEY_REPORT_FULL && ev.source == 0, "report %d from %d\n", ev.report, ev.source);
	say("resized\n");

	struct pollfd pf = {(int)lxt_ready(t), POLLIN, 0};
	REQUIRE(pf.fd >= 0 && poll(&pf, 1, 10000) == 1, "ready never readable\n");
	lxt_event evs[8];
	REQUIRE(lxt_poll(t, evs, 8, 0) >= 1 && evs[0].rune == 'r', "ready: no key\n");
	REQUIRE(evs[0].shifted == 'R' && evs[0].mods == LXT_MOD_SHIFT && evs[0].report == LXT_KEY_REPORT_FULL &&
	            evs[0].text_len == 1 && evs[0].text[0] == 'R',
	        "in full: shifted %d mods %d report %d text %.*s\n", evs[0].shifted, evs[0].mods, evs[0].report,
	        (int)evs[0].text_len, evs[0].text);
	REQUIRE(poll(&pf, 1, 0) == 0, "ready still readable with nothing queued\n");
	say("ready\n");

	// Off, a kill is the program's own: the handler found at init runs
	REQUIRE(lxt_set_signals(t, 0) == LXT_OK, "set_signals: %s\n", lxt_error(t));
	say("own\n");
	for (int tries = 0; !kills && tries < 100; tries++)
		poll(NULL, 0, 100);
	REQUIRE(kills == 1, "the program's handler took %d kills\n", (int)kills);
	REQUIRE(lxt_fini(t) == LXT_OK, "fini\n");
	for (int i = 0; i < 3; i++)
		REQUIRE(lxt_poll(t, evs, 8, -1) == 1 && evs[0].type == LXT_EVENT_CLOSED, "no close at each poll after fini\n");
	REQUIRE(poll(&pf, 1, 0) == 1, "ready not readable with a close at every poll\n");
	lxt_free(t);

	// On, as a terminal starts: a kill is an event to end by, and the handler does
	// not run
	t = lxt_new(LXT_COLOR_MODE_TRUE_COLOR);
	REQUIRE(t && lxt_init(t) == LXT_OK, "init again: %s\n", lxt_error(t));
	say("again\n");
	next(t, LXT_EVENT_CLOSED);
	REQUIRE(kills == 1, "the handler ran with the signals taken\n");
	REQUIRE(lxt_fini(t) == LXT_OK, "fini\n");
	REQUIRE(lxt_poll(t, evs, 8, 0) == 1 && evs[0].type == LXT_EVENT_CLOSED, "no close after fini\n");
	lxt_free(t);

	// Two threads start a terminal, draw and stop it while a third finishes it,
	// later each round: whichever comes first, the terminal is left as found
	for (int i = 0; i < cols * rows; i++)
		frame[i] = (lxt_cell){i % 7 ? 'a' + i % 26 : LXT_CLUSTER_FIRST + i % 3, {200, 200, 200}, {0, 0, 0}, LXT_ATTR_UNDERLINE},
		plane[i] = (lxt_extra){i / 9 % 6, {i, 0, 0}, i % 3};
	for (int round = 0; round < 10; round++) {
		pause_ns = round * 100000L;
		t = lxt_new(LXT_COLOR_MODE_TRUE_COLOR);
		pthread_t th[3];
		void *(*calls[3])(void *) = {drawing, stopping, finishing};
		for (int k = 0; k < 3; k++)
			REQUIRE(pthread_create(&th[k], NULL, calls[k], t) == 0, "pthread_create\n");
		for (int k = 0; k < 3; k++)
			pthread_join(th[k], NULL);
		REQUIRE(lxt_fini(t) == LXT_OK, "fini after the threads\n");
		REQUIRE(tcgetattr(0, &now) == 0 && same(&now, &found), "round %d left lflag %#lx, found %#lx\n", round,
		        (unsigned long)now.c_lflag, (unsigned long)found.c_lflag);
		lxt_free(t);
	}
	say("done\n");
	return 0;
}

static char screen[1 << 20]; // what the child wrote, as far as it fits
static size_t got;

// take reads what the child wrote, keeps what fits and answers each request a
// terminal does, of its colors the background alone; false once there is nothing to read
static int take(int master) {
	static struct {
		const char *ask, *answer;
		int matched; // the bytes of it the reads so far end with
	} known[] = {{"\x1b[5n", "\x1b[0n", 0}, {"\x1b[c", "\x1b[?62c", 0}, {"\x1b]11;?\x1b\\", "\x1b]11;rgb:ffff/ffff/f0f0\x1b\\", 0}};
	char b[4096];
	ssize_t n = read(master, b, sizeof b);
	if (n <= 0)
		return 0;
	size_t room = sizeof screen - got - 1, keep = (size_t)n < room ? (size_t)n : room;
	memcpy(screen + got, b, keep);
	got += keep;
	screen[got] = 0;
	for (ssize_t i = 0; i < n; i++)
		for (size_t k = 0; k < sizeof known / sizeof *known; k++) {
			const char *ask = known[k].ask, *answer = known[k].answer;
			int m = known[k].matched;
			known[k].matched = m = b[i] == ask[m] ? m + 1 : b[i] == ask[0];
			if (!ask[m]) {
				known[k].matched = 0;
				if (write(master, answer, strlen(answer)) != (ssize_t)strlen(answer))
					return 0;
			}
		}
	return 1;
}

// The parent: a terminal that answers each step of the child's
static int parent(const char *self) {
	int rep[2];
	if (pipe(rep) != 0)
		return perror("pipe"), 1;
	struct winsize ws = {.ws_row = 24, .ws_col = 80};
	int master;
	pid_t pid = forkpty(&master, NULL, NULL, &ws);
	if (pid < 0)
		return perror("forkpty"), 1;
	if (pid == 0) {
		close(rep[0]);
		char fd[16];
		snprintf(fd, sizeof fd, "%d", rep[1]);
		execl(self, self, "--child", fd, (char *)NULL);
		_exit(2);
	}
	close(rep[1]);

	static char lines[4096];
	size_t have = 0;
	int step = 0;
	const char *steps[] = {"drawn\n", "key\n", "resized\n", "ready\n", "own\n", "again\n", "done\n"};
	const int last = sizeof steps / sizeof *steps;
	time_t deadline = time(NULL) + 30;
	int ended = 0; // the child closed its report
	while (step < last && !ended && time(NULL) < deadline) {
		struct pollfd pf[2] = {{master, POLLIN, 0}, {rep[0], POLLIN, 0}};
		if (poll(pf, 2, 200) < 0 && errno != EINTR)
			return perror("poll"), 1;
		if (pf[0].revents & POLLIN)
			take(master);
		if (pf[1].revents & (POLLIN | POLLHUP)) {
			ssize_t n = read(rep[0], lines + have, sizeof lines - have - 1);
			if (n > 0)
				have += (size_t)n;
			else
				ended = 1;
			lines[have] = 0;
		}
		if (strstr(lines, "fail")) {
			fprintf(stderr, "child: %s", strstr(lines, "fail"));
			return 1;
		}
		// Every step the child reported, one read may hold several. The frame is
		// on the screen before the size changes, as a frame held across a resize
		// is dropped for the next.
		while (step < last && strstr(lines, steps[step]) && (step != 0 || strchr(screen, 'X'))) {
			switch (step++) {
			case 0:
				if (write(master, "q", 1) != 1)
					return perror("write"), 1;
				break;
			case 1:
				ws.ws_col = 100, ws.ws_row = 30;
				if (ioctl(master, TIOCSWINSZ, &ws) != 0)
					return perror("TIOCSWINSZ"), 1;
				break;
			case 2:
				if (write(master, "R", 1) != 1)
					return perror("write"), 1;
				break;
			case 4:
			case 5:
				if (kill(pid, SIGTERM) != 0)
					return perror("kill"), 1;
				break;
			}
		}
	}
	for (time_t end = time(NULL) + 2; time(NULL) < end;) { // what the child wrote last
		struct pollfd pf = {master, POLLIN, 0};
		if (poll(&pf, 1, 100) < 1 || !take(master))
			break;
	}
	int status = 0;
	if (step < last) {
		kill(pid, SIGKILL);
		waitpid(pid, &status, 0);
		fprintf(stderr, "stopped before %s", steps[step]);
		return 1;
	}
	if (waitpid(pid, &status, 0) != pid || !WIFEXITED(status) || WEXITSTATUS(status) != 0)
		return fprintf(stderr, "child status %d\n", status), 1;
	// In order: the screen entered, each call's own, and what is given back as it is left; from
	// the top again at NULL, the cursor, which goes ahead of a frame over a millisecond behind it
	static const char *sent[] = {"\x1b[?1049h", "\x1b[22;0t\x1b]0;a title\x1b\\", "\x1b]52;p;aGk=\x1b\\\a", "e\xcc\x81",
	                             "\x1b[58:2::1:2:3", "\x1b]8;id=7;u:7\x1b\\", "\x1b[23;0t", "\x1b[0 q",
	                             "\x1b]112\x1b\\", "\x1b[?1049l", NULL, "\x1b[6 q", "\x1b]12;#ff8000\x1b\\", "\x1b[?25h", "\x1b[0 q"};
	char *left = strstr(screen, "\x1b[?1049l"); // the threads' terminals after it send cursors too
	if (left)
		left[8] = 0;
	const char *at = screen;
	for (size_t i = 0; i < sizeof sent / sizeof *sent; i++)
		if (!(at = sent[i] ? strstr(at, sent[i]) : screen))
			return fprintf(stderr, "^%s was not sent in its place, in %zu bytes\n", sent[i] + 1, got), 1;
	puts("ok");
	return 0;
}

// guarded is a program that dies of a SIGKILL, its modes on and its guard at path
static int guarded(const char *path) {
	out = 2;
	setenv("TERM", "xterm-256color", 1);
	lxt_terminal *t = lxt_new(LXT_COLOR_MODE_TRUE_COLOR);
	REQUIRE(lxt_guard(t, path) == LXT_OK && lxt_init(t) == LXT_OK, "guard and init: %s\n", lxt_error(t));
	REQUIRE(lxt_set_mouse(t, LXT_MOUSE_MODE_CLICK) == LXT_OK, "set_mouse: %s\n", lxt_error(t));
	lxt_event ev;
	REQUIRE(lxt_poll(t, &ev, 1, 200000000) == 0, "event %d %.*s\n", ev.type, (int)ev.text_len, ev.text);
	kill(getpid(), SIGKILL);
	return 1;
}

// guarding is the terminal and the shell of a guarded program: once it is dead they
// have the termios it found, its modes off and the main screen
static int guarding(const char *self, const char *path) {
	struct winsize ws = {.ws_row = 24, .ws_col = 80};
	struct termios found, now;
	int master;
	pid_t pid = forkpty(&master, NULL, NULL, &ws);
	if (pid < 0)
		return perror("forkpty"), 1;
	if (pid == 0) {
		execl("/bin/sh", "sh", "-c", "read go; \"$0\" --guarded \"$1\"; read line", self, path, (char *)NULL);
		_exit(2);
	}
	// The shell waits for a line, so the termios read here is the one the program finds
	int had = tcgetattr(master, &found) || write(master, "\n", 1) != 1;
	const char *left = NULL;
	for (time_t end = time(NULL) + 10; !left && time(NULL) < end;) {
		struct pollfd pf = {master, POLLIN, 0};
		if (poll(&pf, 1, 100) == 1 && !take(master))
			break;
		left = strstr(screen, "\x1b[?1000l") ? strstr(screen, "\x1b[?1049l") : NULL;
	}
	int has = tcgetattr(master, &now), status;
	kill(pid, SIGKILL);
	waitpid(pid, &status, 0);
	if (!left)
		return fprintf(stderr, "a killed program's modes stayed on: %s\n", screen), 1;
	if (had || has || !same(&found, &now))
		return fprintf(stderr, "left lflag %#lx, found %#lx\n", (unsigned long)now.c_lflag, (unsigned long)found.c_lflag), 1;
	puts("ok");
	return 0;
}

int main(int argc, char **argv) {
	if (argc == 3 && strcmp(argv[1], "--child") == 0) {
		out = atoi(argv[2]);
		return child();
	}
	if (argc == 3 && strcmp(argv[1], "--guarded") == 0)
		return guarded(argv[2]);
	if (argc == 3 && strcmp(argv[1], "--guard") == 0)
		return guarding(argv[0], argv[2]);
	return parent(argv[0]);
}
