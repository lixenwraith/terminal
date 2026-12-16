#define _XOPEN_SOURCE_EXTENDED 1
#include "harness.h"
#include <locale.h>
#include <wchar.h>
#include <ncursesw/curses.h>

typedef struct { int fg, bg; } ncpair;

// setpair sets c's pair as setcchar does, which cannot take c's own characters
static void setpair(cchar_t *c, int p) {
  c->ext_color = p;
  c->attr = (c->attr & ~A_COLOR) | COLOR_PAIR(p > 255 ? 255 : p);
}
static cchar_t *cells;  // each distinct cell, its pair set when pairs fit
static ncpair *colors;  // each distinct cell's colors, for alloc_pair when not
static int prealloc;
static cchar_t *run;

static int nccolor(const uint8_t *c, int pal, int direct) {
  uint8_t v[3];
  if (pal && direct) { pal_rgb(c[0], v); c = v; pal = 0; }
  return pal ? c[0] : c[0] << 16 | c[1] << 8 | c[2];
}

// pairs numbers each distinct fg and bg of the scene by init_extended_pair,
// once, when they fit in COLOR_PAIRS; it is 0 when they do not
static int pairs(scene *s) {
  uint32_t cap = 1;
  while (cap < s->nuniq * 2) cap <<= 1;
  uint64_t *tab = calloc(cap, 8);
  int *num = calloc(cap, sizeof(int)), n = 0, *of = malloc(s->nuniq * sizeof(int));
  for (uint32_t i = 0; i < s->nuniq; i++) {
    uint64_t k = (uint64_t)(uint32_t)colors[i].fg << 32 | (uint32_t)colors[i].bg, key = k + 1;
    uint32_t h = (uint32_t)(k * 0x9e3779b97f4a7c15ull >> 40) & (cap - 1);
    while (tab[h] && tab[h] != key) h = (h + 1) & (cap - 1);
    if (!tab[h]) { tab[h] = key; num[h] = ++n; }
    of[i] = num[h];
  }
  int fit = n < COLOR_PAIRS;
  for (uint32_t i = 0; fit && i < s->nuniq; i++) {
    init_extended_pair(of[i], colors[i].fg, colors[i].bg);
    setpair(&cells[i], of[i]);
  }
  free(tab); free(num); free(of);
  return fit;
}

// truecolor is ncurses' direct color (xterm-direct): color numbers are RGB and
// a cell names a pair, set up before timing when the scene's pairs fit
static int lib_init(scene *s) {
  setlocale(LC_ALL, "C.UTF-8");
  char buf[16];
  snprintf(buf, sizeof buf, "%d", s->h); setenv("LINES", buf, 1);
  snprintf(buf, sizeof buf, "%d", s->w); setenv("COLUMNS", buf, 1);
  FILE *out = fopen("/dev/null", "w"), *in = fopen("/dev/null", "r");
  g_sinkfd = fileno(out);
  int direct = s->tc;
  SCREEN *scr = newterm(direct ? "xterm-direct" : "xterm-256color", out, in);
  if (!scr) return 1;
  start_color();
  if (LINES != s->h || COLS != s->w) { fprintf(stderr, "ncurses sees %dx%d\n", COLS, LINES); return 1; }
  if (direct ? COLORS < 0x1000000 : COLORS < 256) { fprintf(stderr, "ncurses COLORS %d\n", COLORS); return 1; }
  cells = malloc(s->nuniq * sizeof *cells);
  colors = malloc(s->nuniq * sizeof *colors);
  run = malloc(s->w * sizeof *run);
  for (uint32_t i = 0; i < s->nuniq; i++) {
    tbcell *c = &s->uniq[i];
    if (!direct && !((c->attrs & CA_FG256) && (c->attrs & CA_BG256))) { fprintf(stderr, "ncurses 256 takes palette frames\n"); return 1; }
    wchar_t ch[2] = {c->rune, 0};
    attr_t a = (c->attrs & CA_BOLD ? A_BOLD : 0) | (c->attrs & CA_ITALIC ? A_ITALIC : 0) | (c->attrs & CA_UNDER ? A_UNDERLINE : 0);
    setcchar(&cells[i], ch, a, 0, NULL);
    colors[i] = (ncpair){nccolor(c->fg, c->attrs & CA_FG256, direct), nccolor(c->bg, c->attrs & CA_BG256, direct)};
  }
  prealloc = pairs(s);
  return 0;
}

// adds each run of cells that changed since the last frame; stdscr keeps the
// rest and doupdate diffs it against what it last sent
static void lib_frame(scene *s, int i) {
  uint32_t *f = s->idx[i];
  for (int y = 0; y < s->h; y++) {
    if (row_same(s, f, y)) continue;
    const uint32_t *r = f + y * s->w;
    int o = y * s->w;
    for (int x = 0; x < s->w;) {
      if (!changed(f, o + x)) { x++; continue; }
      int x0 = x, n = 0;
      do {
        if (prealloc) run[n++] = cells[r[x]];
        else {
          int p = alloc_pair(colors[r[x]].fg, colors[r[x]].bg);
          run[n] = cells[r[x]];
          setpair(&run[n++], p);
        }
        x++;
      } while (x < s->w && changed(f, o + x));
      mvadd_wchnstr(y, x0, run, n);
    }
  }
  refresh();
}

static void lib_fini(void) { endwin(); }
