// lxt.js: the package's API over one runtime's calls into liblxt, which node.js,
// bun.js and deno.js each hand to api: a Terminal, and a Frame of 12-byte cells
// that text and fill draw in. capi/README.md holds the contract.
import { createRequire } from 'node:module';
import process from 'node:process';
import * as abi from './abi.js';

const E = abi.LAYOUT.event, C = abi.LAYOUT.cell, X = abi.LAYOUT.extra;
export const CELL = C.size;

// located is a native file's path: the one the variable env names, or file in
// this platform's package
export function located(env, file) {
    return process.env[env] ??
        createRequire(import.meta.url).resolve(`@lixenwraith/lxt-${process.platform}-${process.arch}/${file}`);
}

// decode is the event at offset at of view, as lxt_event lays one out: text a
// paste's, an error's, a guard lost's or a key in full's bytes
export function decode(view, at, text) {
    return {
        type: view.getUint8(at + E.type), mods: view.getUint8(at + E.mods), action: view.getUint8(at + E.action),
        flags: view.getUint8(at + E.flags), key: view.getUint16(at + E.key, true),
        mouseButton: view.getUint8(at + E.mouse_button), mouseAction: view.getUint8(at + E.mouse_action),
        rune: view.getInt32(at + E.rune, true), shifted: view.getInt32(at + E.shifted, true),
        base: view.getInt32(at + E.base, true), x: view.getInt32(at + E.x, true), y: view.getInt32(at + E.y, true),
        report: view.getUint8(at + E.report), source: view.getUint8(at + E.source), text: text,
    };
}

// cut is the rectangle (x, y, w, h) of parent p, cut to it, in the frame's cells
function cut(p, x, y, w, h) {
    if (x < 0) { w += x; x = 0; }
    if (y < 0) { h += y; y = 0; }
    return [p.x + x, p.y + y, Math.max(Math.min(w, p.w - x), 0), Math.max(Math.min(h, p.h - y), 0)];
}

