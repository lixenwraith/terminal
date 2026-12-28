// The package without a terminal, as every system and each of Node, Bun and Deno
// runs it: the library's load, the cell's layout, text and fill, init's failure
// and a wait ended.
// session.mjs beside this file is its session on a pseudo-terminal.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import process from 'node:process';
import * as lxt from '@lixenwraith/lxt';

const cell = (f, i) => [...f.bytes.subarray(i * 12, i * 12 + 12)];

// terminal is whether the process has one: a console may stand behind a Windows
// program whose output is a pipe, so only a CI run there is known to have none
function terminal() {
    if (process.platform === 'win32') return !process.env.CI;
    try {
        fs.closeSync(fs.openSync('/dev/tty', 'r'));
        return true;
    } catch {
        return false;
    }
}

const tests = {
    'the library loads with the first call'() {
        const names = ['LXT_ADDON', 'LXT_LIBRARY'], kept = names.map(name => process.env[name]);
        for (const name of names) process.env[name] = 'no such library';
        assert.throws(() => lxt.cellRune(0x61)); // the import loaded nothing
        names.forEach((name, i) => {
            if (kept[i] === undefined) delete process.env[name];
            else process.env[name] = kept[i];
        });
        assert.equal(lxt.cellRune(0x61), 0x61);
    },
    'a cell is the C cell'() {
        const f = new lxt.Frame(4, 2);
        f.set(1, 1, 0x78, 0x010203, 0x040506, lxt.ATTR_BOLD);
        assert.deepEqual(cell(f, 5), [0x78, 0, 0, 0, 1, 2, 3, 4, 5, 6, 1, 0]);
        assert.deepEqual([0x61, 0x301, 0x1b].map(lxt.cellRune), [0x61, 0xfffd, 0x20]);
    },
    'text and fill draw cut to their region'() {
        const f = new lxt.Frame(4, 2);
        f.fill(0x102030);
        assert.equal(f.sub(2, 0, 2, 2).text(1, 1, 'h\u00e9llo', 0xffb000, null, lxt.ATTR_BOLD), 5);
        assert.deepEqual(cell(f, 7), [0x68, 0, 0, 0, 0xff, 0xb0, 0, 0x10, 0x20, 0x30, 1, 0]);
        assert.deepEqual([cell(f, 6)[0], cell(f, 3)[0]], [0x20, 0x20]);
        assert.equal(f.text(0, 0, '\u00e9'.repeat(400), 196, 0, lxt.ATTR_FG256), 400);
        assert.deepEqual(cell(f, 0), [0xe9, 0, 0, 0, 196, 0, 0, 0, 0, 0, lxt.ATTR_FG256, 0]);
        const sub = f.sub(1, 0, 2, 2).sub(1, 1, 9, 9);
        assert.deepEqual([sub.x, sub.y, sub.w, sub.h], [2, 1, 1, 1]);
        assert.throws(() => f.fill(null, 0, lxt.ATTR_WIDE), RangeError);
    },
    'init without a terminal fails with a reason'() {
        if (terminal()) return;
        const t = new lxt.Terminal();
        assert.throws(() => t.init(), e => !(e instanceof RangeError) && e.message.length > 0);
        t.close();
    },
    async 'a close ends a wait, and a closed terminal is no argument'() {
        const t = new lxt.Terminal();
        t.flush(new lxt.Frame(1, 1)); // dropped, as before init
        assert.equal(t.copy(lxt.SELECTION_PRIMARY, '\u00e9'.repeat(400)), false);
        assert.throws(() => t.copy(lxt.SELECTION_PRIMARY + 1, ''), RangeError);
        assert.throws(() => t.setCursorShape(lxt.CURSOR_HOLLOW + 1), RangeError);
        assert.deepEqual(['e\u0301', ''].map(s => t.setCluster(lxt.CLUSTER_FIRST, s)), [true, false]);
        assert.deepEqual(['u:' + 'a'.repeat(400), ''].map(s => t.setLink(0xffffffff, s)), [true, false]);
        assert.throws(() => t.setCluster(lxt.CLUSTER_FIRST - 1, 'a'), RangeError);
        assert.throws(() => t.setLink(0, 'u:'), RangeError);
        const f = new lxt.Frame(2, 2);
        f.setExtra(0, 0, 0, 196, lxt.UNDER_INDEX);
        f.setExtra(1, 1, 0xfffffffe, 0x010203, lxt.UNDER_RGB);
        assert.deepEqual([...f.extras.subarray(4, 8), ...f.extras.subarray(24)], [196, 0, 196, 2, 0xfe, 0xff, 0xff, 0xff, 1, 2, 3, 1]);
        t.flush(f);
        assert.throws(() => t.guard('lxt-guard'), /absolute/);
        const waiting = t.poll();
        const soon = new Promise(resolve => setTimeout(resolve, 50, 'waiting'));
        assert.equal(await Promise.race([waiting, soon]), 'waiting');
        t.close();
        assert.deepEqual(await waiting, []);
        assert.throws(() => t.size(), RangeError);
        assert.throws(() => new lxt.Terminal(lxt.COLOR_MODE_NONE + 1), RangeError);
    },
};

// Nothing a test left may hold the loop: the process ends by itself
setTimeout(() => {
    console.error('the loop did not drain');
    process.exit(1);
}, 10000).unref();
for (const [name, test] of Object.entries(tests)) {
    await test();
    console.log('ok', name);
}
