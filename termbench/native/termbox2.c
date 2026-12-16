#define TB_IMPL
#define TB_OPT_ATTR_W 32
#include "harness.h"
#include <pty.h>
#include "termbox2.h"

typedef struct { uint32_t ch; uintattr_t fg, bg; } tbx;
static tbx *cells;

static uintattr_t tbcolor(const uint8_t *c, int pal, int tc) {
  uint8_t rgb[3];
  if (pal && tc) { pal_rgb(c[0], rgb); c = rgb; pal = 0; }
  uintattr_t v = pal ? c[0] : tc ? (uintattr_t)c[0] << 16 | c[1] << 8 | c[2] : 0;
  return v ? v : TB_HI_BLACK;  // 0 is the default color in termbox2
}

// a pty of the scene's size, whose writes the harness counts and drops
static int lib_init(scene *s) {
  setenv("TERM", "xterm-256color", 1);
  struct winsize ws = { .ws_row = s->h, .ws_col = s->w };
  int m, sl;
  if (openpty(&m, &sl, NULL, NULL, &ws)) return 1;
  g_sinkfd = sl;
  if (tb_init_rwfd(sl, sl) != TB_OK) return 1;
  if (tb_width() != s->w || tb_height() != s->h) { fprintf(stderr, "termbox2 sees %dx%d\n", tb_width(), tb_height()); return 1; }
  int tc = s->tc;
  tb_set_output_mode(tc ? TB_OUTPUT_TRUECOLOR : TB_OUTPUT_256);
  cells = malloc(s->nuniq * sizeof *cells);
  for (uint32_t i = 0; i < s->nuniq; i++) {
    tbcell *c = &s->uniq[i];
    uintattr_t a = 0;
    if (c->attrs & CA_BOLD) a |= TB_BOLD;
    if (c->attrs & CA_ITALIC) a |= TB_ITALIC;
    if (c->attrs & CA_UNDER) a |= TB_UNDERLINE;
    if (!tc && !((c->attrs & CA_FG256) && (c->attrs & CA_BG256))) { fprintf(stderr, "termbox2 256 takes palette frames\n"); return 1; }
    cells[i] = (tbx){ c->rune, tbcolor(c->fg, c->attrs & CA_FG256, tc) | a, tbcolor(c->bg, c->attrs & CA_BG256, tc) };
  }
  return 0;
}

// sets the cells that changed since the last frame; termbox2's back buffer keeps
// the rest and tb_present diffs it against its front buffer
static void lib_frame(scene *s, int i) {
  uint32_t *f = s->idx[i];
  for (int y = 0; y < s->h; y++) {
    if (row_same(s, f, y)) continue;
    for (int x = 0, o = y * s->w; x < s->w; x++)
      if (changed(f, o + x)) { tbx *c = &cells[f[o + x]]; tb_set_cell(x, y, c->ch, c->fg, c->bg); }
  }
  tb_present();
}

static void lib_fini(void) { tb_shutdown(); }
