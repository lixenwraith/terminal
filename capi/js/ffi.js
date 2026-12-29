// ffi.js: the calls lxt.js makes, over the shared library as a JavaScript FFI
// loads it for bun.js and deno.js: lib is its symbols by abi.js's CALLS, and of
// what the runtime alone can do: a pointer's C string, its bytes, a buffer's address
import { LAYOUT } from './abi.js';
import { decode } from './lxt.js';

const EVENT = LAYOUT.event, REGION = LAYOUT.region, MOST = 64; // MOST a poll's batch

export function adapter(lib, of) {
    const room = () => new Uint8Array(EVENT.size * MOST); // for a poll's batch
    const events = room(), encoder = new TextEncoder();
    let scratch = new Uint8Array(1024);

    // utf8 is s in scratch and its bytes there, the two arguments a C text is
    function utf8(s) {
        if (s.length * 3 > scratch.length) scratch = new Uint8Array(s.length * 3);
        return [scratch, encoder.encodeInto(s, scratch).written];
    }

    // decoded is the n events a poll left in buf, each text copied out of the
    // library's memory, which the next poll reuses; none for a poll that failed
    function decoded(buf, n) {
        const view = new DataView(buf.buffer, buf.byteOffset), out = [];
        for (let i = 0; i < n; i++) {
            const at = i * EVENT.size, len = view.getUint32(at + EVENT.text_len, true);
            out.push(decode(view, at, len ? of.bytes(view.getBigUint64(at + EVENT.text, true), len) : new Uint8Array(0)));
        }
        return out;
    }

    // native is region as lxt_region lays one out, made once
    function native(region) {
        if (!region.native) {
            const f = region.frame, r = new DataView(new ArrayBuffer(REGION.size));
            r.setBigUint64(REGION.cells, of.address(f.bytes), true);
            for (const [field, v] of [['cols', f.cols], ['rows', f.rows], ['x', region.x], ['y', region.y],
                ['w', region.w], ['h', region.h]]) r.setInt32(REGION[field], v, true);
            region.native = new Uint8Array(r.buffer);
        }
        return region.native;
    }

    return {
        MOST, decoded, room,
        abi: () => lib.lxt_abi(),
        open: mode => lib.lxt_new(mode),
        init: h => lib.lxt_init(h),
        fini: h => lib.lxt_fini(h),
        free: h => lib.lxt_free(h),
        error: h => of.cstring(lib.lxt_error(h)),
        size: (h, out) => lib.lxt_size(h, out, out.subarray(1)),
        colorMode: h => lib.lxt_color_mode(h),
        flush: (h, cells, cols, rows) => lib.lxt_flush(h, cells, cols, rows),
        flushExtras: (h, cells, extras, cols, rows) => lib.lxt_flush_extras(h, cells, extras, cols, rows),
        setCluster: (h, n, text) => lib.lxt_set_cluster(h, n, ...utf8(text)),
        setLink: (h, n, uri) => lib.lxt_set_link(h, n, ...utf8(uri)),
        sync: h => lib.lxt_sync(h),
        clear: (h, rgb) => lib.lxt_clear(h, rgb),
        showCursor: (h, visible) => lib.lxt_show_cursor(h, visible),
        moveCursor: (h, x, y) => lib.lxt_move_cursor(h, x, y),
        setCursorShape: (h, shape) => lib.lxt_set_cursor_shape(h, shape),
        setCursorColor: (h, rgb, on) => lib.lxt_set_cursor_color(h, rgb, on),
        askColors: (h, which) => lib.lxt_ask_colors(h, which.length ? which : scratch, which.length),
        color: (h, which, rgb) => lib.lxt_color(h, which, rgb),
        setTitle: (h, title) => lib.lxt_set_title(h, ...utf8(title)),
        copy: (h, selection, text) => lib.lxt_copy(h, selection, ...utf8(text)),
        bell: h => lib.lxt_bell(h),
        blockedNs: h => Number(lib.lxt_blocked_ns(h)),
        take(h) {
            const n = lib.lxt_poll(h, events, MOST, 0n);
            return n < 0 ? n : decoded(events, n);
        },
        // block waits in the library for h's events: for a thread that is not the loop's
        block: h => decoded(events, lib.lxt_poll(h, events, MOST, -1n)),
        wake: h => lib.lxt_wake(h),
        setMouse: (h, mode) => lib.lxt_set_mouse(h, mode),
        setPaste: (h, on) => lib.lxt_set_paste(h, on),
        setFocus: (h, on) => lib.lxt_set_focus(h, on),
        setSignals: (h, on) => lib.lxt_set_signals(h, on),
        setKeyReport: (h, report, allow) => lib.lxt_set_key_report(h, report, allow),
        suspend: h => lib.lxt_suspend(h),
        guard: (h, path) => lib.lxt_guard(h, utf8(path + '\0')[0]),
        cellRune: r => lib.lxt_cell_rune(r),
        emergencyReset: () => lib.lxt_emergency_reset(),
        text: (region, x, y, s, fg, bg, attrs) => lib.lxt_text(native(region), x, y, ...utf8(s), fg, bg, attrs),
        fill: (region, fg, bg, attrs) => lib.lxt_fill(native(region), fg, bg, attrs),
    };
}
