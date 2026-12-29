// lxt.hpp over the library without a terminal: ownership, spans, the hook, errors
#include <array>
#include <chrono>
#include <cstdio>
#include <utility>
#include <vector>
#include "lxt.hpp"
#ifndef _WIN32
#include <unistd.h>
#endif

static int fails;
#define EXPECT(c)                                                        \
	do {                                                                 \
		if (!(c)) {                                                      \
			std::fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #c); \
			fails++;                                                     \
		}                                                                \
	} while (0)

int main() {
#ifndef _WIN32
	setsid(); // no controlling terminal, whoever runs the test
#endif
	static_assert(sizeof(lxt::Cell) == 12);
	EXPECT(lxt::cell_rune(U'a') == U'a');
	EXPECT(!lxt::Terminal(LXT_COLOR_MODE_NONE + 1).valid());

	lxt::Terminal t;
	EXPECT(t.valid());
	EXPECT(t.init() == LXT_EFAIL && !t.error().empty());

	std::vector<lxt::Cell> cells(4, lxt::Cell{' ', {0, 0, 0}, {0, 0, 0}, 0});
	EXPECT(t.flush(cells, 2, 2) == LXT_OK);
	EXPECT(t.flush(cells, 3, 2) == LXT_EINVAL); // more cells than the span holds
	std::vector<lxt::Extra> extras(4, lxt::Extra{7, {1, 2, 3}, LXT_UNDER_RGB});
	EXPECT(t.flush_extras(cells, extras, 2, 2) == LXT_OK && t.flush_extras(cells, {}, 2, 2) == LXT_OK);
	EXPECT(t.flush_extras(cells, std::span(extras).first(3), 2, 2) == LXT_EINVAL);
	EXPECT(t.set_cluster(LXT_CLUSTER_FIRST, "e\xcc\x81") && !t.set_cluster(LXT_CLUSTER_FIRST, {}) && !t.set_cluster('e', "e"));
	EXPECT(t.set_link(7, "u:7") && !t.set_link(7, {}) && !t.set_link(0, "u:7"));

	EXPECT(t.set_cursor_shape(LXT_CURSOR_BAR) == LXT_OK && t.set_cursor_shape(LXT_CURSOR_HOLLOW + 1) == LXT_EINVAL);
	EXPECT(t.set_cursor_color(0xff8000) == LXT_OK && t.set_cursor_color(0, false) == LXT_OK);
	EXPECT(t.ask_colors(std::array{1, LXT_COLOR_BACKGROUND}) == LXT_OK && t.ask_colors(std::array{-1}) == LXT_EINVAL);
	EXPECT(!t.color(LXT_COLOR_BACKGROUND));
	EXPECT(t.set_title("title") == LXT_OK && t.set_title({}) == LXT_OK && t.bell() == LXT_OK);
	EXPECT(!t.copy(LXT_SELECTION_PRIMARY, "text") && !t.copy(-1, "text"));

	int calls = 0;
	EXPECT(t.on_resize([&calls](int, int) { calls++; }) == LXT_OK);
	EXPECT(t.on_resize(nullptr) == LXT_OK);

	std::array<lxt::Event, 4> events{};
	EXPECT(t.poll(events, std::chrono::milliseconds(1)) == 0);
	EXPECT(t.wake() == LXT_OK && t.poll(events) == 0);
	EXPECT(lxt::text(events[0]).empty());

	lxt::Terminal moved = std::move(t);
	EXPECT(moved.valid() && !t.valid());
	EXPECT(t.init() == LXT_EINVAL);
	if (fails)
		return 1;
	std::puts("ok");
	return 0;
}
