// node.js: the package under Node, over the addon, which waits for events in
// the loop with uv_poll on lxt_ready's descriptor
import { createRequire } from 'node:module';
import { api, decode, located } from './lxt.js';

export * from './abi.js';
export { CELL } from './lxt.js';

const waits = new Map(); // a terminal's handle to its waiting poll's resolve

export const { Terminal, Frame, cellRune, emergencyReset } = api(() => {
    const addon = createRequire(import.meta.url)(located('LXT_ADDON', 'lxt.node'));
    const events = new Uint8Array(addon.eventSize * 64), view = new DataView(events.buffer);

    // take is the events waiting on h, decoded, or the call's error
    function take(h) {
        const texts = addon.take(h, events);
        return typeof texts === 'number' ? texts : texts.map((text, i) => decode(view, i * addon.eventSize, text));
    }

    return {
        ...addon,
        take,
        text: (r, x, y, s, fg, bg, attrs) =>
            addon.text(r.frame.bytes, r.frame.cols, r.frame.rows, r.x, r.y, r.w, r.h, x, y, s, fg, bg, attrs),
        fill: (r, fg, bg, attrs) =>
            addon.fill(r.frame.bytes, r.frame.cols, r.frame.rows, r.x, r.y, r.w, r.h, fg, bg, attrs),
        wait: h => new Promise((resolve, reject) => {
            const rc = addon.watch(h, () => {
                waits.delete(h);
                const got = take(h);
                resolve(typeof got === 'number' ? [] : got);
            });
            if (rc < 0) reject(new RangeError('lxt: the terminal is closed'));
            else waits.set(h, resolve);
        }),
        cancel(h) {
            addon.unwatch(h);
            waits.get(h)?.([]);
            waits.delete(h);
        },
    };
});
