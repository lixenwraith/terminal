#include "harness.h"
#include <string>
#include <vector>
#include <ftxui/screen/screen.hpp>
#include <ftxui/screen/terminal.hpp>
#include <ftxui/screen/color.hpp>

using namespace ftxui;

static Screen *screen;
static std::vector<Cell> cells;
static std::string out;

static Color ftcolor(const uint8_t *c, bool pal) {
  return pal ? Color(Color::Palette256(c[0])) : Color::RGB(c[0], c[1], c[2]);
}

// a Screen at the scene's size; in 256 mode FTXUI reduces RGB itself
static int lib_init(scene *s) {
  Terminal::SetColorSupport(s->tc ? Terminal::Color::TrueColor : Terminal::Color::Palette256);
  screen = new Screen(Screen::Create(Dimension::Fixed(s->w), Dimension::Fixed(s->h)));
  cells.resize(s->nuniq);
  for (uint32_t i = 0; i < s->nuniq; i++) {
    tbcell *c = &s->uniq[i]; Cell &p = cells[i];
    char u8[5] = {0}; utf8(c->rune, u8);
    p.character = u8;
    p.foreground_color = ftcolor(c->fg, c->attrs & CA_FG256);
    p.background_color = ftcolor(c->bg, c->attrs & CA_BG256);
    p.bold = c->attrs & CA_BOLD; p.italic = c->attrs & CA_ITALIC; p.underlined = c->attrs & CA_UNDER;
  }
  out.reserve(1 << 20);
  return 0;
}

// sets the cells that changed and prints the screen as FTXUI's loop does: the
// cursor back to the top, then every cell (FTXUI keeps no last frame to diff)
static void lib_frame(scene *s, int i) {
  uint32_t *f = s->idx[i];
  for (int y = 0; y < s->h; y++) {
    if (row_same(s, f, y)) continue;
    for (int x = 0, o = y * s->w; x < s->w; x++)
      if (changed(f, o + x)) screen->CellAt(x, y) = cells[f[o + x]];
  }
  out.clear();
  screen->ResetPosition(out);
  screen->ToString(out);
  sink_bytes(out.data(), out.size());
}

static void lib_fini(void) {}
