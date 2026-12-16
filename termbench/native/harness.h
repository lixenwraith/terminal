// The loop of termbench encode's back to back rows for a C or C++ library: the
// scene's frames in the library's own form, 60 frames of warm-up, then runs of
// frames timed by the wall clock. The library writes to an fd whose writes are
// counted and dropped in the process, and every allocation is counted.
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include <sys/syscall.h>
#include <fcntl.h>
#ifdef __cplusplus
extern "C" {
#endif

// tbcell is terminal.Cell as termbench writes it
typedef struct { uint32_t rune; uint8_t fg[3], bg[3]; uint16_t attrs; } tbcell;
enum { CA_BOLD = 1, CA_DIM = 2, CA_ITALIC = 4, CA_UNDER = 8, CA_BLINK = 16, CA_REVERSE = 32, CA_FG256 = 64, CA_BG256 = 128 };

static int g_sinkfd = -1, g_recfd = -1;
// g_full hands the library every cell each frame, the diff left to it
static int g_full;
static uint64_t g_bytes, g_mallocs, g_allocb;

// write is interposed so a library that writes to the sink pays no system call
ssize_t write(int fd, const void *p, size_t n) {
  if (fd == g_sinkfd && fd >= 0) {
    g_bytes += n;
    if (g_recfd >= 0) syscall(SYS_write, g_recfd, p, n);
    return (ssize_t)n;
  }
  return syscall(SYS_write, fd, p, n);
}

// sink_bytes takes what a library hands back as a buffer instead of writing it
static void sink_bytes(const void *p, size_t n) {
  g_bytes += n;
  if (g_recfd >= 0) syscall(SYS_write, g_recfd, p, n);
}

extern void *__libc_malloc(size_t), *__libc_calloc(size_t, size_t), *__libc_realloc(void *, size_t);
extern void __libc_free(void *);
void *malloc(size_t n) { g_mallocs++; g_allocb += n; return __libc_malloc(n); }
void *calloc(size_t a, size_t b) { g_mallocs++; g_allocb += a * b; return __libc_calloc(a, b); }
void *realloc(void *p, size_t n) { g_mallocs++; g_allocb += n; return __libc_realloc(p, n); }
void free(void *p) { __libc_free(p); }

typedef struct {
  int w, h, nf;
  int tc;         // truecolor, else 256 colors
  tbcell *uniq;   // the scene's distinct cells
  uint32_t nuniq;
  uint32_t **idx; // each frame as indexes into uniq
} scene;

static int utf8(uint32_t r, char *b) {
  if (r < 0x80) { b[0] = r; return 1; }
  if (r < 0x800) { b[0] = 0xc0 | r >> 6; b[1] = 0x80 | (r & 63); return 2; }
  if (r < 0x10000) { b[0] = 0xe0 | r >> 12; b[1] = 0x80 | (r >> 6 & 63); b[2] = 0x80 | (r & 63); return 3; }
  b[0] = 0xf0 | r >> 18; b[1] = 0x80 | (r >> 12 & 63); b[2] = 0x80 | (r >> 6 & 63); b[3] = 0x80 | (r & 63); return 4;
}

// pal_rgb is xterm's color for a palette index, for a library whose truecolor
// output cannot also name palette colors
static void pal_rgb(uint8_t i, uint8_t *o) {
  static const uint8_t base[16][3] = {{0, 0, 0}, {205, 0, 0}, {0, 205, 0}, {205, 205, 0}, {0, 0, 238}, {205, 0, 205}, {0, 205, 205}, {229, 229, 229},
    {127, 127, 127}, {255, 0, 0}, {0, 255, 0}, {255, 255, 0}, {92, 92, 255}, {255, 0, 255}, {0, 255, 255}, {255, 255, 255}};
  static const uint8_t cube[6] = {0, 95, 135, 175, 215, 255};
  if (i < 16) memcpy(o, base[i], 3);
  else if (i < 232) { i -= 16; o[0] = cube[i / 36]; o[1] = cube[i / 6 % 6]; o[2] = cube[i % 6]; }
  else o[0] = o[1] = o[2] = 8 + 10 * (i - 232);
}

// prev is the frame last handed over; changed says whether cell i of frame f is
// handed over now, and takes it as handed
static uint32_t *prev;
static inline int changed(const uint32_t *f, int i) {
  if (!g_full && f[i] == prev[i]) return 0;
  prev[i] = f[i];
  return 1;
}
// row_same says row y of frame f has no cell to hand over
static inline int row_same(const scene *s, const uint32_t *f, int y) {
  return !g_full && !memcmp(f + y * s->w, prev + y * s->w, s->w * 4);
}

// The adapter's three calls
static int lib_init(scene *s);
static void lib_frame(scene *s, int i);
static void lib_fini(void);

static double now_ns(void) { struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); return t.tv_sec * 1e9 + t.tv_nsec; }
static int dcmp(const void *a, const void *b) { double x = *(const double *)a, y = *(const double *)b; return x < y ? -1 : x > y; }
static uint64_t hcell(const tbcell *c) {
  uint64_t h = 1469598103934665603ull;
  const uint8_t *p = (const uint8_t *)c;
  for (int i = 0; i < 12; i++) { h ^= p[i]; h *= 1099511628211ull; }
  return h;
}

