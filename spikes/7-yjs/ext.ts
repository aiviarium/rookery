// The extension host's documents replica: a Sparrow client on its standard
// input and output (Go started it, so Go is the server, 4.7). It publishes
// rookery.documents and keeps one live Y.Doc per document. The updates are
// kept by Go: on first use a document is loaded from rookery.doctable.load,
// and every update is written with rookery.doctable.append, in order.
import { Session, SparrowError } from '@aiviarium/sparrow';
import { stdio } from '@aiviarium/sparrow/pipe';
import * as Y from 'yjs';
import * as syncProtocol from 'y-protocols/sync';
import * as encoding from 'lib0/encoding';
import * as decoding from 'lib0/decoding';
import { documentsSchema } from './facets.ts';

const log = (...a: unknown[]) => console.error('[ext]', ...a);

interface Sub {
  push(msg: Uint8Array): void;
}

interface Doc {
  ydoc: Y.Doc;
  subs: Set<Sub>;
  persisted: number;
  pending: number;
  chain: Promise<unknown>;
  loadMs: number;
  loadedUpdates: number;
}

const COMPACT_AFTER = 1000;
// Sync calls end when Go sends GoAway (a restart): each handler returns,
// after its document's appends are done, and the clients open new streams.
const stopping = new Set<() => void>();
let draining = false;
const docs = new Map<string, Promise<Doc>>();
let session: Session;

function openDoc(name: string): Promise<Doc> {
  let p = docs.get(name);
  if (!p) {
    p = (async () => {
      const t0 = performance.now();
      // A stream of rows, not one list: a document's rows soon pass
      // maxMessageSize (1 MiB by default) as a single response.
      const rows: Uint8Array[] = [];
      for await (const r of session.stream('rookery.doctable', 'load', name)) rows.push(r as Uint8Array);
      const t1 = performance.now();
      const ydoc = new Y.Doc();
      // Each row applied in one transaction: linear. Y.mergeUpdates over all
      // rows is quadratic (6,000 rows 173 ms, 20,000 rows 1.8 s; bench-load.ts).
      Y.transact(ydoc, () => rows.forEach((u) => Y.applyUpdate(ydoc, u)), 'load');
      log(`${name}: load call ${(t1 - t0).toFixed(1)} ms, apply ${(performance.now() - t1).toFixed(1)} ms`);
      // Compaction: many rows become one, written back to the table in place
      // of the rows it covers. Rows appended meanwhile stay after it.
      if (rows.length > COMPACT_AFTER) {
        const tc = performance.now();
        const n = (await session.call('rookery.doctable', 'compact', { doc: name, update: Y.encodeStateAsUpdate(ydoc), upto: rows.length })) as number;
        log(`${name}: compacted ${rows.length} rows into 1 in ${(performance.now() - tc).toFixed(1)} ms; ${n} rows now`);
      }
      const d: Doc = { ydoc, subs: new Set(), persisted: 0, pending: 0, chain: Promise.resolve(), loadMs: performance.now() - t0, loadedUpdates: rows.length };
      log(`loaded ${name}: ${rows.length} updates in ${d.loadMs.toFixed(1)} ms`);
      ydoc.on('update', (update: Uint8Array, origin: unknown) => {
        if (origin === 'load') return;
        // Broadcast first, persist in order behind it.
        const enc = encoding.createEncoder();
        syncProtocol.writeUpdate(enc, update);
        const msg = encoding.toUint8Array(enc);
        for (const s of d.subs) if (s !== origin) s.push(msg);
        d.pending++;
        d.chain = d.chain.then(async () => {
          try {
            await session.call('rookery.doctable', 'append', { doc: name, update });
            d.persisted++;
          } catch (e) {
            log('append failed', e);
          } finally {
            d.pending--;
          }
        });
      });
      return d;
    })();
    p.catch((e) => {
      log(`loading ${name} failed:`, e);
      docs.delete(name);
    });
    docs.set(name, p);
  }
  return p;
}

function docName(md: unknown): string {
  const v = md instanceof Map ? md.get('doc') : (md as Record<string, unknown> | undefined)?.doc;
  if (typeof v !== 'string' || v === '') throw new SparrowError('invalid_argument', 'the metadata key "doc" names the document');
  return v;
}

session = await Session.connect(stdio(), {
  schema: documentsSchema(),
  auth: { scheme: 'bearer', credentials: 'ext' },
  onGoAway: () => {
    draining = true;
    for (const stop of stopping) stop();
  },
  handlers: {
    'rookery.documents': {
      sync: async (input: AsyncIterable<Uint8Array>, ctx: any) => {
        const d = await openDoc(docName(ctx.metadata));
        // Items to this caller go out one at a time, in order.
        let out: Promise<unknown> = Promise.resolve();
        const sub: Sub = { push: (m) => (out = out.then(() => ctx.send(m))) };
        d.subs.add(sub);
        try {
          const enc = encoding.createEncoder();
          syncProtocol.writeSyncStep1(enc, d.ydoc);
          sub.push(encoding.toUint8Array(enc));
          const it = input[Symbol.asyncIterator]();
          let stop!: () => void;
          const stopped = new Promise<'stop'>((r) => (stop = () => r('stop')));
          stopping.add(stop);
          if (draining) stop();
          try {
            for (;;) {
              const r = await Promise.race([it.next(), stopped]);
              if (r === 'stop' || r.done) break;
              const reply = encoding.createEncoder();
              syncProtocol.readSyncMessage(decoding.createDecoder(r.value), reply, d.ydoc, sub);
              if (encoding.length(reply) > 0) sub.push(encoding.toUint8Array(reply));
            }
          } finally {
            stopping.delete(stop);
          }
        } finally {
          d.subs.delete(sub);
        }
        await out;
        await d.chain;
      },
      stats: async (name: string) => {
        const d = await openDoc(name);
        await d.chain;
        return {
          stateBytes: Y.encodeStateAsUpdate(d.ydoc).length,
          clients: d.subs.size,
          persisted: d.persisted,
          pending: d.pending,
          loadMs: d.loadMs,
          loadedUpdates: d.loadedUpdates,
        };
      },
    },
  },
});
log('connected');
await session.closed;
log('session closed');
process.exit(0);