// api is the package over load's calls into the library, which load loads: at the
// first call, so that the signal handlers the runtime has by then are there as Go
// starts and get SA_ONSTACK from it
export function api(load) {
    let n = null;
    function lib() {
        if (n) return n;
        const loaded = load(), major = loaded.abi() >>> 16, minor = loaded.abi() & 0xffff;
        if (major !== abi.ABI_MAJOR || minor < abi.ABI_MINOR) {
            throw new Error(`lxt: the library has ABI ${major}.${minor}, this package ${abi.ABI_MAJOR}.${abi.ABI_MINOR}`);
        }
        return n = loaded;
    }

    function check(rc, h) {
        if (rc >= 0) return rc;
        if (rc === abi.EFAIL) throw new Error((h && lib().error(h)) || 'lxt: the call failed');
        if (rc === abi.EFORK) throw new Error('lxt: called in a child forked after the library loaded');
        throw new RangeError('lxt: an argument is invalid, or the terminal is closed');
    }

    // The w by h cells at (x, y) of a frame, fixed once made: text and fill draw in
    // it, in the library, cut to it. A color is 0xRRGGBB, or a palette index under
    // ATTR_FG256 and ATTR_BG256; a bg of null keeps each cell's background.
    class Region {
        constructor(frame, x, y, w, h) {
            this.frame = frame; this.x = x; this.y = y; this.w = w; this.h = h;
        }

        sub(x, y, w, h) { return new Region(this.frame, ...cut(this, x, y, w, h)); }

        // text draws s from column x of row y, a rune a cell, and returns its runes
        text(x, y, s, fg, bg = null, attrs = 0) {
            return check(lib().text(this, x, y, s, fg, bg ?? 0, bg === null ? attrs | abi.KEEP_BG : attrs));
        }

        // fill draws a space in every cell
        fill(bg = null, fg = 0, attrs = 0) {
            check(lib().fill(this, fg, bg ?? 0, bg === null ? attrs | abi.KEEP_BG : attrs));
        }
    }

    // cols by rows cells, cell (x, y) the 12 bytes at (y*cols + x)*12 of bytes, in
    // an ArrayBuffer of its own or the one given; itself the Region of them all
    class Frame extends Region {
        constructor(cols, rows, buffer = new ArrayBuffer(cols * rows * CELL)) {
            super(null, 0, 0, cols, rows);
            this.frame = this; this.cols = cols; this.rows = rows;
            this.bytes = new Uint8Array(buffer, 0, cols * rows * CELL);
            this.view = new DataView(buffer, 0, cols * rows * CELL);
            this.extras = null; // what setExtra wrote, flushed with the cells
        }

        // set writes cell (x, y) from this side, as lxt_cell lays one out
        set(x, y, rune, fg, bg, attrs = 0) {
            const at = (y * this.cols + x) * CELL, b = this.bytes;
            this.view.setUint32(at + C.rune, rune, true);
            b[at + C.fg] = fg >>> 16; b[at + C.fg + 1] = fg >>> 8; b[at + C.fg + 2] = fg;
            b[at + C.bg] = bg >>> 16; b[at + C.bg + 1] = bg >>> 8; b[at + C.bg + 2] = bg;
            this.view.setUint16(at + C.attrs, attrs, true);
        }

        // setExtra writes what cell (x, y) holds past its 12 bytes: the link it is part
        // of, a number setLink names or 0, and its underline's color by an UNDER_ kind,
        // 0xRRGGBB or a palette index. They stay until written again, whatever set, text
        // or fill draw.
        setExtra(x, y, link, under = 0, kind = abi.UNDER_TEXT) {
            this.extras ??= new Uint8Array(this.cols * this.rows * X.size);
            const at = (y * this.cols + x) * X.size, b = this.extras;
            new DataView(b.buffer).setUint32(at + X.link, link, true);
            b[at + X.under] = kind === abi.UNDER_INDEX ? under : under >>> 16;
            b[at + X.under + 1] = under >>> 8; b[at + X.under + 2] = under;
            b[at + X.kind] = kind;
        }
    }

    // A process that exits with a terminal initialized leaves it as it found it
    const initialized = new Set();
    process.on('exit', () => { for (const t of initialized) t.fini(); });

    class Terminal {
        #h;
        #wait = null;
        #size = new Int32Array(2);

        constructor(colorMode = -1) {
            this.#h = lib().open(colorMode);
            if (this.#h === null) throw new RangeError('lxt: no such color mode');
        }

        // init enters raw mode and the alternate screen and starts reading input
        init() {
            check(lib().init(this.#h), this.#h);
            initialized.add(this);
            return this;
        }

        // fini restores the terminal; a poll waiting resolves with EVENT_CLOSED, as
        // every later one does
        fini() {
            initialized.delete(this);
            check(lib().fini(this.#h), this.#h);
        }

        // close finishes the terminal if it was not and releases it: a poll waiting
        // resolves empty, and the calls after throw a RangeError
        close() {
            initialized.delete(this);
            lib().cancel(this.#h);
            lib().free(this.#h);
        }

        size() {
            check(lib().size(this.#h, this.#size), this.#h);
            return { cols: this.#size[0], rows: this.#size[1] };
        }

        get colorMode() { return check(lib().colorMode(this.#h), this.#h); }

        // frame is a Frame of the terminal's size
        frame() {
            const { cols, rows } = this.size();
            return new Frame(cols, rows);
        }

        // flush hands a frame over: it never waits on the terminal, and one of
        // another size than the terminal's is dropped
        flush(frame) {
            check(frame.extras ? lib().flushExtras(this.#h, frame.bytes, frame.extras, frame.cols, frame.rows) :
                lib().flush(this.#h, frame.bytes, frame.cols, frame.rows), this.#h);
        }

        // setCluster has a cell whose rune is n, one of CLUSTER_MOST from CLUSTER_FIRST
        // on, draw text, one grapheme cluster, none for '', and returns whether n names
        // one now. The next frame draws anew each cell on the screen that holds n
        setCluster(n, text) { return check(lib().setCluster(this.#h, n, text), this.#h) === 1; }

        // setLink has an extra whose link is n, any but 0, lead to uri as setCluster names
        // a cluster: none past 2048 bytes, and the 4096 named last are held
        setLink(n, uri) { return check(lib().setLink(this.#h, n, uri), this.#h) === 1; }

        sync() { check(lib().sync(this.#h), this.#h); }
        clear(rgb) { check(lib().clear(this.#h, rgb), this.#h); }

        // The cursor's calls hold from frame to frame: a shown cursor's frame
        // ends at it, so place it ahead of flush
        showCursor(visible) { check(lib().showCursor(this.#h, visible ? 1 : 0), this.#h); }
        moveCursor(x, y) { check(lib().moveCursor(this.#h, x, y), this.#h); }

        // setCursorShape has the cursor drawn in a CURSOR_ shape; fini gives the
        // terminal its own back
        setCursorShape(shape) { check(lib().setCursorShape(this.#h, shape), this.#h); }

        // setCursorColor has the cursor in rgb, 0xRRGGBB, or for null in the terminal's own
        // color, which fini gives back. At any rate of calls the last goes with the next frame,
        // or on its own up to 60 times a second
        setCursorColor(rgb) { check(lib().setCursorColor(this.#h, rgb ?? 0, rgb == null ? 0 : 1), this.#h); }

        // askColors asks the terminal for colors of its own: 0 to 255 its palette's,
        // COLOR_FOREGROUND and COLOR_BACKGROUND. An EVENT_COLORS follows once it has
        // answered for those it has, or two seconds on where it never does, and again as it
        // tells of a change and one is another
        askColors(...which) { check(lib().askColors(this.#h, Int32Array.from(which)), this.#h); }

        // color is one of them as the terminal last answered, 0xRRGGBB, null where it has not
        color(which) {
            const rgb = new Int32Array(1);
            return check(lib().color(this.#h, which, rgb), this.#h) === 1 ? rgb[0] : null;
        }

        // setTitle names the terminal's window, less control characters and cut at
        // 1024 bytes
        setTitle(title) { check(lib().setTitle(this.#h, title), this.#h); }

        // copy hands text to a SELECTION_ by OSC 52 and returns whether it went: none
        // does past 512 KiB, before init or after fini. That is no word of its arrival:
        // a terminal may be set to refuse it, and none says
        copy(selection, text) { return check(lib().copy(this.#h, selection, text), this.#h) === 1; }

        bell() { check(lib().bell(this.#h), this.#h); }
        blockedNs() { return check(lib().blockedNs(this.#h), this.#h); }

        // poll resolves with the events waiting, as soon as there are any, and
        // never blocks the loop; empty where the wait was ended by close. One
        // poll at a time: a second while the first waits is the same promise.
        async poll() {
            if (!this.#wait) {
                const got = lib().take(this.#h);
                if (typeof got === 'number') check(got, this.#h);
                if (got.length) return got;
                this.#wait = lib().wait(this.#h).finally(() => { this.#wait = null; });
            }
            return this.#wait;
        }

        setMouse(mode) { check(lib().setMouse(this.#h, mode), this.#h); }
        setPaste(on) { check(lib().setPaste(this.#h, on ? 1 : 0), this.#h); }
        setFocus(on) { check(lib().setFocus(this.#h, on ? 1 : 0), this.#h); }
        setSignals(on) { check(lib().setSignals(this.#h, on ? 1 : 0), this.#h); }
        setKeyReport(report, allow) { check(lib().setKeyReport(this.#h, report, allow), this.#h); }

        // suspend gives the screen back as Ctrl+Z does, until the shell continues the process
        suspend() { check(lib().suspend(this.#h), this.#h); }

        // guard has a second process give the terminal back when the program dies by any
        // means: a release archive's bin/lxt-guard, at path, an absolute one. Before init
        // or after, on Linux and FreeBSD; one that ends first is an EVENT_GUARD_LOST
        guard(path) { check(lib().guard(this.#h, path), this.#h); }
    }

    return {
        Terminal, Frame,
        // cellRune is the code point a cell draws for r: r itself, or a space or U+FFFD
        cellRune: r => check(lib().cellRune(r)),
        // emergencyReset restores the controlling terminal from a crash path
        emergencyReset: () => lib().emergencyReset(),
    };
}
