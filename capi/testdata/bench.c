// bench.c, run by host.py --bench COLSxROWS: what a C program pays liblxt, in
// nanoseconds, a line each in LXT_REPORT, for what bench.go times of Go's own
// Flush: the boundary's share of what python/bench.py and js/bench.mjs report.
#define _POSIX_C_SOURCE 200809L
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

#include "lxt.h"

static lxt_terminal *t;
static lxt_cell *frames[2];
static lxt_region region;
static int cols, rows;

static int64_t now(void) {
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

static int order(const void *a, const void *b) {
	int64_t x = *(const int64_t *)a, y = *(const int64_t *)b;
	return (x > y) - (x < y);
}

static void idle(void) { lxt_flush(t, frames[1], cols, rows); }
static void call(void) { lxt_color_mode(t); }
static void text(void) { lxt_text(&region, 1, 1, "twenty runes of text", 20, 0xffb000, 0x101418, 0); }
static void fill(void) { lxt_fill(&region, 0xffb000, 0x101418, 0); }
static void cell(void) {
	volatile lxt_cell *c = &frames[0][7];
	c->rune = 0x41, c->fg[0] = 255, c->fg[1] = 176, c->fg[2] = 0, c->bg[0] = 16, c->bg[1] = 20, c->bg[2] = 24;
}

// each is the least of five runs' nanoseconds a call
static long long each(int n, void (*fn)(void)) {
	int64_t best = INT64_MAX;
	for (int run = 0; run < 5; run++) {
		int64_t start = now();
		for (int i = 0; i < n; i++)
			fn();
		int64_t took = (now() - start) / n;
		best = took < best ? took : best;
	}
	return best;
}

// scene is frame k of two that differ in every cell, the same in every language
static lxt_cell *scene(int k) {
	lxt_cell *cells = calloc((size_t)cols * (size_t)rows, sizeof *cells);
	for (int i = 0; cells && i < cols * rows; i++) {
		cells[i] = (lxt_cell){(uint32_t)(0x41 + (i + k) % 26),
		                      {(uint8_t)(i * 7 + k * 91), (uint8_t)(i * 13), (uint8_t)(i * 29)},
		                      {(uint8_t)(i * 3), (uint8_t)(k * 200 + i), 40},
		                      0};
	}
	return cells;
}

int main(void) {
	enum { N = 300 };
	static int64_t took[N];
	FILE *out = fopen(getenv("LXT_REPORT") ? getenv("LXT_REPORT") : "", "a");
	t = lxt_new(LXT_COLOR_MODE_TRUE_COLOR);
	if (!out || lxt_init(t) != LXT_OK || lxt_size(t, &cols, &rows) != LXT_OK)
		return fprintf(stderr, "bench: %s\n", out ? lxt_error(t) : "no LXT_REPORT"), 1;
	frames[0] = scene(0), frames[1] = scene(1);
	if (!frames[0] || !frames[1])
		return lxt_fini(t), 1;
	region = (lxt_region){frames[0], cols, rows, 0, 0, cols, rows};
	for (int i = 0; i < N + 20; i++) { // paced, so each frame finds the one before written
		int64_t start = now();
		lxt_flush(t, frames[i & 1], cols, rows);
		if (i >= 20)
			took[i - 20] = now() - start;
		nanosleep(&(struct timespec){0, 3000000}, NULL);
	}
	qsort(took, N, sizeof *took, order); // the median, as bench.go takes it
	fprintf(out, "frame %lld\nidle %lld\ncall %lld\n", (long long)took[N / 2], each(300, idle), each(1000000, call));
	fprintf(out, "text %lld\nfill %lld\ncell %lld\n", each(200000, text), each(5000, fill), each(1000000, cell));
	lxt_fini(t);
	lxt_free(t);
	return fclose(out) != 0;
}
