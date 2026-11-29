# Spike 7: Yjs in the extension host, over the pipe binding

## Question

Can the documents' live replica run in Bun, as the plan proposes (section 5), with Go holding the
tables? Concretely: can a Bun process keep a `Y.Doc` per document, serve the y-protocols sync
stream as a Sparrow method over the TypeScript pipe binding, write every update to a table on the
Go side, and have two clients converge through it?

## What was built

| File | What it is |
| --- | --- |
| `table/main.go` | The Go side, standing for `rookery serve`. It keeps the updates in a table in memory (`rookery.doctable`: `load`, `append`, `compact`). It starts the extension host with `pipe.Spawn`, takes its `rookery.documents` facet from the client schema, republishes it to clients, and relays their calls to it with `session.Relay` (the same code the hub uses to forward). It also starts the clients and runs the checks. |
| `ext.ts` | The extension host's replica. A Sparrow client on its standard input and output (Go started it, so Go is the server, core 4.7). It publishes `rookery.documents` with `sync` and `stats`. |
| `client.ts` | A test client: a `Y.Doc` that syncs through Go. Also a Sparrow client on a pipe, started by Go. It publishes `spike.client`, so the harness can make it type and read its text. |
| `facets.ts` | The two TypeScript facets. |
| `bench-load.ts` | Load time of a document from N rows, by three strategies. |

Who starts whom: Go starts the extension host and every client, each on its own pipe, and is the
Sparrow server of every session. A client's sync call goes client → Go → extension host. The
extension host calls Go's `rookery.doctable` on the same pipe.

`sync` is `stream(bytes) -> stream(bytes)`: each item is one y-protocols sync message (step 1,
step 2 or update), without y-websocket's outer message type. The document is named by the text
metadata key `doc`. The replica sends step 1 when a stream opens, answers what it receives with
`readSyncMessage`, and sends every update to the other streams of the document. It writes each
update with `append`, in order, behind the broadcast.

The TypeScript side imports the Sparrow TS package's sources directly (`tsconfig.json` paths to
`../../../sparrow/ts/src`), because Bun runs TypeScript and the package's `dist/` was older than
its sources. The Go module uses `replace github.com/aiviarium/sparrow/go => /phome/Projects/sparrow/go`.
Neither Sparrow package was changed for this spike.

## How to run it

```sh
cd spikes/7-yjs
bun install
bun run spike                          # = cd table && go run . ; prints PASS, exits 1 on failure
cd table && go run . -bulk 50000       # a bigger document
cd table && go run . -linger 100ms     # session.Config.Linger toward the extension host
bun bench-load.ts 1000 6000 20000 50000
```

The whole run takes about 1 to 2 seconds. It was also run with `go build -race`, with no race
reported.

## What it checks, and the numbers

Measured on the development machine (28 cores), Bun 1.4.3, Go 1.27.4, yjs 13.6.27, y-protocols
1.0.6, three runs each. Latencies are one way: the writer stamps the text with its clock, and the
reader takes the difference when it sees the stamp (same machine, so the clocks agree).

| Check | Result |
| --- | --- |
| Start: extension host up, then two clients synced | 22 ms, then 70 to 77 ms after start |
| One edit on each side | Both clients have the same text |
| Latency of one edit, client → Go → replica → Go → other client, 200 rounds | p50 0.35 to 0.37 ms, p99 0.84 to 1.2 ms, max 2.4 ms |
| Concurrent typing: 500 one-character transactions on each client at once | Converged 17 to 27 ms after the last keystroke |
| Bulk: 5,000 one-character transactions from one client | Reached the other 51 to 67 ms after the writer finished; 54,000 to 65,000 updates/s |
| Bulk: 50,000 | 416 to 515 ms after the writer finished; 69,000 to 80,000 updates/s |
| Table after 6,202 updates (10,518 characters) | 128 KB, 20.7 bytes per update. The merged state is 12.4 KB |
| Table after 51,202 updates | 1.1 MB, 21.5 bytes per update. The merged state is 57 KB |
| Graceful restart of the extension host: GoAway, A edits while it is down, a new replica starts and a third client C joins | Replica up and C synced in 76 to 87 ms. A, B and C converge, A's offline edit included, 1 ms after C is ready. An edit by C reaches A and B |
| Load of 6,202 rows on restart | 27 to 35 ms (load stream 14 to 18 ms, applying 13 to 15 ms) |
| Load of 51,202 rows on restart | 130 to 150 ms (load stream 73 to 76 ms, applying 55 to 70 ms). Compacting them into one row then took 2.6 ms |
| Crash: SIGKILL of the extension host right after 2,000 keystrokes, before any of them reached the table | A, B and C converge after the restart, in 36 ms or 1.03 s (see below). With every client then gone, a new replica loaded from the table alone gives a fourth client the same text, so nothing was lost |

