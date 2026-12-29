// A session on the terminal capi/testdata/host.py plays, under Node, Bun or Deno:
// a title, a copy, a bell and a frame drawn, a cluster, an underline's color and a
// link in it, then from the loop a key, Ctrl+C as a
// key, a resize, a key in full and a kill as the event to close by, the loop left
// with nothing to hold it
import fs from 'node:fs';
import process from 'node:process';
import * as lxt from '@lixenwraith/lxt';

const say = line => fs.appendFileSync(process.env.LXT_REPORT, line + '\n');

function want(ok, what) {
    if (ok) return;
    say('fail ' + what);
    process.exit(1);
}

const t = new lxt.Terminal(lxt.COLOR_MODE_TRUE_COLOR).init();

async function first(type) {
    for (;;) {
        for (const ev of await t.poll()) if (ev.type === type) return ev;
    }
}

const { cols, rows } = t.size();
want(cols === 80 && rows === 24, `size ${cols}x${rows}`);
const f = t.frame();
f.fill(0x101418);
f.text(0, 0, 'X', 0xffb000);
t.setTitle('a t\u00eftle\x1b');
want(t.copy(lxt.SELECTION_CLIPBOARD, 'copied \u00e9') === true, 'a copy did not go');
want(t.copy(lxt.SELECTION_CLIPBOARD, 'x'.repeat((512 << 10) + 1)) === false, 'a copy past 512 KiB went');
t.bell();
t.setCursorShape(lxt.CURSOR_BAR);
t.setCursorColor(0xff8000);
t.showCursor(true);
f.set(1, 0, lxt.CLUSTER_FIRST, 0xffffff, 0x101418);
f.text(2, 0, 'ul', 0xffffff, null, lxt.ATTR_UNDERLINE);
f.setExtra(2, 0, 0, 0x010203, lxt.UNDER_RGB);
f.setExtra(3, 0, 7);
want(t.setCluster(lxt.CLUSTER_FIRST, 'e\u0301') && t.setLink(7, 'u:7'), 'a name was refused');
t.flush(f);
t.askColors(1, lxt.COLOR_BACKGROUND);
let ev = await first(lxt.EVENT_COLORS);
want(t.color(lxt.COLOR_BACKGROUND) === 0xfffff0 && t.color(1) === null, `the background is ${t.color(lxt.COLOR_BACKGROUND)}`);
say('drawn');
ev = await first(lxt.EVENT_KEY);
want(ev.key === lxt.KEY_RUNE && ev.rune === 0x71 && ev.action === lxt.KEY_PRESS, `key ${JSON.stringify(ev)}`);
say('key');
ev = await first(lxt.EVENT_KEY);
want(ev.key === lxt.KEY_CTRL_C, `Ctrl+C came as ${JSON.stringify(ev)}`);
say('ctrl-c');
ev = await first(lxt.EVENT_RESIZE);
want(ev.x === 100 && ev.y === 30 && t.size().cols === 100, `resize ${JSON.stringify(ev)}`);
t.flush(t.frame());
t.setKeyReport(lxt.KEY_REPORT_FULL, 0);
ev = await first(lxt.EVENT_KEY_REPORT);
want(ev.report === lxt.KEY_REPORT_FULL, `key report ${JSON.stringify(ev)}`);
say('resized');
ev = await first(lxt.EVENT_KEY);
want(ev.rune === 0x72 && ev.shifted === 0x52 && ev.mods === lxt.MOD_SHIFT && ev.report === lxt.KEY_REPORT_FULL &&
    new TextDecoder().decode(ev.text) === 'R', `a key in full came as ${JSON.stringify(ev)}`);
say('kill');
await first(lxt.EVENT_CLOSED);
t.close();
say('done');
