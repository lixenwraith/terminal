/* TerminalExtra is the page's opt-in add-on, loaded after page.js and passed as
   TerminalPage.open's extend: a mouse selects the screen's text where the program
   leaves the pointer alone, or with a modifier held where it takes it, and the copy
   keys and the browser's own menu copy it. README.md beside this file is its contract. */
(function() {
    'use strict';

    // A word ends at a space, a bracket, a quote or punctuation, and at a line or
    // block glyph (U+2500 to U+259F), which a TUI borders its panes with; a wide
    // rune's second cell, which has no text, ends none
    const SEPARATORS = ' ()[]{}<>\'"`,;:|';
    const MODIFIER = /^(Shift|Control|Alt|AltGraph|Meta|OS|CapsLock|NumLock|ScrollLock|Fn)$/;
    const CLICK_MS = 500;   // the most from one click to the next of a double or triple
    const MENU_MS = 200;    // how long the field stays under a right press after its release

    function separates(ch) {
        const c = ch.codePointAt(0);
        return ch !== '' && SEPARATORS.includes(ch) || c >= 0x2500 && c <= 0x259f;
    }

    // TerminalExtra is the add-on for open's extend; options.select sets the selection
    window.TerminalExtra = function(options) {
        const select = (options && options.select) || {};
        return function(page) { return selection(page, select); };
    };

    /* A selection runs from the cell pressed to the cell let go, or covers the
       rectangle between them; a double click extends it by words, a triple by rows.
       The field holds its text, selected, so the browser's own copy takes it: Cmd+C,
       its menus, and the two chords that the page would otherwise send the program. */
    function selection(page, o) {
        const force = o.force || 'shiftKey';   // takes a press from a program that takes the pointer
        const column = o.column === undefined ? 'altKey' : o.column;   // a rectangle; null for none
        const container = page.container, canvas = page.canvas, input = page.input;

        let sel = null;           // anchor and head cells, a rectangle or not, and the unit: 1 cell, 2 word, 3 row
        let cols = 0, rows = 0;   // the frame it was made on
        let dragging = false;
        let spans = false;        // the press covers more than its cell: it moved, or was a double or triple click
        let clicks = 0, clickAt = -Infinity, clickCell = -1;
        let right = false;        // a right press was taken, and with it its release
        let armed = false;        // the field is under that press, for the browser's menu
        let menuTimer = 0;

        // The highlight inverts what it covers, unless the page sets a color in
        // --terminal-selection and another blend in --terminal-selection-blend
        const layer = container.appendChild(document.createElement('div'));
        layer.style.cssText = 'position:absolute;left:0;top:0;pointer-events:none';
        const boxes = [0, 1, 2].map(function() {
            const box = layer.appendChild(document.createElement('div'));
            box.style.cssText = 'position:absolute;display:none;background:var(--terminal-selection,#fff);' +
                'mix-blend-mode:var(--terminal-selection-blend,difference)';
            return box;
        });

        // edge is the last cell of the word at x on row y, going dir
        function edge(g, x, y, dir) {
            if (separates(page.text(y * g.cols + x))) return x;
            while (x + dir >= 0 && x + dir < g.cols && !separates(page.text(y * g.cols + x + dir))) x += dir;
            return x;
        }

        // range is [x0, y0, x1, y1]: the first and last cells of the text between,
        // or the corners of the rectangle
        function range(g) {
            if (sel.column) {
                return [Math.min(sel.ax, sel.hx), Math.min(sel.ay, sel.hy), Math.max(sel.ax, sel.hx), Math.max(sel.ay, sel.hy)];
            }
            let a = sel.ay * g.cols + sel.ax, h = sel.hy * g.cols + sel.hx;
            if (a > h) [a, h] = [h, a];
            let x0 = a % g.cols, x1 = h % g.cols;
            const y0 = (a - x0) / g.cols, y1 = (h - x1) / g.cols;
            if (sel.unit === 2) {
                x0 = edge(g, x0, y0, -1);
                x1 = edge(g, x1, y1, 1);
            } else if (sel.unit === 3) {
                x0 = 0;
                x1 = g.cols - 1;
            }
            return [x0, y0, x1, y1];
        }

        // text is a line a row, its trailing blanks dropped
        function text() {
            const g = page.grid(), r = range(g), lines = [];
            for (let y = r[1]; y <= r[3]; y++) {
                const from = sel.column || y === r[1] ? r[0] : 0, to = sel.column || y === r[3] ? r[2] : g.cols - 1;
                let line = '';
                for (let x = from; x <= to; x++) line += page.text(y * g.cols + x);
                lines.push(line.replace(/ +$/, ''));
            }
            return lines.join('\n');
        }

        // paint covers the rectangle, or the first row's tail, the rows between and
        // the last row's head
        function paint() {
            for (const box of boxes) box.style.display = 'none';
            if (!sel) return;
            const g = page.grid(), r = range(g), left = canvas.offsetLeft + g.x, top = canvas.offsetTop + g.y;
            function show(box, x0, y0, x1, y1) {
                if (x1 < x0 || y1 < y0) return;
                const s = box.style;
                s.left = left + x0 * g.w + 'px';
                s.top = top + y0 * g.h + 'px';
                s.width = (x1 - x0 + 1) * g.w + 'px';
                s.height = (y1 - y0 + 1) * g.h + 'px';
                s.display = 'block';
            }
            if (sel.column || r[1] === r[3]) return show(boxes[0], r[0], r[1], r[2], r[3]);
            show(boxes[0], r[0], r[1], g.cols - 1, r[1]);
            show(boxes[1], 0, r[1] + 1, g.cols - 1, r[3] - 1);
            show(boxes[2], 0, r[3], r[2], r[3]);
        }

        function hold() {
            input.value = text();
            input.select();
        }

        function clear() {
            if (!sel) return;
            sel = null;
            dragging = false;
            input.value = '';
            paint();
        }

        // moved is a frame of another size than the selection's: its cells moved
        function moved() {
            const g = page.grid();
            return g.cols !== cols || g.rows !== rows;
        }

        // A mouse press the add-on takes: any where the program leaves the pointer
        // alone, one with force held where it takes it
        function wants(e) {
            return e.pointerType !== 'touch' && (!page.pointer() || e[force]);
        }

        // press keeps a press from the page, doing what the page does with any
        function press(e) {
            e.stopImmediatePropagation();
            e.preventDefault();
            page.gesture();
            input.focus({ preventScroll: true });
        }

        /* The browser's menu offers Copy and Paste where a right press lands on the
           field, which moves there, its text selected, as xterm.js's does. It goes back
           once the menu's event has passed, else a moment after the release or at the
           next move or press: Firefox shows its own menu on Shift with no event. */
        function place(e) {
            const box = container.getBoundingClientRect(), s = input.style;
            s.left = e.clientX - box.left - 10 + 'px';
            s.top = e.clientY - box.top - 10 + 'px';
        }

        function arm(e) {
            const s = input.style;
            place(e);
            s.width = s.height = '20px';
            s.pointerEvents = 'auto';
            s.zIndex = '1000';
            if (sel) hold();
            armed = true;
        }

        function unmenu() {
            clearTimeout(menuTimer);
            if (!armed) return;
            armed = false;
            const s = input.style;
            s.left = s.top = s.width = s.height = s.pointerEvents = s.zIndex = '';
        }

        // release ends a drag: a press that covered its own cell alone selects nothing
        function release() {
            dragging = false;
            if (!spans) return clear();
            hold();
            if (o.copyOnSelect) document.execCommand('copy');
        }

        container.addEventListener('pointerdown', function(e) {
            if (armed && e.target === input) {   // the canvas's press, on the field a menu left there
                unmenu();
                e.stopImmediatePropagation();
                e.preventDefault();
                canvas.dispatchEvent(new PointerEvent(e.type, e));
                return;
            }
            unmenu();
            right = false;
            if (e.button === 2) {
                if (!wants(e)) return;
                press(e);
                right = true;
                arm(e);
                return;
            }
            if (e.button !== 0) return;
            const g = page.grid();
            if (!wants(e) || !g.cols) return clear();   // the program's press, as a click elsewhere, ends it
            press(e);
            const [x, y] = page.cellAt(e), at = y * g.cols + x;
            clicks = e.timeStamp - clickAt <= CLICK_MS && at === clickCell ? clicks % 3 + 1 : 1;
            clickAt = e.timeStamp;
            clickCell = at;
            sel = { ax: x, ay: y, hx: x, hy: y, column: !!column && e[column], unit: clicks };
            cols = g.cols;
            rows = g.rows;
            dragging = true;
            spans = clicks > 1;
            try {
                canvas.setPointerCapture(e.pointerId);
            } catch (err) {
                // a pointer the browser no longer counts active: the press still selects
            }
            paint();
        }, true);

        container.addEventListener('pointermove', function(e) {
            if (right) {
                if (e.buttons & 2) {   // the press taken, its moves too
                    e.stopImmediatePropagation();
                    if (armed) place(e);
                    return;
                }
                right = false;   // its release went to the menu
                unmenu();
            }
            if (!dragging) return;
            if (!(e.buttons & 1)) return release();   // its release went elsewhere, to another window
            e.stopImmediatePropagation();
            const [x, y] = page.cellAt(e);
            if (x === sel.hx && y === sel.hy) return;
            sel.hx = x;
            sel.hy = y;
            spans = true;
            paint();
        }, true);

        function up(e) {
            if (right && e.button === 2) {
                right = false;
                e.stopImmediatePropagation();
                page.gesture();
                menuTimer = setTimeout(unmenu, MENU_MS);
                return;
            }
            if (!dragging || e.type === 'pointerup' && e.button !== 0) return;
            e.stopImmediatePropagation();
            page.gesture();
            release();
        }
        container.addEventListener('pointerup', up, true);
        container.addEventListener('pointercancel', up, true);

        // Only a menu over the field is the browser's; the page prevents any other
        container.addEventListener('contextmenu', function(e) {
            if (!armed) return;
            e.stopImmediatePropagation();
            setTimeout(unmenu, 0);
        }, true);

        // Ctrl+Insert and Ctrl+Shift+C copy; any other key for the program ends the
        // selection, as typing does in a terminal
        container.addEventListener('keydown', function(e) {
            unmenu();
            if (!sel) return;
            const chord = e.ctrlKey && !e.altKey && !e.metaKey &&
                (e.key === 'Insert' && !e.shiftKey || e.shiftKey && (e.key === 'C' || e.key === 'c'));
            if (chord) {
                e.stopImmediatePropagation();
                e.preventDefault();
                page.gesture();
                hold();
                document.execCommand('copy');
            } else if (!e.metaKey && !e.altKey && !MODIFIER.test(e.key)) {
                clear();
            }
        }, true);

        return {
            frame: function() {
                if (sel && moved()) clear();
            },
            fit: function() {
                if (sel && moved()) clear();
                else paint();
            },
        };
    }
})();
