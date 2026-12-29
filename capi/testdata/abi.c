// The calls of lxt.h without a terminal: layout, arguments, errors, the queue, and
// a forked child refused at once
#include <stddef.h>
#include <stdio.h>
#include <string.h>
#include "lxt.h"
#ifndef _WIN32
#include <sys/wait.h>
#include <unistd.h>
#endif

static int fails;
#define EXPECT(c)                                                   \
	do {                                                            \
		if (!(c)) {                                                 \
			fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #c); \
			fails++;                                                \
		}                                                           \
	} while (0)

int main(void) {
#ifndef _WIN32
	setsid(); // no controlling terminal, whoever runs the test
#endif
	EXPECT(offsetof(lxt_cell, fg) == 4 && offsetof(lxt_cell, bg) == 7 && offsetof(lxt_cell, attrs) == 10);
	EXPECT(offsetof(lxt_extra, link) == 0 && offsetof(lxt_extra, under) == 4 && offsetof(lxt_extra, kind) == 7);
	EXPECT(lxt_abi() >> 16 == LXT_ABI_MAJOR);
	EXPECT(lxt_new(LXT_COLOR_MODE_NONE + 1) == NULL && lxt_new(-2) == NULL);
	EXPECT(lxt_init(NULL) == LXT_EINVAL && strcmp(lxt_error(NULL), "") != 0);
	EXPECT(lxt_cell_rune('a') == 'a' && lxt_cell_rune(0x0301) == 0xFFFD && lxt_cell_rune(0x1b) == ' ');

	lxt_terminal *t = lxt_new(-1);
	EXPECT(t != NULL);
	EXPECT(strcmp(lxt_error(t), "") == 0);
	EXPECT(lxt_init(t) == LXT_EFAIL && strlen(lxt_error(t)) > 0); // stdio and the session have no terminal
	EXPECT(lxt_color_mode(t) >= 0 && lxt_color_mode(t) <= LXT_COLOR_MODE_NONE);

	lxt_cell cell = {'x', {1, 2, 3}, {4, 5, 6}, LXT_ATTR_BOLD};
	EXPECT(lxt_flush(t, &cell, 1, 1) == LXT_OK); // dropped, as before Init
	EXPECT(lxt_flush(t, NULL, 1, 1) == LXT_EINVAL && lxt_flush(t, &cell, -1, 1) == LXT_EINVAL);
	EXPECT(lxt_flush(t, &cell, 1 << 16, 1 << 16) == LXT_EINVAL);
	lxt_extra extra = {7, {1, 2, 3}, LXT_UNDER_RGB};
	EXPECT(lxt_flush_extras(t, &cell, &extra, 1, 1) == LXT_OK && lxt_flush_extras(t, &cell, NULL, 1, 1) == LXT_OK);
	EXPECT(lxt_flush_extras(t, NULL, &extra, 1, 1) == LXT_EINVAL && lxt_flush_extras(t, &cell, &extra, 1 << 16, 1 << 16) == LXT_EINVAL);
	EXPECT(lxt_set_cluster(t, LXT_CLUSTER_FIRST, "e\xcc\x81", 3) == 1 && lxt_set_cluster(t, LXT_CLUSTER_FIRST, NULL, 0) == 0);
	EXPECT(lxt_set_cluster(t, LXT_CLUSTER_FIRST + LXT_CLUSTER_MOST, "e", 1) == LXT_EINVAL && lxt_set_cluster(t, 'e', "e", 1) == LXT_EINVAL);
	EXPECT(lxt_set_cluster(t, LXT_CLUSTER_FIRST, NULL, 1) == LXT_EINVAL && lxt_set_cluster(t, LXT_CLUSTER_FIRST, "e", -1) == LXT_EINVAL);
	EXPECT(lxt_set_link(t, 0xffffffff, "u:", 2) == 1 && lxt_set_link(t, 0xffffffff, "", 0) == 0);
	EXPECT(lxt_set_link(t, 0, "u:", 2) == LXT_EINVAL && lxt_set_link(t, 1, NULL, 2) == LXT_EINVAL);

	EXPECT(lxt_set_cursor_shape(t, LXT_CURSOR_BAR) == LXT_OK && lxt_bell(t) == LXT_OK); // dropped as well
	EXPECT(lxt_set_cursor_shape(t, LXT_CURSOR_HOLLOW + 1) == LXT_EINVAL && lxt_set_cursor_shape(t, -1) == LXT_EINVAL);
	EXPECT(lxt_set_cursor_color(t, 0xff8000, 1) == LXT_OK && lxt_set_cursor_color(NULL, 0, 0) == LXT_EINVAL);
	int which[] = {0, 255, LXT_COLOR_FOREGROUND, LXT_COLOR_BACKGROUND}, past = LXT_COLOR_BACKGROUND + 1, under = -1;
	uint32_t rgb = 1;
	EXPECT(lxt_ask_colors(t, which, 4) == LXT_OK && lxt_ask_colors(t, NULL, 0) == LXT_OK); // dropped too
	EXPECT(lxt_ask_colors(t, &past, 1) == LXT_EINVAL && lxt_ask_colors(t, &under, 1) == LXT_EINVAL);
	EXPECT(lxt_ask_colors(t, NULL, 1) == LXT_EINVAL && lxt_ask_colors(t, which, -1) == LXT_EINVAL);
	EXPECT(lxt_color(t, LXT_COLOR_BACKGROUND, &rgb) == 0 && lxt_color(t, past, &rgb) == LXT_EINVAL && lxt_color(t, 0, NULL) == LXT_EINVAL);
	EXPECT(lxt_set_title(t, "t", 1) == LXT_OK && lxt_set_title(t, NULL, 0) == LXT_OK);
	EXPECT(lxt_set_title(t, NULL, 1) == LXT_EINVAL && lxt_set_title(t, "t", -1) == LXT_EINVAL);
	EXPECT(lxt_copy(t, LXT_SELECTION_PRIMARY, "t", 1) == 0 && lxt_copy(t, LXT_SELECTION_PRIMARY + 1, "t", 1) == LXT_EINVAL);
	EXPECT(lxt_copy(t, LXT_SELECTION_CLIPBOARD, NULL, 1) == LXT_EINVAL);

	lxt_event ev[4];
	EXPECT(lxt_poll(t, ev, 4, 0) == 0);
	EXPECT(lxt_poll(t, ev, 4, 1000000) == 0); // a millisecond passes with nothing
	EXPECT(lxt_poll(t, NULL, 4, 0) == LXT_EINVAL && lxt_poll(t, ev, 0, 0) == LXT_EINVAL);
	EXPECT(lxt_wake(t) == LXT_OK && lxt_poll(t, ev, 4, -1) == 0); // a wake ends a poll that would wait forever
	EXPECT(lxt_ready(t) >= 0);
	EXPECT(lxt_on_resize(t, NULL, NULL) == LXT_OK);
	EXPECT(lxt_guard(t, NULL) == LXT_EINVAL && lxt_guard(t, "lxt-guard") == LXT_EFAIL && strstr(lxt_error(t), "absolute"));

	// Text and fill draw in the caller's cells, cut to the region, with no terminal
	lxt_cell grid[4 * 2] = {{0}};
	lxt_region whole = {grid, 4, 2, 0, 0, 4, 2}, right = {grid, 4, 2, 2, 0, 2, 2};
	EXPECT(offsetof(lxt_region, cols) == sizeof(void *) && sizeof(lxt_region) == sizeof(void *) + 24);
	EXPECT(lxt_fill(&whole, 0, 0x102030, 0) == LXT_OK && grid[7].rune == ' ' && grid[7].bg[0] == 0x10 && grid[7].bg[2] == 0x30);
	EXPECT(lxt_text(&right, 1, 1, "h\xc3\xa9llo", 6, 0xffb000, 0, LXT_ATTR_BOLD | LXT_KEEP_BG) == 5);
	EXPECT(grid[7].rune == 'h' && grid[7].fg[0] == 0xff && grid[7].bg[2] == 0x30 && grid[7].attrs == LXT_ATTR_BOLD);
	EXPECT(grid[6].rune == ' ' && grid[3].rune == ' ');
	EXPECT(lxt_text(&whole, 0, 0, "x", 1, 196, 0, LXT_ATTR_FG256) == 1 && grid[0].fg[0] == 196 && grid[0].bg[0] == 0);
	EXPECT(lxt_text(NULL, 0, 0, "x", 1, 0, 0, 0) == LXT_EINVAL && lxt_fill(&whole, 0, 0, LXT_ATTR_WIDE) == LXT_EINVAL);

#ifndef _WIN32
	pid_t pid = fork();
	if (pid == 0) {
		int cols, rows;
		_exit(lxt_size(t, &cols, &rows) == LXT_EFORK && lxt_poll(t, ev, 4, -1) == LXT_EFORK &&
		              lxt_new(-1) == NULL && lxt_cell_rune('a') == LXT_EFORK && lxt_fill(&whole, 0, 0, 0) == LXT_EFORK &&
		              lxt_flush_extras(t, &cell, &extra, 1, 1) == LXT_EFORK && lxt_set_link(t, 1, "u:", 2) == LXT_EFORK
		          ? 0
		          : 1);
	}
	int status;
	EXPECT(pid > 0 && waitpid(pid, &status, 0) == pid && WIFEXITED(status) && WEXITSTATUS(status) == 0);
#endif

	EXPECT(lxt_fini(t) == LXT_OK && lxt_fini(t) == LXT_OK && lxt_init(t) == LXT_EFAIL);
	EXPECT(lxt_poll(t, ev, 4, -1) == 1 && ev[0].type == LXT_EVENT_CLOSED && lxt_poll(t, ev, 4, -1) == 1); // from then on
	lxt_free(t);
	EXPECT(lxt_init(t) == LXT_EINVAL); // a freed handle names nothing

	if (fails)
		return 1;
	puts("ok");
	return 0;
}
