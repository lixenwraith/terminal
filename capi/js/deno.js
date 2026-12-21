// deno.js: the package under Deno, over the shared library by Deno.dlopen; a wait
// is lxt_poll as a nonblocking symbol, which Deno calls off its loop
import process from 'node:process';
import { CALLS } from './abi.js';
import { adapter } from './ffi.js';
import { api, located } from './lxt.js';

export * from './abi.js';
export { CELL } from './lxt.js';

// Deno installs its SIGWINCH handler as a program first reads these, and one
// installed after the library loaded would run on Go's stacks without SA_ONSTACK
void [process.stdout, process.stderr];

const types = { void: 'void', i32: 'i32', u32: 'u32', i64: 'i64', isize: 'isize', ptr: 'pointer', buf: 'buffer' };
const symbols = Object.fromEntries(Object.entries(CALLS).map(
    ([call, [result, ...parameters]]) => [call, { result: types[result], parameters: parameters.map(t => types[t]) }]));
symbols.lxt_poll_off = { ...symbols.lxt_poll, name: 'lxt_poll', nonblocking: true };
const name = { win32: 'lxt.dll', darwin: 'liblxt.dylib' }[process.platform] ?? 'liblxt.so';

export const { Terminal, Frame, cellRune, emergencyReset } = api(() => {
    const lib = Deno.dlopen(located('LXT_LIBRARY', name), symbols).symbols;
    const native = adapter(lib, {
        cstring: p => new Deno.UnsafePointerView(p).getCString(),
        bytes: (p, len) => new Uint8Array(Deno.UnsafePointerView.getArrayBuffer(Deno.UnsafePointer.create(p), len)).slice(),
        address: buf => Deno.UnsafePointer.value(Deno.UnsafePointer.of(buf)),
    });

    // The buffer is the wait's own: another terminal may wait meanwhile
    native.wait = h => {
        const events = native.room();
        return lib.lxt_poll_off(h, events, native.MOST, -1n).then(n => native.decoded(events, n));
    };
    native.cancel = h => lib.lxt_wake(h);
    return native;
});
