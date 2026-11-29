// A test client: a Y.Doc that syncs through Go's rookery.documents (which Go
// relays to the extension host). Started by Go on a pipe, so it is the
// Sparrow client; it publishes spike.client so the harness can drive it.
import { Session } from '@aiviarium/sparrow';
import { stdio } from '@aiviarium/sparrow/pipe';
import * as Y from 'yjs';
import * as syncProtocol from 'y-protocols/sync';
import * as encoding from 'lib0/encoding';
import * as decoding from 'lib0/decoding';
import { clientSchema } from './facets.ts';

const name = process.argv[2] ?? 'client';
const log = (...a: unknown[]) => console.error(`[${name}]`, ...a);
const ydoc = new Y.Doc();
const text = ydoc.getText('t');
const now = () => performance.timeOrigin + performance.now();

let send: ((m: Uint8Array) => void) | null = null;
let sentBytes = 0;
let ready: Promise<void>;
let markReady: () => void;
const resetReady = () => (ready = new Promise((r) => (markReady = r)));
resetReady();

// Waiters for a marker to appear in the text.
const waiters = new Map<string, (ms: number) => void>();
text.observe(() => {
  if (waiters.size === 0) return;
  const s = text.toString();
  for (const [key, done] of waiters) {
    const i = s.indexOf(key);
    const j = i < 0 ? -1 : s.indexOf(']', i);
    if (j > 0) {
      waiters.delete(key);
      done(now() - Number(s.slice(i + key.length, j)));
    }
  }
});

ydoc.on('update', (update: Uint8Array, origin: unknown) => {
  if (origin === 'remote' || !send) return;
  const enc = encoding.createEncoder();
  syncProtocol.writeUpdate(enc, update);
  const m = encoding.toUint8Array(enc);
  sentBytes += m.length;
  send(m);
});

let current: { cancel(): void } | null = null;
let closing = false;
const session = await Session.connect(stdio(), {
  onGoAway: () => {
    closing = true;
    current?.cancel();
  },
  schema: clientSchema(),
  auth: { scheme: 'bearer', credentials: name },
  handlers: {
    'spike.client': {
      ready: () => ready,
      append: (s: string) => text.insert(text.length, s),
      typeChars: (n: number) => {
        for (let i = 0; i < n; i++) text.insert(text.length, String.fromCharCode(97 + (i % 26)));
      },
      text: () => text.toString(),
      // key is "[<n>@"; the writer appends "<key><its clock in ms>]".
      appendStamped: (key: string) => text.insert(text.length, `${key}${now().toFixed(3)}]`),
      waitFor: (key: string) => new Promise<number>((resolve) => waiters.set(key, resolve)),
      stateBytes: () => Y.encodeStateAsUpdate(ydoc).length,
      sent: () => sentBytes,
    },
  },
});

// The sync loop: one bidi stream; opened again after it ends (the
// extension host restarted), so edits made meanwhile are exchanged by the
// next step 1 / step 2.
async function syncLoop() {
  while (session.isOpen && !closing) {
    const call = session.open('rookery.documents', 'sync', undefined, { metadata: { doc: 'notes' } });
    current = call;
    let q: Promise<unknown> = Promise.resolve();
    const push = (m: Uint8Array) => (q = q.then(() => call.send(m)).catch(() => {}));
    try {
      const enc = encoding.createEncoder();
      syncProtocol.writeSyncStep1(enc, ydoc);
      push(encoding.toUint8Array(enc));
      send = push;
      for await (const m of call as AsyncIterable<Uint8Array>) {
        const dec = decoding.createDecoder(m);
        const reply = encoding.createEncoder();
        const type = syncProtocol.readSyncMessage(dec, reply, ydoc, 'remote');
        if (encoding.length(reply) > 0) push(encoding.toUint8Array(reply));
        if (type === syncProtocol.messageYjsSyncStep2) markReady();
      }
    } catch (e) {
      log('sync ended:', (e as Error).message);
    }
    send = null;
    resetReady();
    await new Promise((r) => setTimeout(r, 50));
  }
}
void syncLoop();
await session.closed;
process.exit(0);
