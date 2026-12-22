# Key releases

Where a Terminal's key releases and keys in full come from, what each source
types and leaves out, and how a console's keyboard is given back when the
program dies. The [README](../README.md#key-releases) has the ask and what the
events carry.

Releases come from the first of these sources a program allows that the
terminal has. A Terminal over a caller's backend (`NewWithBackend`) reports
presses; one over a host (`NewWithHost`) reports what its host does.

## The console's keyboard

`KeySourceConsole` is the kernel console's own keyboard, on the console the
program runs on: a Linux VT (`/dev/ttyN`) or FreeBSD's vt(4) (`/dev/ttyvN`).
Never over ssh, where the keyboard is the far terminal's.

- While releases or keys in full are reported the package switches the keyboard
  to raw keycodes, which the kernel allows without root (Linux's `K_MEDIUMRAW`
  on the program's controlling tty, FreeBSD's `K_CODE` on a console the program
  has open), and switches it back when the program goes back to presses, at
  `Fini` and in `EmergencyReset`.
- Each key types what the console types for it cooked, by the console's own
  keymap read at the switch.
- Switching to another console ends the holds. The console's mouse reports
  pause while the keyboard is raw, and a mouse paste then reads as keys.
- Linux: `loadkeys` layouts, dead keys and compose, the locks and their
  lights, Alt+F*n* and Alt+arrows switching consoles, and cursor keys with
  modifiers from Linux 7.1. Left out while raw: codes typed with Alt on the
  keypad, braille, Ctrl+Alt+Del, and Scroll Lock, which only lets stopped
  output go on.
- FreeBSD: `kbdmap` layouts and their accents, the locks and their lights,
  Alt+F*n* and Print Screen switching consoles, codes typed with left Alt on
  the keypad, and Alt as ESC before a character (right Alt too with
  `kern.vt.enable_altgr=0`). Left out while raw: the machine's keys
  (Ctrl+Alt+Del, the debugger, suspend), Shift+Insert's paste, and Scroll
  Lock. With Scroll Lock on, the console's history mode takes every key, so
  the keyboard stays as it is and the ask reports presses; an ask after Scroll
  Lock goes off tries again. syscons (`kern.vty=sc`) has no console source.

### The guard

Before the first switch the package runs the program's binary again as
`console-guard`, which switches the keyboard back, restores the tty and shows
the cursor if the program dies where nothing of its own runs: `kill -9`, the
OOM killer, a Go fatal error.

- A program leading its console's session (on Linux, run with `exec` from the
  login shell or by an autologin) takes the console with it as it dies; the
  guard then opens it again to restore it.
- The package's `init` turns the guard's run aside before `main`; the `init`s
  of packages initialized before it run in the guard too, so keep side effects
  out of them.
- Built into a C shared library or archive (`-buildmode=c-shared`,
  `c-archive`), the binary is the program that loaded it, which run again would
  start that program: the package runs no guard there and never takes the
  console source, and releases come from the next source the program allows.
- On FreeBSD the guard goes by the program's name, so `pkill -9` by that name
  ends it too: kill the program by its PID.
- Should the guard be killed as well, switch the keyboard back from elsewhere:
  on Linux `sudo kbd_mode -u -C /dev/ttyN`; FreeBSD has no command for it, so
  build one:

```sh
printf '#include <sys/ioctl.h>\n#include <sys/kbio.h>\nint main(void) { return ioctl(0, KDSKBMODE, K_XLATE); }\n' |
    cc -x c -o /tmp/kbdxlate - && /tmp/kbdxlate < /dev/ttyvN
```

## The terminal's key protocol

`KeySourceProtocol` is the terminal's key event protocol, CSI u with event
types. Works over ssh.

- The package asks the terminal whether it has the protocol (`CSI ? u`, fenced
  by a DA1 request every terminal answers), pushes its flags and confirms what
  they came to before reporting releases; it goes by the terminal's answers,
  never by `TERM` or the terminal's name. The flags are popped when the program
  goes back to presses, at `Fini`, and in `EmergencyReset`.
- Alacritty 0.13 and later is the reference (Enter, Tab and Backspace release
  from 0.15). Other terminals that answer the same way (foot, Ghostty, WezTerm
  with its opt-in setting, recent Konsole) should work but are untested.
- tmux, screen and mosh don't pass the protocol through, and VTE terminals and
  xterm don't have it; there the answer is presses after one round trip.
