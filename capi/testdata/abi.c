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

	lxt_event ev[4];
	EXPECT(lxt_poll(t, ev, 4, 0) == 0);
	EXPECT(lxt_poll(t, ev, 4, 1000000) == 0); // a millisecond passes with nothing
	EXPECT(lxt_poll(t, NULL, 4, 0) == LXT_EINVAL && lxt_poll(t, ev, 0, 0) == LXT_EINVAL);
	EXPECT(lxt_wake(t) == LXT_OK && lxt_poll(t, ev, 4, -1) == 0); // a wake ends a poll that would wait forever
	EXPECT(lxt_ready(t) >= 0);
	EXPECT(lxt_on_resize(t, NULL, NULL) == LXT_OK);

#ifndef _WIN32
	pid_t pid = fork();
	if (pid == 0) {
		int cols, rows;
		_exit(lxt_size(t, &cols, &rows) == LXT_EFORK && lxt_poll(t, ev, 4, -1) == LXT_EFORK &&
		              lxt_new(-1) == NULL && lxt_cell_rune('a') == LXT_EFORK
		          ? 0
		          : 1);
	}
	int status;
	EXPECT(pid > 0 && waitpid(pid, &status, 0) == pid && WIFEXITED(status) && WEXITSTATUS(status) == 0);
#endif

	EXPECT(lxt_fini(t) == LXT_OK && lxt_fini(t) == LXT_OK && lxt_init(t) == LXT_EFAIL);
	lxt_free(t);
	EXPECT(lxt_init(t) == LXT_EINVAL); // a freed handle names nothing

	if (fails)
		return 1;
	puts("ok");
	return 0;
}
