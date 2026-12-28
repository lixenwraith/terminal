/* TerminalPage is the page a program built on lixenwraith/terminal runs in: it
   draws the frames the program's Worker (worker.js) hands it and reports keys,
   text, the pointer and its size back. README.md beside this file is its contract. */
(function() {
    'use strict';

    /* A touch-first screen (phone, tablet), decided once at load, keeps the system
       keyboard down on taps: the page's own script or three taps on the bar raise
       it. A cell is CELL CSS pixels tall and half as wide until open, the program or
       a zoom names another: a pinch, or Ctrl and the wheel, within the program's
       range, ZOOM where it names none. */
    const touch = matchMedia('(pointer: coarse)').matches;
    const CELL = 16;
    const ZOOM = { least: 4, most: 40, step: 0.5 };
    const FONT = '"JetBrains Mono", "Fira Code", "SF Mono", Menlo, "DejaVu Sans Mono", Consolas, monospace';
    const FACE = 'TerminalPage';   // the family a program's own font is loaded as
    const CALLBACKS = ['progress', 'compiling', 'ready', 'frame', 'message', 'keep', 'gesture',
        'keyboard', 'notice', 'exit', 'failed'];

    let container, canvas, input, strip;   // open's elements; the key strip may be null
    const on = {};          // open's callbacks, each a function
    let stack = FONT;       // the page's own fonts
    let font = FONT;        // what glyphs are drawn in: the program's face, if any, then stack
    let cellBase = CELL;    // the cell the grid is fitted at
    let program;            // the Worker running Go, see worker.js; null once stopped
    let local = null;       // the program where it is the page's own script (open's program)
    let drawer;             // the screen, below
    let cols = 0, rows = 0; // the grid the page reported to Go
    let ext = null;         // an add-on's frame and fit (open's extend), null without one

    // Posts an event to the program; before Go starts, the start message carries the grid.
    function send(ev) {
        if (local) local(ev);
        else if (program) program.postMessage({ type: 'event', event: ev });
    }

    // tell calls back once open has returned its page, which the callback may use
    function tell(name, ...args) {
        Promise.resolve().then(function() { on[name](...args); });
    }

    // === The screen ===
    /* One WebGL quad over the frame. A fragment finds its cell in four data textures, its
       colors, glyph slot, lines and underline's own color, and mixes the colors by their
       masks, rasterized at the cell's device size: pixel for pixel at any zoom. A frame is
       the cells changed since the last (terminal.RuneFrame): index, rune, foreground and
       background, each color under a byte of the attributes, then the lines' own. */
    const VERTEX = `
attribute vec2 a_pos;
uniform vec4 u_quad;
varying vec2 v_uv;
void main() {
    v_uv = a_pos;
    gl_Position = vec4(u_quad.xy + a_pos * u_quad.zw, 0.0, 1.0);
}`;
    const FRAGMENT = `
#ifdef GL_FRAGMENT_PRECISION_HIGH
precision highp float;
#else
precision mediump float;
#endif
uniform sampler2D u_fg;
uniform sampler2D u_bg;
uniform sampler2D u_lines;
uniform sampler2D u_under;
uniform sampler2D u_mask;
uniform vec2 u_grid;
uniform vec4 u_src;
uniform vec2 u_slots;
uniform vec4 u_ink;
uniform vec4 u_over;
varying vec2 v_uv;
float mask(float slot, vec2 at) {
    return texture2D(u_mask, (vec2(mod(slot, u_slots.x), floor(slot / u_slots.x)) + at) / u_slots).a;
}
void main() {
    vec2 pos = u_src.xy + v_uv * u_src.zw;
    vec2 cuv = (floor(pos) + 0.5) / u_grid;
    vec4 fg = texture2D(u_fg, cuv);
    vec4 bg = texture2D(u_bg, cuv);
    float slot = floor(fg.a * 255.0 + 0.5) + floor(bg.a * 255.0 + 0.5) * 256.0 - 1.0;
    float m = 0.0;
    if (slot >= 0.0) {
        if (slot >= u_slots.x * u_slots.y) slot = 0.0;
        m = mask(slot, fract(pos));
    }
    // In 64ths and whole levels, as glyph's raster mixes, so a glyph the program drew is its pixels
    m = floor(m * 64.0 + 0.5);
    vec3 rgb = floor(((64.0 - m) * floor(bg.rgb * 255.0 + 0.5) + m * floor(fg.rgb * 255.0 + 0.5) + 32.5) / 64.0) / 255.0;
    float lines = floor(texture2D(u_lines, cuv).a * 255.0 + 0.5);
    if (mod(lines, 8.0) > 0.0) {
        vec3 under = fg.rgb;
        if (lines >= 64.0) under = texture2D(u_under, cuv).rgb;
        rgb = mix(rgb, under, mask(mod(lines, 8.0), fract(pos)));
    }
    if (mod(lines, 16.0) >= 8.0) rgb = mix(rgb, fg.rgb, mask(5.0, fract(pos)));
    lines = mod(lines, 64.0);
    if (lines >= 16.0) {
        vec2 at = u_over.xy;   // the mask's slot of the cursor's line, and of a pair's right half
        if (lines >= 32.0) at = u_over.zw;
        rgb = mix(rgb, mix(fg.rgb, u_ink.rgb, u_ink.a), texture2D(u_mask, (at + fract(pos)) / u_slots).a);
    }
    gl_FragColor = vec4(rgb, 1.0);
}`;

    /* The glyphs are the page's: a rune takes the next slot in the first frame that
       brings it in a style, and both drawers read its mask from one canvas of slots.
       Slot 0 is U+FFFD, which a rune the mask has no room for draws as; a blank has
       none. A cell keeps its slot and 1 in two bytes, hence SLOTS_MOST. */
    const SLOTS_MOST = 0xfffe;
    // Slots 1 to LINES are an underline single, double, curly and dotted, a
    // strikethrough, the cursor's underline and bar, and its hollow block, whole and a
    // pair's halves. A cell keeps its underline's in a byte, STRUCK, OVER where the cursor's
    // line lies, with RIGHT around a pair's right half, and OWN, for an underline in a color
    // of its own
    const LINES = 10, STRUCK = 8, OVER = 16, RIGHT = 32, OWN = 64;
    // A record's attributes, as Go's Attr has them, and the cursor over its cell
    const BOLD = 1, ITALIC = 4, UNDERLINE = 8, CURSOR = 6, STRIKETHROUGH = 0x400, SHAPE = 11, WIDE = 0x2000, SPACER = 0x4000;
    // Where a cell's index would be behind a frame's records: the cursor's color follows
    const INK = 0xfffffffe;
    // A glyph's key is its code point, or from CLUSTERS on a cluster's number, and STYLE
    // times what it is drawn in: 1 bold, 2 italic, and of a pair's two cells 4 the left
    // and 8 the right
    const CLUSTERS = 0x110000, STYLE = 0x200000;
    const clusters = new Map();   // the text of each cluster the program named, by number
    const MASK_MOST = 4096;   // px a side of the mask: what every browser's 2D canvas holds
    const glyphs = {
        slots: new Map([[0xfffd, 0]]),   // key to slot
        keys: [0xfffd, ...Array(LINES).fill(0)],   // by slot, none for a line
        canvas: document.createElement('canvas'),
        cols: 1, rows: 0,                // the mask's slots a row, and its rows
        drawn: 0,                        // the slots it holds
        stale: new Set(),                // those of them whose cluster or mask was given again since
        given: new Map(),                // by key, the masks the program drew at this cell
        limit: MASK_MOST,                // px a side: a GPU's texture limit, where lower
    };

    // slotOf is a glyph's slot, taken the first time it is asked for; -1 for a blank
    function slotOf(rune, attrs) {
        if (rune === 0 || rune === 32) return -1;
        if (rune >= CLUSTERS && !clusters.has(rune)) rune = 0xfffd;
        const key = rune + STYLE * (attrs & BOLD | (attrs & ITALIC) >> 1 | (attrs & (WIDE | SPACER)) >> 11);
        let slot = glyphs.slots.get(key);
        if (slot === undefined) {
            if (glyphs.keys.length >= SLOTS_MOST) return 0;
            slot = glyphs.keys.length;
            glyphs.slots.set(key, slot);
            glyphs.keys.push(key);
        }
        return slot;
    }

    // named is the text a code point or a cluster's number draws
    function named(rune) {
        return rune < CLUSTERS ? String.fromCodePoint(rune) : clusters.get(rune) || '\ufffd';
    }

    // textOf is the text a slot draws, a pair's in its left cell alone
    function textOf(slot) {
        const key = glyphs.keys[slot];
        return key >= 8 * STYLE ? '' : named(key % STYLE);
    }

    // nameCluster has n draw text from the next frame on, in the slots it has too
    function nameCluster(n, text) {
        if (text) clusters.set(n, text);
        else clusters.delete(n);
        for (let style = 0; style < 16; style++) {
            const slot = glyphs.slots.get(n + STYLE * style);
            if (slot !== undefined) glyphs.stale.add(slot);
        }
    }

    // takeGlyphs takes the glyphs a program drew for its frame's cells (README.md, The
    // bridge), but for those of a cell the page has left since, which it is sent anew
    function takeGlyphs(data, cw, ch) {
        const size = cw * ch, head = new Uint32Array(data.slice(0, 8).buffer);
        if (head[0] !== cw || head[1] !== ch) return;
        const view = new DataView(data.buffer, data.byteOffset, data.byteLength);
        for (let at = 8; at < data.length; at += 4 + size) {
            const key = view.getUint32(at, true), slot = glyphs.slots.get(key);
            glyphs.given.set(key, data.subarray(at + 4, at + 4 + size));
            if (slot !== undefined) glyphs.stale.add(slot);
        }
    }

    /* rasterizeMask draws the glyphs the mask lacks or holds stale, white on
       transparent, at the cell's device size, and every one again once it grew a row or
       `all` says the cell or the font changed; it reports whether it drew. A row holds
       the slots that fit the limit, a power of two, which a shader divides by exactly;
       the rows grow to that limit too, and a slot past them draws as slot 0. */
    function rasterizeMask(cw, ch, all) {
        const n = glyphs.keys.length, c = glyphs.canvas;
        let slotCols = 1;
        while (slotCols * 2 * cw <= glyphs.limit) slotCols *= 2;
        const slotRows = Math.min(Math.max(1, Math.floor(glyphs.limit / ch)), Math.ceil(n / slotCols));
        let from = glyphs.drawn;
        if (all || slotCols !== glyphs.cols || slotRows !== glyphs.rows) {
            glyphs.cols = slotCols;
            glyphs.rows = slotRows;
            c.width = slotCols * cw;   // which clears it
            c.height = slotRows * ch;
            from = 0;
        }
        const to = Math.min(n, slotCols * slotRows), slots = [];
        for (const slot of glyphs.stale) if (slot < Math.min(from, to)) slots.push(slot);
        glyphs.stale.clear();
        for (let i = from; i < to; i++) slots.push(i);
        glyphs.drawn = n;
        if (!slots.length) return false;
        drawGlyphs(c.getContext('2d'), cw, ch, slots);
        return true;
    }

    /* drawGlyphs draws slots over what they hold, slot i at column i % glyphs.cols: the
       font sized so its advance is the cell's width, then stretched to its height, so
       box-drawing glyphs meet their neighbors, and each glyph centered in its cell, or its
       two, and clipped to the slot's. The browser makes a bold or italic the font lacks. A
       cluster is one string, in one cell less U+FE0F, which asks for an emoji's two. A glyph
       the program gave a mask of is that. */
    function drawGlyphs(ctx, cw, ch, slots) {
        const slotCols = glyphs.cols;
        ctx.font = ch + 'px ' + font;
        let m = ctx.measureText('M');
        const size = Math.max(1, ch * cw / (m.width || ch));
        ctx.font = size + 'px ' + font;
        m = ctx.measureText('M');
        const asc = m.fontBoundingBoxAscent || size * 0.8;
        const desc = m.fontBoundingBoxDescent || size * 0.2;
        const sy = ch / (asc + desc);
        ctx.fillStyle = '#fff';
        ctx.textBaseline = 'alphabetic';
        let set = 0;   // the style the font is set to
        for (const i of slots) {
            const x = (i % slotCols) * cw, y = Math.floor(i / slotCols) * ch;
            ctx.clearRect(x, y, cw, ch);
            if (i > 0 && i <= LINES) {
                for (const [bx, by, w, h] of lineBars(i - 1, cw, ch)) ctx.fillRect(x + bx, y + by, w, h);
                continue;
            }
            const given = glyphs.given.get(glyphs.keys[i]);
            if (given) {
                const image = ctx.createImageData(cw, ch);
                image.data.fill(255);
                for (let p = 0; p < given.length; p++) image.data[4 * p + 3] = given[p];
                ctx.putImageData(image, x, y);
                continue;
            }
            const style = Math.floor(glyphs.keys[i] / STYLE), whole = named(glyphs.keys[i] % STYLE);
            const text = style < 4 ? whole.replace(/\ufe0f/g, '') : whole;
            if ((style & 3) !== set) {
                set = style & 3;
                ctx.font = (set & 2 ? 'italic ' : '') + (set & 1 ? 'bold ' : '') + size + 'px ' + font;
            }
            const box = style >= 4 ? 2 * cw : cw;
            ctx.save();
            ctx.beginPath();
            ctx.rect(x, y, cw, ch);
            ctx.clip();
            ctx.setTransform(1, 0, 0, sy, 0, 0);
            ctx.fillText(text, x - (style >= 8 ? cw : 0) + (box - ctx.measureText(text).width) / 2, y / sy + asc);
            ctx.restore();
            if (EMOJI.test(text)) shade(ctx, x, y, cw, ch);
        }
    }

    /* shade makes a mask of the colors an emoji is drawn in, a pixel covered as far as
       it is bright: a cell has one color, and by its outline a face is a disc. */
    const EMOJI = /\p{Emoji_Presentation}|\ufe0f/u;
    function shade(ctx, x, y, cw, ch) {
        const image = ctx.getImageData(x, y, cw, ch), px = image.data;
        for (let i = 0; i < px.length; i += 4) {
            px[i + 3] = px[i + 3] * (px[i] * 77 + px[i + 1] * 151 + px[i + 2] * 28) / 65280;
            px[i] = px[i + 1] = px[i + 2] = 255;
        }
        ctx.putImageData(image, x, y);
    }

    /* lineBars is a line in a cell of cw by ch pixels as [x, y, w, h] each, on the
       pixels glyph's raster has it on (glyph/README.md): an underline single, double,
       curly or dotted, a strikethrough, or the cursor's underline, bar or hollow block,
       whole or a pair's left or right half. */
    function lineBars(kind, cw, ch) {
        const thick = Math.max(1, ch + 8 >> 4), under = Math.max(2, Math.floor(ch / 5));
        const thin = Math.max(1, Math.floor(under / 3)), y = ch - under + (under - thick + 1 >> 1);
        const bars = [];
        const add = function(x, y, w, h) {
            const top = Math.max(y, 0), foot = Math.min(y + h, ch);
            if (top < foot) bars.push([x, top, w, foot - top]);
        };
        if (kind === 0) {
            add(0, y, cw, thick);
        } else if (kind === 1) {
            const top = ch - Math.max(under, 3 * thin);
            add(0, top, cw, thin);
            add(0, top + 2 * thin, cw, thin);
        } else if (kind === 2) {
            const rise = Math.max(Math.min(under - thin, cw * thin >> 2), 1), whole = cw * cw;
            for (let x = 0; x < cw; x++) {
                const off = Math.abs(2 * x + 1 - cw);
                const fall = 2 * off > cw ? 2 * (cw - off) * (cw - off) : whole - 2 * off * off;
                add(x, ch - under + Math.floor((2 * rise * fall + whole) / (2 * whole)), 1, thin);
            }
        } else if (kind === 3) {
            const n = Math.max(1, Math.floor(cw / (2 * thick)));
            for (let i = 0; i < n; i++) add(Math.floor(i * cw / n), y, Math.min(thick, cw), thick);
        } else if (kind === 4) {
            add(0, Math.floor(ch * 11 / 10) - thick >> 1, cw, thick);
        } else if (kind === 5) {
            const foot = Math.max(1, ch + 4 >> 3);
            add(0, ch - foot, cw, foot);
        } else if (kind === 6) {
            add(0, 0, Math.max(1, cw + 4 >> 3), ch);
        } else {
            const side = Math.min(thick, cw);
            add(0, 0, cw, thick);
            add(0, ch - thick, cw, thick);
            if (kind !== 9) add(0, 0, side, ch);
            if (kind !== 8) add(cw - side, 0, side, ch);
        }
        return bars;
    }

    // applyFrame takes a frame into a drawer's cell arrays: the cells changed since the
    // one held, or all after a resize, their underlines' own colors, which come behind them in
    // the same order, and that of the cursor's line; it returns the changed indices
    function applyFrame(d, data) {
        const w = new Uint32Array(data.buffer, data.byteOffset, data.byteLength >> 2);
        const cols = w[0], rows = w[1], n = w[2];
        if (cols !== d.cols || rows !== d.rows) {
            d.cols = cols;
            d.rows = rows;
            d.fg = new Uint8Array(cols * rows * 4);
            d.bg = new Uint8Array(cols * rows * 4);
            d.lines = new Uint8Array(cols * rows);
            d.under = null;
            d.resized();
        }
        const fg = d.fg, bg = d.bg, changed = new Uint32Array(n);
        let own = 3 + 4 * n;
        for (let i = 0, at = 3; i < n; i++, at += 4) {
            const idx = w[at], o = idx * 4, f = w[at + 2], b = w[at + 3], attrs = f >>> 24 | b >>> 24 << 8;
            const slot = slotOf(w[at + 1], attrs) + 1;
            const over = attrs >> CURSOR & 3, half = over < 3 ? 0 : attrs & WIDE ? 1 : attrs & SPACER ? 2 : 0;
            if (over) d.over[half >> 1] = 5 + over + half;
            d.lines[idx] = (attrs & UNDERLINE ? 1 + (attrs >> SHAPE & 3) : 0) | (attrs & STRIKETHROUGH ? STRUCK : 0) |
                (over ? OVER : 0) | (half > 1 ? RIGHT : 0);
            if (w[own] === idx) {
                const c = w[own + 1], under = d.under || (d.under = new Uint8Array(cols * rows * 4));
                under[o] = c >>> 16 & 255; under[o + 1] = c >>> 8 & 255; under[o + 2] = c & 255;
                d.lines[idx] |= OWN;
                own += 2;
            }
            fg[o] = f >>> 16 & 255; fg[o + 1] = f >>> 8 & 255; fg[o + 2] = f & 255; fg[o + 3] = slot & 255;
            bg[o] = b >>> 16 & 255; bg[o + 1] = b >>> 8 & 255; bg[o + 2] = b & 255; bg[o + 3] = slot >>> 8 & 255;
            changed[i] = idx;
        }
        d.ink = null;
        for (; own + 1 < w.length; own += 2) {   // the colors that are no cell's, one unknown passed over
            const c = w[own + 1];
            if (w[own] === INK) d.ink = [c >>> 16 & 255, c >>> 8 & 255, c & 255];
        }
        return changed;
    }

    // The frame a drawer holds in device pixels, and where it is drawn: at the top,
    // centered when narrower than the canvas
    function frameOf(d) { return [d.cols * d.cw, d.rows * d.ch]; }
    function originOf(d) { return [Math.max(0, Math.floor((canvas.width - d.cols * d.cw) / 2)), 0]; }

    /* While a keyboard covers the canvas's bottom `covered` device pixels, the last
       row, where a program keeps its input, is drawn again just above it at twice its
       size: its left half fills the frame's width, and the program, told of the
       keyboard, keeps its input to that half. Null with no keyboard. */
    let covered = 0;
    function stripOf(d) {
        if (!covered || !d.cols) return null;
        const half = Math.floor(d.cols / 2), [ox] = originOf(d), bottom = canvas.height - covered;
        return { cols: half, row: d.rows - 1, x: ox, y: bottom - 2 * d.ch, w: 2 * half * d.cw, h: 2 * d.ch };
    }

    // setCovered keeps the device pixels a keyboard covers, tells Go the grid's rows
    // it and the strip hide, and draws the strip where it now belongs; fit calls it
    // again as the grid changes under a keyboard
    let coveredRows = 0;
    function setCovered(px) {
        px = Math.max(0, px);
        const ch = drawer.ch || 1;
        const hidden = px ? Math.min(rows, Math.max(1, rows - Math.floor((canvas.height - px - 2 * ch) / ch))) : 0;
        if (hidden !== coveredRows) {
            coveredRows = hidden;
            send({ type: 'covered', rows: hidden });
        }
        if (px === covered) return;
        covered = px;
        drawer.draw();
    }

    function Drawer(canvas) {
        const gl = canvas.getContext('webgl', { alpha: false, antialias: false, depth: false, stencil: false });
        if (!gl) throw new Error('WebGL is unavailable');
        this.gl = gl;
        this.cw = 0; this.ch = 0;       // a cell in device pixels
        this.cols = 0; this.rows = 0;   // the frame held
        this.fg = null; this.bg = null; // its cells: RGB and a byte of the slot each
        this.lines = null;              // and the lines over them
        this.under = null;              // an underline's own color, null while none has one
        this.ink = null;                // that of the cursor's line, null for its cell's
        this.over = [0, 0];             // the slots of that line, the second a pair's right half's
        this.dirty = false;
        this.lost = false;
        canvas.addEventListener('webglcontextlost', e => { e.preventDefault(); this.lost = true; });
        canvas.addEventListener('webglcontextrestored', () => {
            this.lost = false;
            this.setup();
            this.rasterize(false);
            this.dirty = true;
            this.draw();
            send({ type: 'sync' });
        });
        this.setup();
    }

    Drawer.prototype.setup = function() {
        const gl = this.gl;
        const program = gl.createProgram();
        for (const [kind, src] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, FRAGMENT]]) {
            const shader = gl.createShader(kind);
            gl.shaderSource(shader, src);
            gl.compileShader(shader);
            if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS) && !gl.isContextLost()) {
                throw new Error('shader: ' + gl.getShaderInfoLog(shader));
            }
            gl.attachShader(program, shader);
        }
        gl.linkProgram(program);
        if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
            throw new Error('shader: ' + gl.getProgramInfoLog(program));
        }
        gl.useProgram(program);
        gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
        gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([0, 0, 1, 0, 0, 1, 1, 1]), gl.STATIC_DRAW);
        const pos = gl.getAttribLocation(program, 'a_pos');
        gl.enableVertexAttribArray(pos);
        gl.vertexAttribPointer(pos, 2, gl.FLOAT, false, 0, 0);
        this.u = {};
        for (const name of ['u_quad', 'u_grid', 'u_src', 'u_slots', 'u_fg', 'u_bg', 'u_mask', 'u_lines', 'u_under', 'u_ink', 'u_over']) {
            this.u[name] = gl.getUniformLocation(program, name);
        }
        this.tex = {};
        gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);   // a row of lines is as many bytes as cells
        [['u_fg', 0], ['u_bg', 1], ['u_mask', 2], ['u_lines', 3], ['u_under', 4]].forEach(([name, unit]) => {
            const t = gl.createTexture();
            gl.activeTexture(gl.TEXTURE0 + unit);
            gl.bindTexture(gl.TEXTURE_2D, t);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
            gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
            gl.uniform1i(this.u[name], unit);
            this.tex[name] = t;
        });
        gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);   // until a cell has a color
        gl.clearColor(0, 0, 0, 1);
        glyphs.limit = Math.min(MASK_MOST, gl.getParameter(gl.MAX_TEXTURE_SIZE) || MASK_MOST);
        this.masked = false;   // the texture holds the mask as the canvas has it
    };

    // rasterize brings the mask to the runes known and uploads it when it changed; a
    // lost context's is uploaded as it comes back
    Drawer.prototype.rasterize = function(all) {
        if (!this.cw) return;
        const drew = rasterizeMask(this.cw, this.ch, all);
        if (this.lost || this.masked && !drew) return;
        const gl = this.gl;
        gl.activeTexture(gl.TEXTURE2);
        gl.bindTexture(gl.TEXTURE_2D, this.tex.u_mask);
        gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, glyphs.canvas);
        gl.uniform2f(this.u.u_slots, glyphs.cols, glyphs.rows);
        this.masked = true;
    };

    Drawer.prototype.resized = function() {};
    Drawer.prototype.apply = function(data) {
        applyFrame(this, data);
        this.rasterize(false);
        this.dirty = true;
    };
    Drawer.prototype.frame = function() { return frameOf(this); };
    Drawer.prototype.origin = function() { return originOf(this); };

    Drawer.prototype.draw = function() {
        const gl = this.gl;
        if (this.lost) return;
        const W = canvas.width, H = canvas.height;
        gl.viewport(0, 0, W, H);
        gl.clear(gl.COLOR_BUFFER_BIT);
        if (!this.cols || !this.masked) return;
        if (this.dirty) {
            gl.activeTexture(gl.TEXTURE0);
            gl.bindTexture(gl.TEXTURE_2D, this.tex.u_fg);
            gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, this.cols, this.rows, 0, gl.RGBA, gl.UNSIGNED_BYTE, this.fg);
            gl.activeTexture(gl.TEXTURE1);
            gl.bindTexture(gl.TEXTURE_2D, this.tex.u_bg);
            gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, this.cols, this.rows, 0, gl.RGBA, gl.UNSIGNED_BYTE, this.bg);
            gl.activeTexture(gl.TEXTURE3);
            gl.bindTexture(gl.TEXTURE_2D, this.tex.u_lines);
            gl.texImage2D(gl.TEXTURE_2D, 0, gl.ALPHA, this.cols, this.rows, 0, gl.ALPHA, gl.UNSIGNED_BYTE, this.lines);
            if (this.under) {
                gl.activeTexture(gl.TEXTURE4);
                gl.bindTexture(gl.TEXTURE_2D, this.tex.u_under);
                gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, this.cols, this.rows, 0, gl.RGBA, gl.UNSIGNED_BYTE, this.under);
            }
            gl.uniform2f(this.u.u_grid, this.cols, this.rows);
            const ink = this.ink || [0, 0, 0];
            gl.uniform4f(this.u.u_ink, ink[0] / 255, ink[1] / 255, ink[2] / 255, this.ink ? 1 : 0);
            this.dirty = false;
        }
        gl.uniform4f(this.u.u_over, ...this.over.flatMap(slot => [slot % glyphs.cols, Math.floor(slot / glyphs.cols)]));
        const [fw, fh] = this.frame(), [ox, oy] = this.origin();
        gl.uniform4f(this.u.u_quad, -1 + 2 * ox / W, 1 - 2 * oy / H, 2 * fw / W, -2 * fh / H);
        gl.uniform4f(this.u.u_src, 0, 0, this.cols, this.rows);
        gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
        const s = stripOf(this);
        if (s) {
            gl.uniform4f(this.u.u_quad, -1 + 2 * s.x / W, 1 - 2 * s.y / H, 2 * s.w / W, -2 * s.h / H);
            gl.uniform4f(this.u.u_src, 0, s.row, s.cols, 1);
            gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
        }
    };

    /* Painter is the screen without WebGL: each changed cell's background and then
       its glyph and its lines, cut from the mask and tinted through a scratch cell,
       painted into a picture the frame's size that is then drawn on the canvas. Slower
       on a large grid, which the page says once at the start. */
    function Painter(canvas) {
        this.ctx = canvas.getContext('2d', { alpha: false });
        if (!this.ctx) throw new Error('Canvas 2D is unavailable');
        this.cw = 0; this.ch = 0;
        this.cols = 0; this.rows = 0;
        this.fg = null; this.bg = null; this.lines = null; this.under = null; this.ink = null; this.over = [0, 0];
        this.masked = false;
        this.lost = false;
        this.picture = document.createElement('canvas');
        this.pic = this.picture.getContext('2d', { alpha: false });
        this.scratch = document.createElement('canvas');
        this.sc = this.scratch.getContext('2d');
    }

    // rasterize brings the mask to the runes known and, with all of it drawn again,
    // paints every cell again from it
    Painter.prototype.rasterize = function(all) {
        if (!this.cw) return;
        rasterizeMask(this.cw, this.ch, all);
        this.masked = true;
        if (!all) return;
        this.scratch.width = this.cw;
        this.scratch.height = this.ch;
        this.resized();
        if (this.fg) for (let i = 0; i < this.cols * this.rows; i++) this.paint(i);
    };

    Painter.prototype.resized = function() {
        const [fw, fh] = this.frame();
        this.picture.width = Math.max(1, fw);
        this.picture.height = Math.max(1, fh);
        this.pic.fillStyle = '#000';
        this.pic.fillRect(0, 0, this.picture.width, this.picture.height);
    };

    Painter.prototype.apply = function(data) {
        const changed = applyFrame(this, data);
        if (!this.masked) return;
        const renamed = glyphs.stale.size > 0;   // a cell of one is painted anew, changed or not
        this.rasterize(false);
        if (renamed) for (let i = 0; i < this.cols * this.rows; i++) this.paint(i);
        else for (let i = 0; i < changed.length; i++) this.paint(changed[i]);
    };

    Painter.prototype.paint = function(i) {
        const fg = this.fg, bg = this.bg, o = i * 4, cw = this.cw, ch = this.ch, lines = this.lines[i];
        const x = (i % this.cols) * cw, y = Math.floor(i / this.cols) * ch;
        const pic = this.pic;
        pic.fillStyle = 'rgb(' + bg[o] + ',' + bg[o + 1] + ',' + bg[o + 2] + ')';
        pic.fillRect(x, y, cw, ch);
        const slot = fg[o + 3] + bg[o + 3] * 256 - 1;
        if (slot >= 0) this.tint(slot, fg, o, x, y);
        if (lines & STRUCK - 1) this.tint(lines & STRUCK - 1, lines & OWN ? this.under : fg, o, x, y);
        if (lines & STRUCK) this.tint(5, fg, o, x, y);
        if (lines & OVER) this.tint(this.over[lines & RIGHT ? 1 : 0], this.ink || fg, this.ink ? 0 : o, x, y);
    };

    // tint paints a slot of the mask at x, y in the color of the cell at o
    Painter.prototype.tint = function(slot, colors, o, x, y) {
        if (slot >= glyphs.cols * glyphs.rows) slot = 0;
        const sc = this.sc, cw = this.cw, ch = this.ch;
        sc.globalCompositeOperation = 'copy';
        sc.drawImage(glyphs.canvas, (slot % glyphs.cols) * cw, Math.floor(slot / glyphs.cols) * ch, cw, ch, 0, 0, cw, ch);
        sc.globalCompositeOperation = 'source-in';
        sc.fillStyle = 'rgb(' + colors[o] + ',' + colors[o + 1] + ',' + colors[o + 2] + ')';
        sc.fillRect(0, 0, cw, ch);
        this.pic.drawImage(this.scratch, x, y);
    };

    Painter.prototype.frame = function() { return frameOf(this); };
    Painter.prototype.origin = function() { return originOf(this); };

    Painter.prototype.draw = function() {
        const ctx = this.ctx;
        ctx.fillStyle = '#000';
        ctx.fillRect(0, 0, canvas.width, canvas.height);
        if (!this.cols || !this.masked) return;
        const [ox, oy] = this.origin();
        ctx.drawImage(this.picture, ox, oy);
        const s = stripOf(this);
        if (s) {
            ctx.imageSmoothingEnabled = false;
            ctx.drawImage(this.picture, 0, s.row * this.ch, s.cols * this.cw, this.ch, s.x, s.y, s.w, s.h);
        }
    };

    /* A program's font is a face of its own ahead of the page's stack, which still
       draws what the face lacks, and every glyph known is drawn again in it. The
       program's zoom is answered once the face is in, so its first frame is too. */
    let fontReady = Promise.resolve();
    let face = null;
    function loadFont(data) {
        const next = new FontFace(FACE, data);
        return next.load().then(function() {
            if (face) document.fonts.delete(face);
            face = next;
            document.fonts.add(face);
            font = '"' + FACE + '", ' + stack;
            drawer.rasterize(true);
            drawer.draw();
        }, function(err) {
            on.notice('Font not loaded (' + err.message + '): drawing in the page\'s own.');
        });
    }

    // === Fitting ===
    // cell sizes the drawer's cell to the device pixels cellBase covers, whole ones
    // and one wide to two tall, rasterizing the glyphs again when that changed, which it
    // reports
    function cell() {
        const dpr = window.devicePixelRatio || 1;
        const cw = Math.max(1, Math.round(cellBase * dpr / 2)), ch = 2 * cw;
        if (cw === drawer.cw && ch === drawer.ch) return false;
        drawer.cw = cw;
        drawer.ch = ch;
        glyphs.given.clear();
        drawer.rasterize(true);
        return true;
    }

    // size backs the canvas with the container's device pixels
    function size() {
        const dpr = window.devicePixelRatio || 1;
        const W = Math.max(1, Math.round(container.clientWidth * dpr)), H = Math.max(1, Math.round(container.clientHeight * dpr));
        if (canvas.width !== W || canvas.height !== H) {
            canvas.width = W;
            canvas.height = H;
        }
    }

    // fit sizes the grid to the cells the container holds at cellBase and reports it
    // to Go when it changed, and then a cell of other pixels; a keyboard covering the page
    // leaves the grid as it is
    function fit() {
        size();
        const resized = cell();
        const c = Math.max(1, Math.floor(canvas.width / drawer.cw));
        const r = Math.max(1, Math.floor(canvas.height / drawer.ch));
        if (c !== cols || r !== rows) {
            cols = c;
            rows = r;
            send({ type: 'resize', cols: cols, rows: rows });
        }
        if (resized) send({ type: 'cell', width: drawer.cw, height: drawer.ch });
        drawer.draw();
        fitted();
        if (touch) layoutKeyboard();
        if (ext) ext.fit();
    }

    // cellAt is the cell drawn under a pointer event, the nearest edge cell past the
    // frame
    function cellAt(e) {
        const rect = canvas.getBoundingClientRect();
        const dpr = window.devicePixelRatio || 1;
        const [ox, oy] = drawer.origin();
        const fc = drawer.cols || cols, fr = drawer.rows || rows;
        const x = Math.floor(((e.clientX - rect.left) * dpr - ox) / drawer.cw);
        const y = Math.floor(((e.clientY - rect.top) * dpr - oy) / drawer.ch);
        return [Math.min(Math.max(x, 0), fc - 1), Math.min(Math.max(y, 0), fr - 1)];
    }

    function initScreen(wasm) {
        if (wasm && typeof WebAssembly === 'undefined') {
            tell('failed', 'WebAssembly is not supported by this browser', 'wasm');
            return false;
        }
        try {
            drawer = new Drawer(canvas);
        } catch (err) {
            // Brave and other Chromium builds offer no WebGL on a blocklisted GPU
            try {
                drawer = new Painter(canvas);
            } catch (err2) {
                tell('failed', err2.message, 'canvas');
                return false;
            }
            tell('notice', 'No WebGL (' + err.message + '): drawing on a 2D canvas, slower on a large grid.');
        }
        if (touch) {
            if (strip) strip.hidden = false;   // before the first fit
            // Focus raises no keyboard while so marked; hardware keys still type through.
            input.setAttribute('inputmode', 'none');
        }
        fit();
        if (touch) wireTouch();
        return true;
    }

    // === Loading ===
    async function loadWasm(options) {
        let bytes, kept;
        try {
            const response = await fetch(options.wasm);
            // A 404's page would fail to compile as a bad magic word, which names nothing.
            if (!response.ok) throw new Error('HTTP ' + response.status);

            /* Buffered rather than instantiateStreaming, to report progress: a
               tee()'d body cannot be handed to instantiateStreaming because both
               branches share one source. Cost is that compilation starts after
               the download instead of during it. */
            if (response.body) {
                const reader = response.body.getReader();
                const chunks = [];
                let received = 0;
                let total = Number(response.headers.get('content-length')) || 0;
                for (;;) {
                    const { done, value } = await reader.read();
                    if (done) break;
                    chunks.push(value);
                    received += value.length;
                    if (total && received > total) total = 0;   // compressed length; drop it
                    on.progress(received, total);
                }
                bytes = new Uint8Array(received);
                let offset = 0;
                for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.length; }
            } else {
                bytes = new Uint8Array(await response.arrayBuffer());
            }
            kept = (await options.kept) || {};
        } catch (err) {
            console.error('TerminalPage: load failed', err);
            on.failed(err.message, 'load');
            return;
        }
        if (program === null) return;   // stopped while it loaded
        on.compiling();

        program = new Worker(options.worker || 'worker.js');
        program.onerror = function(e) {
            if (!program) return;   // a timer Go left behind throws after exit; the exit stands
            on.failed(e.message, 'start');
        };
        program.onmessage = onProgram;
        // Resolved here: the worker would resolve a relative name against its own URL.
        program.postMessage({ type: 'start', exec: new URL(options.exec || 'wasm_exec.js', document.baseURI).href,
            bytes: bytes.buffer, argv: options.argv || ['js'], cols: cols, rows: rows,
            cell: { width: drawer.cw, height: drawer.ch }, kept: kept,
            features: options.features || [], hold: !!options.hold }, [bytes.buffer]);
        wire();
    }

    // wire starts the page's reports to a program that now takes them
    function wire() {
        document.addEventListener('visibilitychange', function() {
            visibility();
            if (document.hidden) {
                lost();
                send({ type: 'blur' });
            }
        });
        wireHandlers();
    }

    // onProgram takes the worker's messages: its own, terminal's, and any other
    // kind, which is the program's to its page's script
    let framed = false;   // the first frame came
    function onProgram(e) {
        const msg = e.data;
        switch (msg.type) {
        case 'ready':
            on.ready();
            break;
        case 'frame': {
            const first = !framed;
            framed = true;
            // Every frame is reported drawn, or Go holds the next until it is.
            try {
                on.frame(first);
                if (msg.glyphs) takeGlyphs(msg.glyphs, drawer.cw, drawer.ch);
                drawer.apply(msg.data);
                drawer.draw();
                if (ext) ext.frame();
            } finally {
                send({ type: 'drawn' });
            }
            break;
        }
        case 'pointer':
            pointer = { enabled: msg.enabled, motion: msg.motion };
            lastCell = null;
            break;
        case 'keys':
            keysFull = !!msg.full;
            break;
        case 'font':
            fontReady = loadFont(msg.data);
            break;
        case 'zoom':
            fontReady.then(function() { zoomFrom(msg); });
            break;
        case 'keep':
            on.keep(msg.name, msg.text);
            break;
        case 'cluster':
            nameCluster(msg.n, msg.text);
            break;
        case 'title':
            document.title = msg.text;
            break;
        case 'copy':
            copy(msg.text);
            break;
        case 'bell':
            ring();
            break;
        case 'exit':
            stop();
            on.exit(msg.code, msg.reason);
            break;
        case 'failed':
            stop();
            on.failed(msg.reason, 'load');
            break;
        default:
            on.message(msg);
        }
    }

    // copy hands text to the clipboard, which a browser allows a secure page soon
    // after a key or a press
    function copy(text) {
        const refused = function(err) { on.notice('Not copied: ' + (err ? err.message : 'this page has no clipboard') + '.'); };
        if (navigator.clipboard) navigator.clipboard.writeText(text).then(null, refused);
        else refused();
    }

    // ring sounds a short tone, one at a time however many ring. A browser lets a page
    // sound once it has had a key or a press, and Safari only from within one: a bell
    // before is lost, and each press wakes a sound that waits.
    let sound = null, until = 0;
    function ring() {
        if (!window.AudioContext || navigator.userActivation && !navigator.userActivation.hasBeenActive) return;
        if (!sound) {
            sound = new AudioContext();
            const wake = function() { if (sound.state !== 'running') sound.resume().catch(function() {}); };
            for (const type of ['pointerdown', 'pointerup', 'keydown']) document.addEventListener(type, wake, true);
        }
        sound.resume().then(function() {
            const now = sound.currentTime;
            if (now < until) return;
            until = now + 0.15;
            const tone = sound.createOscillator(), level = sound.createGain();
            tone.frequency.value = 660;
            level.gain.setValueAtTime(0.2, now);
            level.gain.exponentialRampToValueAtTime(0.001, until);
            tone.connect(level).connect(sound.destination);
            tone.start(now);
            tone.stop(until);
        }, function() {});
    }

    function run() {
        if (program) program.postMessage({ type: 'run' });
    }

    /* An ended program takes no more messages: a resize or a key posted to it
       would fail there, and its error would replace the reason it ended. */
    function stop() {
        const ended = program;
        program = null;
        local = null;
        if (!ended) return;
        ended.terminate();
        if (touch) input.blur();   // nothing left to type into, and a keyboard would cover what the page says
    }

    // The program draws nothing for a page nobody sees: a hidden document's, or one
    // its own script covers (setHidden)
    let veiled = false;
    function visibility() {
        if (program) program.postMessage({ type: 'visibility', hidden: document.hidden || veiled });
    }

    function focus() {
        input.focus({ preventScroll: true });
    }

    // === Keys ===
    /* Keys arrive on the hidden field: a hardware key as keydown and keyup by its code,
       a soft keyboard's text or a paste as input once composed. A key the program takes
       never reaches the field; the browser keeps what a terminal emulator would (Meta or
       Alt, Ctrl-Shift, F5, F11, F12), paste and a Ctrl chord with no byte, and from a
       program that asks for keys in full only Meta's, F5, F11, F12 and paste. */
    const NAMED = /^(Escape|Enter|Tab|Backspace|Delete|Arrow(Up|Down|Left|Right)|Home|End|Page(Up|Down)|Insert|F([1-9]|1[0-2]))$/;
    const FULL = /^(Shift|Control|Alt|AltGraph|Meta|OS|Hyper|CapsLock|NumLock|ScrollLock|PrintScreen|Pause|ContextMenu|Clear|F(1[3-9]|2[0-4])|Media[A-Za-z]+|AudioVolume[A-Za-z]+)$/;
    const CTRL = /^[a-zA-Z @[\\\]^_?]$/;   // the characters whose Ctrl chord a terminal sends
    const BROWSER = /^F(5|11|12)$/;        // the function keys the browser keeps
    let keysFull = false;                  // the program asked for keys in full

    function mods(e) {
        return (e.shiftKey ? 1 : 0) | (e.altKey ? 2 : 0) | (e.ctrlKey ? 4 : 0) | (e.metaKey ? 8 : 0);
    }

    // keyMods is a key's modifiers and its locks, Caps Lock 16 and Num Lock 32
    function keyMods(e) {
        const lock = function(name) { return e.getModifierState && e.getModifierState(name); };
        return mods(e) | (lock('CapsLock') ? 16 : 0) | (lock('NumLock') ? 32 : 0);
    }

    function onKey(e) {
        on.gesture();
        if (e.isComposing || BROWSER.test(e.key)) return;
        if (e.shiftKey && e.key === 'Insert') return;   // pastes, as Ctrl-Shift-V does; the text arrives below
        const char = [...e.key].length === 1;
        if (keysFull) {
            if (e.metaKey && e.key !== 'Meta' || e.ctrlKey && e.shiftKey && e.code === 'KeyV') return;
            if (!char && !NAMED.test(e.key) && !FULL.test(e.key)) return;
        } else {
            if (e.metaKey || e.altKey || (e.ctrlKey && e.shiftKey)) return;
            if (!(char ? !e.ctrlKey || CTRL.test(e.key) : NAMED.test(e.key))) return;
        }
        send({ type: 'key', key: e.key, mods: keyMods(e), code: e.code, repeat: e.repeat });
        e.preventDefault();
    }

    function onKeyUp(e) {
        if (e.code) send({ type: 'keyup', code: e.code });
    }

    function onInput(e) {
        if (e.isComposing || e.inputType === 'insertCompositionText') return;   // taken whole at its end
        switch (e.inputType) {
        case 'insertText':
            if (e.data) send({ type: 'text', text: e.data });
            break;
        case 'insertLineBreak':
        case 'insertParagraph':
            send({ type: 'key', key: 'Enter', mods: 0 });
            break;
        case 'deleteContentBackward':
            send({ type: 'key', key: 'Backspace', mods: 0 });
            break;
        }
        input.value = '';
    }

    function onCompositionEnd(e) {
        if (e.data) send({ type: 'text', text: e.data });
        input.value = '';
    }

    function onPaste(e) {
        const text = e.clipboardData && e.clipboardData.getData('text');
        if (text) send({ type: 'text', text: text });
        e.preventDefault();
    }

    // === Pointer ===
    /* The pointer is reported at its cell in the terminal's numbering: buttons left
       1, middle 2, right 3, wheel up 4 and down 5, back 6, forward 7; actions press 1,
       release 2, move 3, drag 4. A touch is the left button, marked as a finger's,
       and goes with the pointer off too, as Go keeps the bar's rows a finger presses
       then; motion once per cell, and only while Go asked for it. */
    let pointer = { enabled: false, motion: false };
    let lastCell = null;
    let fingerDown = false;   // a finger's press was sent and not let go
    const pressed = new Set();         // buttons a press was sent for and no release
    const BUTTONS = [1, 2, 3, 6, 7];   // PointerEvent.button to the terminal's
    const BITS = [1, 4, 2, 8, 16];     // PointerEvent.button to its bit in buttons

    function held(e) {
        if (e.pointerType === 'touch') return 1;
        return e.buttons & 1 ? 1 : e.buttons & 4 ? 2 : e.buttons & 2 ? 3 : 0;
    }

    function mouse(e, button, action) {
        const [x, y] = cellAt(e);
        send({ type: 'mouse', x: x, y: y, button: button, action: action, mods: mods(e),
               touch: e.pointerType === 'touch' });
        lastCell = [x, y];
        if (button === 4 || button === 5) return;   // a wheel's notch has no release
        if (action === 1) pressed.add(button);
        else if (action === 2) pressed.delete(button);
    }

    /* A pointer the page loses, to another tab, window or app, is let go of: its end
       reaches that one instead, so Go would act on for a press nobody holds, and a
       finger left listed would make every later tap the second of a gesture. Focus
       moving within the page, as a second button's press moves it, loses nothing. */
    function lost() {
        if (lastCell) {
            for (const button of pressed) {
                send({ type: 'mouse', x: lastCell[0], y: lastCell[1], button: button, action: 2, mods: 0, touch: fingerDown });
            }
        }
        pressed.clear();
        fingerDown = false;
        pointers.clear();
        reading.clear();
        pinch = null;
        bar.down = false;
        bar.taps = 0;
    }

    function onPointerDown(e) {
        on.gesture();
        focus();   // keys follow the pointer
        e.preventDefault();
        if (e.pointerType === 'touch' ? touchDown(e) : !pointer.enabled) return;
        const button = e.pointerType === 'touch' ? 1 : BUTTONS[e.button];
        if (!button) return;
        try {
            canvas.setPointerCapture(e.pointerId);
        } catch (err) {
            // a pointer the browser no longer counts active: the press still plays
        }
        mouse(e, button, 1);
        fingerDown = e.pointerType === 'touch';
    }

    function onPointerUp(e) {
        on.gesture();   // a touch's gesture is its release
        if (e.pointerType === 'touch') {
            if (!touchUp(e) && fingerDown) {
                fingerDown = false;
                mouse(e, 1, 2);
            }
            return;
        }
        if (!pointer.enabled) return;
        const button = BUTTONS[e.button];
        if (button) mouse(e, button, 2);
    }

    function onPointerMove(e) {
        if (e.pointerType === 'touch' && touchMove(e)) return;
        if (!pointer.enabled) return;
        // A button pressed or let go while another is held comes as a move
        if (e.pointerType !== 'touch' && e.button >= 0 && BUTTONS[e.button]) {
            mouse(e, BUTTONS[e.button], e.buttons & BITS[e.button] ? 1 : 2);
            return;
        }
        const button = held(e);
        if (!button && !pointer.motion) return;
        const [x, y] = cellAt(e);
        if (lastCell && lastCell[0] === x && lastCell[1] === y) return;
        mouse(e, button, button ? 4 : 3);
    }

    function onWheel(e) {
        e.preventDefault();
        if (e.ctrlKey) {   // a trackpad's pinch, or Ctrl and the wheel: zoom, never the page's
            if (e.deltaY) zoomTo(cellBase * (e.deltaY < 0 ? 1.1 : 1 / 1.1));
            return;
        }
        if (pointer.enabled && e.deltaY) mouse(e, e.deltaY < 0 ? 4 : 5, 1);
    }

    // === Zoom ===
    /* A zoom moves the cell the grid is fitted at, in the range's steps between its
       bounds, and refits: the grid changes, and Go sees a resize as it does for a
       window. Go is told the cell once it holds still, and may keep it. */
    const ZOOM_SETTLE_MS = 500;
    let zoom = null;   // { least, most, step }: nothing zooms before the program's zoom arrives
    let zoomFrame = 0, zoomSettle = 0;

    function zoomTo(cell) {
        if (!zoom) return;
        cell = Math.min(zoom.most, Math.max(zoom.least, Math.round(cell / zoom.step) * zoom.step));
        if (cell === cellBase) return;
        cellBase = cell;
        if (!zoomFrame) zoomFrame = requestAnimationFrame(function() { zoomFrame = 0; fit(); });
        clearTimeout(zoomSettle);
        zoomSettle = setTimeout(function() { send({ type: 'zoom', cell: cellBase }); }, ZOOM_SETTLE_MS);
    }

    // zoomFrom takes Go's range, the cell it opens at and the bar's rows, each 0 for
    // the page's own, and answers once the grid fits: Go waits for that before it
    // reads its size
    function zoomFrom(msg) {
        zoom = { least: msg.least || ZOOM.least, most: msg.most || ZOOM.most, step: msg.step || ZOOM.step };
        barRows = msg.bar || 0;
        if (msg.cell && msg.cell !== cellBase) {
            cellBase = msg.cell;
            fit();
        }
        send({ type: 'fitted' });
    }

    // === Fingers ===
    /* Two fingers on the canvas are a gesture, never play: the first's press is let go
       when the second lands, and moved apart or together past PINCH_SLOP they pinch the
       zoom. Three taps of one finger on the bar raise or drop the keyboard. A finger
       landing on the strip above a keyboard reads it and plays nothing, and stands for
       the bar while the keyboard is up. */
    const TAP_MS = 300, NEXT_TAP_MS = 500, PINCH_SLOP = 8;
    const BAR_TAPS = 3, BAR_SLOP = 100;   // how far a bar tap's finger may stray
    const BAR_REACH = 48;         // how near the frame's foot a bar tap may land, however thin the bar
    const pointers = new Map();   // fingers on the canvas, by id: where each is, and was as the pinch began
    const reading = new Set();    // fingers on the strip
    let pinch = null;             // { dist, cell, moved }: the pinch's start, and a finger past PINCH_SLOP
    const bar = { taps: 0, at: 0, down: false, x: 0, y: 0, since: 0 };   // one finger's taps on the bar
    let barRows = 0;              // the bar's, as Go names them
    let toggleKeyboard = function() {};

    function pinchDistance() {
        const [a, b] = [...pointers.values()];
        return Math.hypot(a.x - b.x, a.y - b.y);
    }

    // onStrip is a finger on the strip above a keyboard
    function onStrip(e) {
        const s = stripOf(drawer);
        return !!s && (e.clientY - canvas.getBoundingClientRect().top) * (window.devicePixelRatio || 1) >= s.y;
    }

    // onBar is a finger on the bar's rows, past the frame's foot, or within
    // BAR_REACH of it where the bar is drawn thinner
    function onBar(e) {
        if (barRows <= 0) return false;
        const dpr = window.devicePixelRatio || 1, [, oy] = drawer.origin();
        const foot = oy + (drawer.rows || rows) * drawer.ch;
        const y = (e.clientY - canvas.getBoundingClientRect().top) * dpr;
        return y >= foot - Math.max(barRows * drawer.ch, BAR_REACH * dpr);
    }

    // touchDown takes a finger the program does not get: one on the strip, or a second
    function touchDown(e) {
        const alone = pointers.size === 0 && reading.size === 0;
        bar.down = alone && (covered ? onStrip(e) : onBar(e));
        if (!alone) bar.taps = 0;
        bar.x = e.clientX;
        bar.y = e.clientY;
        bar.since = e.timeStamp;
        if (onStrip(e)) {
            reading.add(e.pointerId);
            return true;
        }
        pointers.set(e.pointerId, { x: e.clientX, y: e.clientY, x0: e.clientX, y0: e.clientY });
        if (pointers.size === 1) return false;
        if (fingerDown) {
            fingerDown = false;
            mouse(e, 1, 2);
        }
        for (const p of pointers.values()) { p.x0 = p.x; p.y0 = p.y; }
        if (pointers.size === 2) pinch = { dist: pinchDistance(), cell: cellBase, moved: false };
        return true;
    }

    // touchMove: a finger of two moved past the slop pinches from then on
    function touchMove(e) {
        if (bar.down && Math.hypot(e.clientX - bar.x, e.clientY - bar.y) > BAR_SLOP) bar.down = false;
        if (reading.has(e.pointerId)) return true;
        const p = pointers.get(e.pointerId);
        if (!p) return false;
        p.x = e.clientX;
        p.y = e.clientY;
        if (!pinch) return false;
        if (Math.abs(p.x - p.x0) > PINCH_SLOP || Math.abs(p.y - p.y0) > PINCH_SLOP) pinch.moved = true;
        if (pinch.moved && pointers.size === 2) zoomTo(pinch.cell * pinchDistance() / pinch.dist);
        return true;
    }

    // barUp ends a finger's tap on the bar, anywhere on it: the third in time
    // toggles the keyboard
    function barUp(e) {
        if (bar.down && e.type !== 'pointercancel' && e.timeStamp - bar.since <= TAP_MS) {
            bar.taps = e.timeStamp - bar.at <= NEXT_TAP_MS ? bar.taps + 1 : 1;
            bar.at = e.timeStamp;
        } else {
            bar.taps = 0;
        }
        if (bar.taps === BAR_TAPS) {
            bar.taps = 0;
            toggleKeyboard();
        }
        bar.down = false;
    }

    // touchUp ends a finger: the last of a pinch's ends it
    function touchUp(e) {
        barUp(e);
        if (reading.delete(e.pointerId)) return true;
        pointers.delete(e.pointerId);
        if (!pinch) return false;
        if (pointers.size === 0) pinch = null;
        return true;
    }

    // === Event Wiring ===
    function wireHandlers() {
        input.addEventListener('keydown', onKey);
        input.addEventListener('keyup', onKeyUp);
        input.addEventListener('blur', function() { send({ type: 'blur' }); });
        window.addEventListener('blur', lost);
        input.addEventListener('input', onInput);
        input.addEventListener('compositionend', onCompositionEnd);
        input.addEventListener('paste', onPaste);

        canvas.addEventListener('pointerdown', onPointerDown);
        canvas.addEventListener('pointerup', onPointerUp);
        canvas.addEventListener('pointercancel', onPointerUp);
        canvas.addEventListener('pointermove', onPointerMove);
        canvas.addEventListener('wheel', onWheel, { passive: false });
        canvas.addEventListener('contextmenu', function(e) { e.preventDefault(); });

        let fitTimer = 0;
        function handleResize() {
            // Where a soft keyboard shrinks the page itself, the grid must not follow it.
            if ((keyboard || keyboardUp) && !pageChanged()) {
                refitPending = true;
                return;
            }
            clearTimeout(fitTimer);
            fitTimer = setTimeout(fit, 50);
        }

        // A resolution query matches one ratio only, so re-arm on every change.
        let dprQuery = null;
        function onDprChange() { watchDpr(); handleResize(); }
        function watchDpr() {
            if (dprQuery) dprQuery.removeEventListener('change', onDprChange);
            dprQuery = window.matchMedia('(resolution: ' + window.devicePixelRatio + 'dppx)');
            dprQuery.addEventListener('change', onDprChange);
        }

        new ResizeObserver(handleResize).observe(container);
        watchDpr();

        // Focus for keyboard capture; an iframe may need a click first
        focus();
    }

    // === Touch: key strip and system keyboard ===
    const KEYBOARD_MIN = 100;   // px of screen a soft keyboard takes at least; less is a toolbar
    let keyboard = false;       // the player asked for the system keyboard
    let keyboardSeen = false;   // and it came up, so its going away is the system dismissing it
    let keyboardUp = false;     // a keyboard the player asked for covers the page, or is still leaving
    let refitPending = false;   // a resize put off while that keyboard was asked for or up
    let fitW = 0, fitH = 0;     // page size the grid was last fitted to
    let fitFull = false;        // and whether it was fullscreen then
    let layoutKeyboard = function() {};
    let setKeyboard = function() {};

    function fitted() {
        fitW = document.documentElement.clientWidth;
        fitH = document.documentElement.clientHeight;
        fitFull = document.fullscreenElement != null;
        keyboardSeen = false;   // seen over the old page; the layout after the fit looks again
        refitPending = false;   // this fit took the resizes put off before it
    }

    // A rotation or a fullscreen change: the page itself resized, which no keyboard does.
    function pageChanged() {
        return document.documentElement.clientWidth !== fitW
            || (document.fullscreenElement != null) !== fitFull;
    }

    function wireTouch() {
        const vv = window.visualViewport;

        if (strip) {
            // A strip tap must leave focus, and with it the keyboard, where it is.
            strip.addEventListener('pointerdown', function(e) { e.preventDefault(); });
            strip.addEventListener('click', function(e) {
                const b = e.target.closest('button');
                if (b && b.dataset.key) send({ type: 'key', key: b.dataset.key, mods: Number(b.dataset.mods) || 0 });
            });
        }

        setKeyboard = function(want, refocus) {
            keyboard = want;
            keyboardSeen = false;
            input.setAttribute('inputmode', want ? 'text' : 'none');
            // A focused field keeps the keyboard it has: refocusing inside the tap is what
            // raises or drops it, and the only way iOS raises one at all.
            if (refocus) {
                input.blur();
                focus();
            }
            on.keyboard(want);
            layoutKeyboard();
        };

        toggleKeyboard = function() { setKeyboard(!keyboard, true); };

        /* While a keyboard covers the page the grid keeps its size, and the strip
           shows the last row above the keyboard; the program is told, and keeps its
           input to the strip's half. */
        layoutKeyboard = function() {
            if (pageChanged()) return;   // measured against the old page; the refit lays out again
            const up = !!vv && fitH - vv.height * vv.scale > KEYBOARD_MIN;
            if (keyboard && up) keyboardSeen = true;
            else if (keyboard && keyboardSeen) return setKeyboard(false, false);   // dismissed by the system
            keyboardUp = up && (keyboard || keyboardUp);
            // Only once the page is whole again does a put-off refit see its real size.
            if (!up && !keyboard && refitPending) {
                refitPending = false;
                fit();
            }
            // The page follows the visible area if the browser pans it to the keyboard.
            document.body.style.transform = up && vv.offsetTop ? 'translateY(' + vv.offsetTop + 'px)' : '';
            const above = strip ? strip.offsetHeight : 0;
            const visible = Math.round((vv ? vv.height - above : 0) * (window.devicePixelRatio || 1));
            setCovered(up ? canvas.height - visible : 0);
        };

        if (vv) {
            let queued = false;
            const schedule = function() {
                if (queued) return;
                queued = true;
                requestAnimationFrame(function() { queued = false; layoutKeyboard(); });
            };
            vv.addEventListener('resize', schedule);
            vv.addEventListener('scroll', schedule);
        }

        // Fullscreen refits the grid as a rotation does, even where the size holds.
        document.addEventListener('fullscreenchange', fit);
    }

    // === Entry point ===
    /* What an add-on reads of the page (open's extend; extra.js is one): the frame
       drawn, where its cells are, and whether the program takes the pointer. It takes
       the input it wants with listeners of its own on the container, which run ahead
       of the page's and keep from them what they take. */
    function surface() {
        return {
            container: container, canvas: canvas, input: input, cellAt: cellAt,
            gesture: function() { on.gesture(); },
            pointer: function() { return pointer.enabled; },
            // the frame's size in cells, and a cell's size and the frame's corner in CSS pixels
            grid: function() {
                const dpr = window.devicePixelRatio || 1, [ox, oy] = drawer.origin();
                return { cols: drawer.cols, rows: drawer.rows, x: ox / dpr, y: oy / dpr, w: drawer.cw / dpr, h: drawer.ch / dpr };
            },
            // the character cell i draws, a space for a blank, none for a wide one's second
            text: function(i) {
                const slot = drawer.fg[i * 4 + 3] + drawer.bg[i * 4 + 3] * 256 - 1;
                return slot < 0 ? ' ' : textOf(slot);
            },
        };
    }

    const page = {
        touch: touch,
        get running() { return !!(program || local); },
        run: run,
        send: send,
        post: function(msg) { if (local) onProgram({ data: msg }); },
        stop: stop,
        focus: focus,
        lost: lost,
        fit: function() { if (drawer) fit(); },
        setHidden: function(hidden) { veiled = !!hidden; visibility(); },
        setKeyboard: function(want) { setKeyboard(!!want, true); },
        toggleKeyboard: function() { toggleKeyboard(); },
    };

    // open draws the screen at once and starts the program's download; a document
    // holds one page
    function open(options) {
        if (canvas) throw new Error('TerminalPage: this document has a page open');
        container = options.container;
        canvas = options.canvas;
        input = options.input;
        strip = options.strip || null;
        for (const name of CALLBACKS) on[name] = (options.on && options.on[name]) || function() {};
        if (options.cell) cellBase = options.cell;
        if (options.font) font = stack = options.font;
        if (!initScreen(!options.program)) return page;
        if (options.extend) ext = options.extend(surface()) || null;
        if (!options.program) {
            loadWasm(options);
            return page;
        }
        // The page's own script is the program: it learns the grid once open has returned
        local = options.program;
        Promise.resolve().then(function() {
            send({ type: 'resize', cols: cols, rows: rows });
            send({ type: 'cell', width: drawer.cw, height: drawer.ch });
        });
        wire();
        return page;
    }

    window.TerminalPage = { open: open, touch: touch, mods: mods };
})();
