# inline

Styled text and in-place progress in the normal terminal scrollback. No raw
mode, no alternate screen, no input handling, no cursor hiding — the shell
keeps owning the terminal. Intended for CLI tools (package managers, service
tooling, build scripts) that want color and live status without a full-screen
TUI.

Cross-platform (Unix, Windows). Depends only on the `color` package for
24-bit RGB inputs, the ANSI 16 indices, and automatic degradation to 256 or 16
colors.

## Model

Output is split into two zones:

    installed openssl          ← permanent lines (Log) — scroll normally
    installed zlib
    ⠹ installing curl          ← live block (Update) — rewritten in place
    [██████░░░░░░░░] 2/5

`Log` prints permanent lines above the live block; `Update` replaces the live
block by cursor-up + clear + rewrite; `Done` erases the block and optionally
prints final lines. Interleaving is handled internally — `Log` during an
active live block erases, prints, and redraws in one flush.

## API

### Printer

- `New(w io.Writer) *Printer`: a printer, safe for concurrent use. Its output is
  a terminal when `w` is an `*os.File` on one; a terminal that reports no size,
  a serial line, is still one, at 80×24. Color defaults on for a terminal with
  `NO_COLOR` unset and `TERM` not `dumb`.
- `Log(format string, a ...any)`: prints one permanent line above the live block
  (`Printf` semantics, newline appended).
- `Update(lines ...string)`: replaces the live block, rewriting in place; a no-op
  on non-terminal output.
- `Done(final ...string)`: erases the live block and prints final permanent
  lines. Call before exit.
- `Paint(s string, st Style) string`: `s` wrapped in SGR codes for the detected
  color mode, or unchanged when color is off.
- `SetColor(on bool)`: overrides color detection, to force styling into a pipe
  for `less -R`. Affects `Paint` only; `Update` remains terminal-gated.
- `Size() (w, h int)`: the terminal's current dimensions, 80×24 when unknown.
- `IsTerminal() bool`: whether the output is a terminal.

### Style

A value type, unstyled at its zero value, composed by its builders:

- `Fg(c color.RGB) Style`, `FgANSI(i uint8) Style`: a style with a foreground,
  an ANSI 16 one for `FgANSI` (`color.ANSIRed`..).
- `(s Style) Bg(c color.RGB) Style`, `(s Style) BgANSI(i uint8) Style`: adds a
  background, or an ANSI 16 one.
- `(s Style) Bold() Style`: adds bold; also `Dim`, `Italic`, `Underline`,
  `Blink` and `Reverse`.

```go
warn := inline.Fg(color.Amber).Bold()
p.Log("%s low disk space", p.Paint("warning:", warn))
```

True color terminals get `38;2;R;G;B`; 256-color terminals get `38;5;N`, the
entry nearest in CIELAB from `color`'s table; 16-color terminals
(`TERM` of `linux`, `cons25*`, `vt` and a digit, `ansi` or `*-16color`,
whatever `COLORTERM` says) get the ANSI index of its hue, a text one that is read on
the style's background, and no dim, as the module's `ColorMode16` does.

ANSI 16 colors (`FgANSI`, `BgANSI`) are sent as `30-37`/`90-97` in every mode:
the terminal's theme picks the shade, and a text console renders them as
faithfully as an emulator. Prefer them for semantic colors such as log levels.

```go
errSt := inline.FgANSI(color.ANSIRed).Bold()
p.Log("%s disk full", p.Paint("ERROR", errSt))
```

### Progress helpers

Pure string builders, no Printer required:

- `Bar(width int, pct float64, chars [3]rune) string`: a progress bar of `width`
  cells, `pct` clamped to [0,1], half-cell resolution via the partial rune.
- `BarBlock`: the default characters, `[3]rune{'█', '▌', '░'}`.
- `Spinner(frame int) string`: the braille spinner frame for a monotonic counter.

Compose with `Paint` for colored bars:

```go
line := "[" + p.Paint(inline.Bar(30, pct, inline.BarBlock), barStyle) + "]"
```

## Non-terminal output

When output is a pipe or file (CI, redirection): `Update` is a no-op, `Paint`
returns input unchanged, `Log` and `Done` print plain sequential text. A tool
using inline degrades to ordinary log output with no code changes.

## Example

Simulated package installation — spinner, overall progress bar, permanent
completion lines:

```go
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/lixenwraith/color"
	"github.com/lixenwraith/terminal/inline"
)

func main() {
	p := inline.New(os.Stdout)

	name := inline.Fg(color.LightSkyBlue).Bold()
	okSt := inline.Fg(color.LimeGreen).Bold()
	dim := inline.Fg(color.IronGray)

	pkgs := []string{"openssl", "zlib", "curl", "git", "go"}
	frame := 0

	for i, pkg := range pkgs {
		const steps = 25
		for s := range steps {
			pct := (float64(i) + float64(s)/steps) / float64(len(pkgs))
			p.Update(
				inline.Spinner(frame)+" installing "+p.Paint(pkg, name),
				"["+inline.Bar(32, pct, inline.BarBlock)+"] "+
					p.Paint(fmt.Sprintf("%d/%d", i+1, len(pkgs)), dim),
			)
			frame++
			time.Sleep(40 * time.Millisecond)
		}
		p.Log("%s %s", p.Paint("✓", okSt), pkg)
	}

	p.Done(p.Paint("✓ 5 packages installed", okSt))
}
```

## Notes

- Width is measured in runes (`unicode/utf8`); East Asian wide characters and
  combining marks are not width-aware.
- Live block lines must occupy one visual row each: no `\n`, tabs, or control
  characters. Lines are truncated to terminal width automatically; embedded
  SGR from `Paint` is preserved through truncation.
- The live block is clamped to terminal height − 1 rows (newest lines kept).
- Pass external strings (package names, paths) as `Log` arguments, never as
  the format string.
- Ctrl-C mid-update leaves the live block on screen but the terminal in a
  normal state — no raw mode or screen buffer to restore.

