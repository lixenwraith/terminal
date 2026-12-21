// bench.mjs, run by capi/testdata/host.py --bench COLSxROWS under Node, Bun or
// Deno: what the runtime pays, in nanoseconds, a line each in LXT_REPORT, for
// what bench.py times from Python and testdata/bench.go of Go's own Flush
import fs from 'node:fs';
import process from 'node:process';
import * as lxt from '@lixenwraith/lxt';

const now = () => Number(process.hrtime.bigint());

// each is the least of five runs' nanoseconds a call
function each(n, call) {
    let best = Infinity;
    for (let run = 0; run < 5; run++) {
        const start = now();
        for (let i = 0; i < n; i++) call();
        best = Math.min(best, (now() - start) / n);
    }
    return Math.round(best);
}

// scene is frame k of two that differ in every cell, the same in every language
function scene(t, k) {
    const f = t.frame();
    for (let i = 0; i < f.cols * f.rows; i++) {
        f.set(i % f.cols, Math.floor(i / f.cols), 0x41 + (i + k) % 26,
            (i * 7 + k * 91 & 255) << 16 | (i * 13 & 255) << 8 | i * 29 & 255,
            (i * 3 & 255) << 16 | (k * 200 + i & 255) << 8 | 40);
    }
    return f;
}

const t = new lxt.Terminal(lxt.COLOR_MODE_TRUE_COLOR).init();
const frames = [scene(t, 0), scene(t, 1)], n = 300, out = [], took = [];
for (let i = 0; i < n + 20; i++) { // paced, so each frame finds the one before written
    const start = now();
    t.flush(frames[i & 1]);
    if (i >= 20) took.push(now() - start);
    await new Promise(resolve => setTimeout(resolve, 3));
}
const f = frames[0];
out.push(`frame ${took.sort((a, b) => a - b)[n / 2]}`); // the median, as bench.go takes it
out.push(`idle ${each(300, () => t.flush(frames[1]))}`);
out.push(`call ${each(1000000, () => t.colorMode)}`);
out.push(`text ${each(200000, () => f.text(1, 1, 'twenty runes of text', 0xffb000, 0x101418))}`);
out.push(`fill ${each(5000, () => f.fill(0x101418))}`);
out.push(`cell ${each(1000000, () => f.set(7, 0, 0x41, 0xffb000, 0x101418))}`);
t.close();
fs.appendFileSync(process.env.LXT_REPORT, out.join('\n') + '\n');
