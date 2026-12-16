#include "harness.h"
#include <locale.h>
#include <notcurses/notcurses.h>

static struct notcurses *nc;
static struct ncplane *std_;
// the scene's distinct cells as notcurses takes them
static nccell *cells;

static int lib_init(scene *s) {
  setlocale(LC_ALL, "C.UTF-8");
  char buf[16];
  snprintf(buf, sizeof buf, "%d", s->h); setenv("LINES", buf, 1);
  snprintf(buf, sizeof buf, "%d", s->w); setenv("COLUMNS", buf, 1);
  setenv("TERM", "xterm-256color", 1);
  if (s->tc) setenv("COLORTERM", "truecolor", 1); else unsetenv("COLORTERM");
  FILE *fp = fopen("/dev/null", "w");
  g_sinkfd = fileno(fp);
  notcurses_options o = {0};
  o.flags = NCOPTION_SUPPRESS_BANNERS | NCOPTION_NO_WINCH_SIGHANDLER | NCOPTION_NO_QUIT_SIGHANDLERS | NCOPTION_INHIBIT_SETLOCALE;
  nc = notcurses_core_init(&o, fp);
  if (!nc) { fprintf(stderr, "notcurses_core_init failed\n"); return 1; }
  unsigned y, x;
  std_ = notcurses_stddim_yx(nc, &y, &x);
  if ((int)y != s->h || (int)x != s->w) { fprintf(stderr, "notcurses sees %ux%u\n", x, y); return 1; }
  if (!!notcurses_cantruecolor(nc) != s->tc) { fprintf(stderr, "notcurses truecolor %d\n", notcurses_cantruecolor(nc)); return 1; }
  cells = calloc(s->nuniq, sizeof *cells);
  for (uint32_t i = 0; i < s->nuniq; i++) {
    tbcell *c = &s->uniq[i];
    nccell cc = NCCELL_TRIVIAL_INITIALIZER, *n = &cc;
    char egc[5] = {0};
    utf8(c->rune, egc);
    if (c->attrs & CA_FG256) nccell_set_fg_palindex(n, c->fg[0]); else nccell_set_fg_rgb8(n, c->fg[0], c->fg[1], c->fg[2]);
    if (c->attrs & CA_BG256) nccell_set_bg_palindex(n, c->bg[0]); else nccell_set_bg_rgb8(n, c->bg[0], c->bg[1], c->bg[2]);
    unsigned st = 0;
    if (c->attrs & CA_BOLD) st |= NCSTYLE_BOLD;
    if (c->attrs & CA_ITALIC) st |= NCSTYLE_ITALIC;
    if (c->attrs & CA_UNDER) st |= NCSTYLE_UNDERLINE;
    nccell_init(&cells[i]);
    if (nccell_load(std_, &cells[i], egc) < 0) return 1;
    cells[i].channels = cc.channels; cells[i].stylemask = st;
  }
  return 0;
}

// puts the cells that changed since the last frame, as the tcell row does; the
// plane keeps the rest and notcurses diffs what it rasterizes against its last
// frame. putc_yx copies the cell's EGC, which is notcurses' own cost
static void lib_frame(scene *s, int i) {
  uint32_t *f = s->idx[i];
  for (int y = 0; y < s->h; y++) {
    if (row_same(s, f, y)) continue;
    for (int x = 0, o = y * s->w; x < s->w; x++)
      if (changed(f, o + x)) ncplane_putc_yx(std_, y, x, &cells[f[o + x]]);
  }
  notcurses_render(nc);
}

static void lib_fini(void) { notcurses_stop(nc); }
