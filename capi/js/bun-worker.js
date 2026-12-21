// bun-worker.js: a terminal's Worker under Bun, where a wait in lxt_poll holds
// up no loop: it answers a handle with the events that came, already decoded
import { native } from './bun.js';

self.onmessage = e => postMessage(native().block(e.data));
