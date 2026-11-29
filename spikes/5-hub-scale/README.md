# Spike 5: one Go hub with 300 hosts

## Question

Plan section 7 has one Sparrow hub that every rookeryd dials into, and section 12 sizes a fleet at a few hundred hosts. Each host lists a host facet and its service facets. For 300 hosts in one hub: how big is the schema a principal who sees everything gets, how long does an admin commit that changes grants take to reach every session, how much memory does it all take, and where does it get bad?

## How it was tested

`scale_test.go` runs a Sparrow hub and N nodes in one process, joined by Sparrow's `mem` binding (no network, so the numbers are the hub's own cost). Each node publishes three facets (`facets.go`): `host.<id>` with about 23 methods shaped like `rookery.host@1` in plan section 11, with `sparrow.level` and `rookery.host.id` annotations, and two service facets `host.<id>.svc.postgres-main` and `host.<id>.svc.caddy-web`. That's 3.5 KB of schema per node, which is about what the plan's facets would be.

Then 20 client sessions for `user:ops` (in `group:ops`, granted `manage` on `*`) and 20 for `user:alice` (granted `use` on 10 hosts) connect, and the test makes five admin commits and has one node add a facet, timing how long until every affected session has its new schema.

`go.mod` uses `replace github.com/aiviarium/sparrow/go => /phome/Projects/sparrow/go`, so it runs against the hub fix below.

```sh
go test -v -timeout 60m -run TestScale .                       # 300 nodes, about 40 s
SPIKE_NODES=150,300,1000 go test -v -timeout 60m -run TestScale .
```

## Results

2026-11-29, 28 cores, Go 1.27.4. The 1 h soak of spike 1 ran on the same machine at the same time, so times have noise from it.

**The first run found a bug in the hub.** At 300 nodes, connecting took 36 s, an ops client's handshake 5.2 s, and the commit that gives alice 10 more hosts 84 s. A CPU profile showed the time in `nodeFacetsLocked` cloning every facet definition each time any view was composed, under the hub's lock, plus the garbage that made. Every node that connects recomposes every viewer, so it was cubic in the number of nodes. The fix in Sparrow's `go/hub/views.go` (on the `rookery-prereqs` branch, `go test -race ./hub` passes):

- `nodeFacetsLocked` shares the recorded definitions instead of cloning them. They are never modified after they are recorded. Only a peer's facets, which are renamed, are still copied.
- `viewFor` picks the facets under the lock and makes the canonical copy after releasing it, so views are built in parallel.

| 300 nodes | Before the fix | After |
| --- | --- | --- |
| All nodes connected (32 at a time) | 35.7 s | 5.0 s |
| Ops client handshake, p50 | 5.2 s | 569 ms (max 866 ms) |
| `hub.SchemaFor(ops)` and encode | 1.14 s | 76 ms |
| Commit: alice gets 10 more hosts, until all sessions updated | 84 s | 6.6 s (once; 280 ms the other way) |
| Commit: ops loses one host (618 grants) | 8 s | 3.5 s |
| A node adds a facet, acked after relaying to 40 sessions | 2.7 s | 1.2 s |

After the fix, at 300 nodes:

- **Schema for a principal who sees everything:** 901 facets, 1,039,468 bytes (3.4 KiB per node). Alice's, with 10 hosts: 30 facets, 34.6 KB.
- **Memory:** the hub holds 501 KiB per connected node. Each client session that has the full schema costs about 28 MiB, counting both ends (27 times the schema's size, for the decoded schema, codecs and indexes). 20 ops sessions and 20 alice sessions: 1.1 GiB. Heap at the end 1.37 GiB, 4,056 goroutines.
- **Commits:** a grant to someone with no session: 36 ms. Alice loses 10 hosts: 280 ms until all 20 sessions are updated. Ops loses one host: commit 251 ms, all 20 ops sessions updated after 3.5 s. Ops gets it back (one `*` grant): 1.4 s.

At 1000 nodes:

- The 1000 nodes connected in 1 min 56 s: 23 times as long as 300 for 3.3 times the nodes.
- Then the 20 ops client sessions, each with a 3.4 MB schema of 3001 facets, did not all connect within the remaining 18 minutes of the test's 20-minute limit, and the run stopped there (`context deadline exceeded`). Each new session makes the hub recompose every other session's view (see below), so this grows with sessions times nodes on every step.
- So the shape of the 300-node numbers holds and gets much worse: at 1000 hosts, one hub with many see-everything sessions does not work.

## Where it gets bad

1. **Every change recomposes every viewer.** `refreshAll` builds a new view for every session after any commit or facet change, even when the session can't see what changed. With S sessions and N nodes that's S × N work per change, and N changes at start-up. The fix above made each step cheap, but the shape remains. A hub should only recompute viewers whose visible set changed, and send the facet delta (schema 10.7 already sends changes).
2. **Full-schema sessions are heavy.** 28 MiB per ops session at 300 hosts, 1 MB of schema on every connect, half a second of handshake. Sessions with the same view could share the decoded schema and codecs. More useful for Rookery: most clients don't need every host facet. The CLI and the desktop app should open sessions whose principal sees what they need, or the hub should offer a narrower view (for example `host.*` facets on request).
3. **300 hosts is fine after the fix.** Start-up in 5 s, commits in under 4 s, about 150 MiB for the hub with the nodes. Memory then grows with full-view sessions, not hosts.

## Verdict

**Confirmed for 300 hosts, after a fix to Sparrow's hub** (included in the `rookery-prereqs` branch). Without the fix, 300 hosts was not usable. Plan changes:

- Keep the number of sessions that see everything small (ops and the desktop app's fleet view), or give the hub a delta refresh and shared views before going far past 300 hosts.
- Put the per-host facets behind something that loads them on demand before the fleet nears 1000 hosts. At 1000 the test did not finish connecting 20 see-everything sessions in 18 minutes.
