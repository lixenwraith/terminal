// bun.js: the package under Bun, over the shared library by bun:ffi. Bun has no
// call that waits off its loop, so a Worker of each terminal's waits in lxt_poll
// for it and posts what came.
import { CString, dlopen, ptr, toArrayBuffer } from 'bun:ffi';
import { CALLS } from './abi.js';
import { adapter } from './ffi.js';
import { api, located } from './lxt.js';

export * from './abi.js';
export { CELL } from './lxt.js';

// Bun installs its SIGWINCH handler as a program first reads these, and one
// installed after the library loaded would take the signal from it, on Go's stacks
if (Bun.isMainThread) void [process.stdout, process.stderr];

const types = { void: 'void', i32: 'i32', u32: 'u32', i64: 'i64', isize: 'i64', ptr: 'ptr', buf: 'ptr' };
const name = { win32: 'lxt.dll', darwin: 'liblxt.dylib' }[process.platform] ?? 'liblxt.so';
const workers = new Map(); // a terminal's handle to its Worker, there from its first wait
let loaded = null;

// native is the library's calls, loaded with the first of them
export function native() {
    if (loaded) return loaded;
    const lib = dlopen(located('LXT_LIBRARY', name), Object.fromEntries(Object.entries(CALLS).map(
        ([call, [returns, ...args]]) => [call, { returns: types[returns], args: args.map(t => types[t]) }]))).symbols;
    loaded = adapter(lib, {
        cstring: p => new CString(p).toString(),
        bytes: (p, len) => new Uint8Array(toArrayBuffer(Number(p), 0, len)).slice(),
        address: buf => BigInt(ptr(buf)),
    });

    // The process lives while a wait does, as a loop's own watch would keep it
    loaded.wait = h => new Promise(resolve => {
        let w = workers.get(h);
        if (!w) workers.set(h, w = new Worker(new URL('./bun-worker.js', import.meta.url)));
        w.waiting = true;
        w.ref();
        w.onmessage = e => {
            w.waiting = false;
            w.unref();
            if (!workers.has(h)) w.terminate();
            resolve(e.data);
        };
        w.postMessage(h);
    });

    // A wake has the Worker's poll return, now or when it gets there
    loaded.cancel = h => {
        const w = workers.get(h);
        workers.delete(h);
        lib.lxt_wake(h);
        if (w && !w.waiting) w.terminate();
    };
    return loaded;
}

export const { Terminal, Frame, cellRune, emergencyReset } = api(native);