// load reads frames as termbench writes them, each its width and height as two
// little-endian uint16 and then its cells, and interns the cells
static void load(scene *s, const char *path) {
  FILE *f = fopen(path, "rb");
  if (!f) { perror(path); exit(1); }
  uint32_t cap = 1 << 20, mask = cap - 1, ucap = 0, *tab = (uint32_t *)__libc_calloc(cap, 4);
  uint16_t dim[2];
  while (fread(dim, 2, 2, f) == 2) {
    s->w = dim[0]; s->h = dim[1];
    int n = s->w * s->h;
    tbcell *cells = (tbcell *)__libc_malloc(n * sizeof(tbcell));
    if (fread(cells, sizeof(tbcell), n, f) != (size_t)n) { fprintf(stderr, "short frame\n"); exit(1); }
    uint32_t *ix = (uint32_t *)__libc_malloc(n * 4);
    for (int i = 0; i < n; i++) {
      uint64_t h = hcell(&cells[i]) & mask;
      for (;; h = (h + 1) & mask) {
        if (!tab[h]) {
          if (s->nuniq == ucap) { ucap = ucap ? ucap * 2 : 1024; s->uniq = (tbcell *)__libc_realloc(s->uniq, ucap * sizeof(tbcell)); }
          s->uniq[s->nuniq] = cells[i];
          tab[h] = ++s->nuniq;
          break;
        }
        if (!memcmp(&s->uniq[tab[h] - 1], &cells[i], sizeof(tbcell))) break;
      }
      ix[i] = tab[h] - 1;
    }
    s->idx = (uint32_t **)__libc_realloc(s->idx, (s->nf + 1) * sizeof(*s->idx));
    s->idx[s->nf++] = ix;
    __libc_free(cells);
  }
  fclose(f);
  __libc_free(tab);
  if (!s->nf) { fprintf(stderr, "%s: no frames\n", path); exit(1); }
}

// mark ends a frame in a -rec stream, for termbench check
static void mark(void) {
  static const char m[] = "\x1b_TBF\x1b\\";
  if (g_recfd >= 0) syscall(SYS_write, g_recfd, m, sizeof m - 1);
}

int main(int argc, char **argv) {
  int frames = 600, runs = 7;
  const char *path = NULL, *rec = NULL;
  scene s = {0};
  s.tc = 1;
  for (int i = 1; i < argc; i++) {
    if (!strcmp(argv[i], "-frames") && i + 1 < argc) frames = atoi(argv[++i]);
    else if (!strcmp(argv[i], "-runs") && i + 1 < argc) runs = atoi(argv[++i]);
    else if (!strcmp(argv[i], "-mode") && i + 1 < argc) s.tc = !strcmp(argv[++i], "tc");
    else if (!strcmp(argv[i], "-rec") && i + 1 < argc) rec = argv[++i];
    else if (!strcmp(argv[i], "-full")) g_full = 1;
    else path = argv[i];
  }
  if (!path || frames < 1 || runs < 1) {
    fprintf(stderr, "usage: %s [-mode tc|256] [-full] [-frames n] [-runs n] [-rec out] frames\n", argv[0]);
    return 2;
  }
  load(&s, path);
  if (rec) g_recfd = open(rec, O_WRONLY | O_CREAT | O_TRUNC, 0644);
  prev = (uint32_t *)__libc_malloc(s.w * s.h * 4);
  memset(prev, 0xff, s.w * s.h * 4);
  if (lib_init(&s)) { fprintf(stderr, "init failed\n"); return 1; }
  long k = 0;
  for (int i = 0; i < 60; i++) { lib_frame(&s, (int)(k++ % s.nf)); mark(); }
  double *t = (double *)__libc_malloc(runs * sizeof(double));
  uint64_t b = 0, m = 0, ab = 0;
  for (int r = 0; r < runs; r++) {
    uint64_t b0 = g_bytes, m0 = g_mallocs, a0 = g_allocb;
    double t0 = now_ns();
    for (int i = 0; i < frames; i++) { lib_frame(&s, (int)(k++ % s.nf)); mark(); }
    t[r] = (now_ns() - t0) / frames;
    b += g_bytes - b0; m += g_mallocs - m0; ab += g_allocb - a0;
  }
  lib_fini();
  qsort(t, runs, sizeof(double), dcmp);
  double n = (double)frames * runs;
  // A frame's median and least microseconds, its bytes, allocations and bytes allocated
  printf("%.1f %.1f %.0f %.1f %.0f\n", t[runs / 2] / 1e3, t[0] / 1e3, b / n, m / n, ab / n);
  return 0;
}
#ifdef __cplusplus
}
#endif