Load strategies (`bench-load.ts`, N one-character updates into a fresh `Y.Doc`):

| N | Each row with `applyUpdate` in one transaction | Merge in groups of 64 | One `Y.mergeUpdates` over all rows |
| --- | --- | --- | --- |
| 1,000 | 3.7 ms | 3.4 ms | 7.7 ms |
| 6,000 | 6.9 ms | 12.6 ms | 173 ms |
| 20,000 | 17 ms | 28 ms | 1,843 ms |
| 50,000 | 41 ms | 70 ms | over a minute (stopped) |

## What I found on the way

1. **`Y.mergeUpdates` over all rows is quadratic.** The first version loaded that way and hung on
   51,000 rows. Applying each row inside one transaction is linear. The replica also compacts on
   load: past 1,000 rows it writes `Y.encodeStateAsUpdate` back with `compact`, which replaces the
   rows it covers and keeps any appended after them. Rookery's documents tables need that
   compaction, or a version row that does the same.
2. **The load must be a stream, not one list.** As `list<bytes>` the response for 51,000 rows was
   just over the default `maxMessageSize` (1 MiB), and the load failed. As `stream(bytes)` it has
   no limit. Any method that returns a document's rows has to be a stream.
3. **Long-lived streams must end on GoAway.** At first, every session took the harness's 5 s
   fallback to close, because GoAway drains and an open sync stream never finishes by itself.
   The replica now ends its sync handlers on GoAway, after its pending appends, and the clients
   cancel their stream. A run went from 37 s to 1 s. The extension host SDK should do this for
   every long stream it serves.
4. **Recovery after a crash is bounded by the Go session's `Linger`.** After SIGKILL, the Go side
   sees the pipe end like a clean finish of the peer's direction, and waits up to
   `session.Config.Linger` (1 s by default) for open calls before ending them. The relayed sync
   calls end then, and the clients reopen. Over 13 runs, recovery was 1.02 to 1.03 s in 8 and
   36 to 38 ms in the other 5. With `-linger 100ms` it was 42 to 130 ms. For a child started with
   `pipe.Spawn`, the Go library could end the session as soon as the process has exited instead
   of lingering. That is a small change for Sparrow to consider; I did not make it.
5. **Durability.** The replica broadcasts an update first and writes it behind the broadcast. A
   crash loses the updates not yet written, but the clients still hold them, and their next
   step 2 gives them back (the crash check shows that). If no client is connected at the crash,
   those updates are lost. If Rookery wants an edit to be "saved" only once it is in Postgres, it
   has to write before broadcasting, or acknowledge each update. y-protocols has no
   acknowledgement of its own.

## Not covered

- The real hub. The clients reach the replica through Go's own `session.Relay`, which is the
  hub's forwarding code, but not over WebTransport or WebSocket through a hub.
- Awareness (cursors and presence). It would be a second stream method of the same shape.
- Postgres. The table is a map in memory.
- Markdown and ProseMirror conversion, and server-side edits.
- More than one document, and many clients per document.

## Verdict

**Confirmed.** A Bun replica serves y-protocols over a Sparrow stream method on the TS pipe
binding without changes to Sparrow, two (and three) clients converge through it at well under a
millisecond per edit, and the Go side holds every update. The plan should note four things for the
documents part: load rows as a stream, apply them row by row, compact, and end sync streams on
GoAway. It should also decide whether an edit counts as saved before or after it is written.
