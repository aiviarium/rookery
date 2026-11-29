// How fast a replica loads N one-character updates from the table, by
// three strategies. bun bench-load.ts [N...]
import * as Y from 'yjs';

function updates(n: number): Uint8Array[] {
  const d = new Y.Doc();
  const t = d.getText('t');
  const out: Uint8Array[] = [];
  d.on('update', (u: Uint8Array) => out.push(u));
  for (let i = 0; i < n; i++) t.insert(t.length, String.fromCharCode(97 + (i % 26)));
  return out;
}

function time(f: () => Y.Doc): number {
  const t0 = performance.now();
  f();
  return performance.now() - t0;
}

// Merges in a balanced tree of groups of 64, so no merge sees thousands of inputs.
function treeMerge(us: Uint8Array[]): Uint8Array {
  while (us.length > 1) {
    const next: Uint8Array[] = [];
    for (let i = 0; i < us.length; i += 64) next.push(Y.mergeUpdates(us.slice(i, i + 64)));
    us = next;
  }
  return us[0];
}

const args = process.argv.slice(2);
for (const n of (args.length ? args : ['1000', '6000', '20000', '50000']).map(Number)) {
  const us = updates(n);
  const each = time(() => {
    const d = new Y.Doc();
    Y.transact(d, () => us.forEach((u) => Y.applyUpdate(d, u)));
    return d;
  });
  const tree = time(() => {
    const d = new Y.Doc();
    Y.applyUpdate(d, treeMerge(us));
    return d;
  });
  const one = n <= 20000 ? time(() => {
    const d = new Y.Doc();
    Y.applyUpdate(d, Y.mergeUpdates(us));
    return d;
  }) : NaN;
  console.log(`${n} updates: apply each in one transaction ${each.toFixed(1)} ms, tree merge ${tree.toFixed(1)} ms, one mergeUpdates ${one.toFixed(1)} ms`);
}
