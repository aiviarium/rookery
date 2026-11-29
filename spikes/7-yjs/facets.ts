// The facets of the spike. The Go side defines rookery.doctable (its own
// facet, in Welcome) and republishes rookery.documents to the clients.
import { FacetBuilder, T, field, makeSchema, stream } from '@aiviarium/sparrow';

// What the extension host publishes in Hello.client_schema.
export function documentsSchema() {
  const b = new FacetBuilder('rookery.documents', '0.1.0', { id: 16 });
  const Stats = b.struct('Stats', [
    field('stateBytes', T.uint),
    field('clients', T.uint),
    field('persisted', T.uint),
    field('pending', T.uint),
    field('loadMs', T.float64),
    field('loadedUpdates', T.uint),
  ]);
  const svc = b.service('Documents');
  // A y-protocols sync stream: each item is one sync message (step 1,
  // step 2 or update) without the outer y-websocket message type. The
  // document is named by the text metadata key "doc".
  svc.method('sync', stream(T.bytes), stream(T.bytes));
  svc.method('stats', T.string, Stats);
  return makeSchema('rookery.ext', '0.1.0', [b.build()]);
}

// What a test client publishes, so the Go harness can drive it.
export function clientSchema() {
  const b = new FacetBuilder('spike.client', '0.1.0', { id: 16 });
  const svc = b.service('Client');
  svc.method('ready', T.unit, T.unit);
  svc.method('append', T.string, T.unit); // one transaction at the end of the text
  svc.method('typeChars', T.uint, T.unit); // n transactions of one character each
  svc.method('text', T.unit, T.string);
  svc.method('appendStamped', T.string, T.unit); // appends key + the writer's clock + "]"
  svc.method('waitFor', T.string, T.float64); // ms from the writer's stamp to this client seeing it
  svc.method('stateBytes', T.unit, T.uint);
  svc.method('sent', T.unit, T.uint); // bytes of update messages this client sent
  return makeSchema('spike.client', '0.1.0', [b.build()]);
}
