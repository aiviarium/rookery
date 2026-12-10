# Reaching Rookery {#reach}

Every capability of Rookery is a Sparrow facet. The CLI is one way in; any client that speaks Sparrow, or one of the protocols the hub bridges, makes the same calls.

| Way in | How |
| --- | --- |
| The CLI | `rookery`, or `sparrow call FACET METHOD [JSON]` for any method |
| A renderer | Draws each facet's views: derived from its schema, or authored, as for `rookery.hosts`, `rookery.machines` and `rookery.jobs` |
| HTTP | `POST /sparrow/call/<facet>/<method>` on the hub's port, with a JSON body and the caller's bearer token |
| JSON-RPC, gRPC, gRPC-Web, Connect | The hub's bridges, on the same port |
| An API explorer | The hub's OpenAPI and OpenRPC documents, and gRPC reflection |

The hub hosts every bridge from the moment the server runs, and asks every bridged call for a credential, as it does a Sparrow session. Terminals, files and port forwards stream bytes, so they stay on Sparrow and gRPC.