- With the protocol on, every key arrives as an escape code, and each press but
  in full reads as the key a legacy terminal sends for it reads, so a program
  can keep the protocol on for its whole run: Shift goes into the character,
  Ctrl with a character becomes its control key, and Alt stays a modifier. Ctrl
  with a character that has no control key (Ctrl+1) keeps `ModCtrl`, which a
  legacy terminal can't send. Escape no longer waits out the ESC timeout.
- Lone modifier keys, media keys and F13 and up report nothing but in full.
  Alacritty reports no keys while its own Vi mode, search or hints run; a key
  held then ends on its next press, or as focus leaves.

## A host's own keys

`KeyHolds` is the pairing on its own, for a host that reads its platform's key
events and builds `Event`s itself (`KeySourceHost`): it gives each release its
press's key and turns a press of a key already held into a `Lost` release.
`HostKeys` is such a host's whole report, over it.

## Keys in full

Asked for keys in full ([README](../README.md#keys-in-full)), each source names
a key as far as it knows it:

- The key protocol: all it reports, the key, its shifted and base-layout keys
  among the alternates, its text and the eight modifiers.
- A terminal's bytes: a control byte is its character with Ctrl, Backtab is Tab
  with Shift, a capital its letter with Shift, an ESC before a key Alt; SS3's
  keypad in application mode is the keypad's keys, Menu's CSI 29 ~ and the
  keypad's Begin, CSI E, keys of their own.
- The consoles: the key by its keymap's plain entry, `Shifted` by its Shift
  entry and `Base` by its keycode; Shift, Ctrl, Alt and the lock flags from the
  console's state, FreeBSD's Meta too; no Super, which their keymaps lack. Linux
  names the keypad by its entries and Num Lock, FreeBSD by its keycodes, and the
  Windows keys by the function keys its keymaps bind them to.
- The X window: the keysym with Shift and Lock cleared, with Shift for
  `Shifted`, and the first group's with no modifier for `Base`; Mod4 as Super,
  Lock and Mod2 as the locks. With Ctrl Xlib names a key by the first group
  where the active group's character has no control byte, as xterm reads it. The
  input method has each key first, and one it takes reports nothing, a dead key
  or another of a sequence. A character Xlib composes is the `Text` of the key
  that ends the sequence, held until that key comes up; so is what a method's
  server (ibus, fcitx) sends where the key it took types just that, and its other
  text is of no key. With no input method a dead key alone reports nothing.
- The Windows window: a letter key by its virtual key, as its Ctrl chords go,
  another by its unshifted character; `WM_CHAR` is its text, and `Shifted` while
  Shift is held; `Base` by the virtual key; the Windows keys as Super, the
  locks' states, the keypad by its virtual keys and the extended bit, and
  AltGr's character as the key with its Ctrl and Alt off it.
- A page: a letter by its lower case and, with Shift, another key by the
  base-layout key its `KeyboardEvent.code` names, which is `Base` too; the
  keypad and the right modifiers by the code. It takes Alt, Ctrl+Shift, Ctrl
  with any character and the lone modifiers, and leaves the browser Meta's
  chords, F5, F11, F12 and its paste chords.
- A phone's view: as a page, by Android's key code, the character typed and the
  meta state; the volume, media and system keys stay the system's, and the
  keypad with Num Lock off posts the key Android's fallback did before.

### The parser's cost

`BenchmarkParseInput` reads each input whole and takes its events off the queue:
typed text with UTF-8 and edits (1,024 bytes), a bracketed paste of 3,840 bytes,
200 pointer reports, and the key protocol's press and release of 43 keys. Before
is v0.26.1, after v0.27.0; one core of a shared 2.1 GHz Xeon, the two test
binaries in turn. ns/op is the median of 30 runs of 20,000 iterations each;
instructions are callgrind's in `parseInput` and what it calls, 2,000
iterations, the paste's varying with the collector's marking, its parser's own
equal. In full typed text takes a key's `Text` past ASCII as a string of its
own.

```
                     ns/op         instructions (M)    allocs/op
                before   after    before    after     before  after
typed            51940   51579    1009.9   1008.0        0      0
paste             1285    1338      11.6     11.7        1      1
mouse            16668   16381     441.6    441.6        0      0
protocol         11369   10743     326.0    300.9        0      0
typed, in full       -   72702         -   1316.7        -     64
protocol, in full    -   12499         -    319.8        -      0
```
