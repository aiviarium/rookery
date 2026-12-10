# Rookery interfaces

The Sparrow interface documents Rookery's facets implement: the host
controller, provisioners, the domain facets of node `rookery`, the platform
facets, and a sketch of the console's. Each is written in Heron, with
`std/sparrow`. Everything else here is generated from that source.

The reference of every interface is on the
[reference](../../docs/rookery/learn/reference/interfaces.heron.md).

## Layout

| Path | What it is |
| --- | --- |
| `heron/<name>/index.heron` | One Heron tree per interface, such as `heron/rookery.host/index.heron`. `heron/lib.heron` holds the library types every interface may reach, such as `Principal`, `JobRef`, `Failure` and `ErrorDetail`; `heron/lib/` those a few include, and `heron/lib/platform.heron` those of the platform's interfaces. |
| `heron/generate.sh` | Writes `documents/` from the trees with `heron generate sparrow`, at the heron version it pins; `--check` fails on a stale document. |
| `documents/` | Generated. Each interface's canonical document, which the Go package embeds. |
| `all.go`, `platform.go` | The interfaces in order, with who implements them, their summaries and their retired ids: the rookery program's (`Rookery`) and the platform's program's (`Platform`), which share `rookery.access`, `rookery.secrets`, `rookery.jobs` and `rookery.audit`. |
| `conform/` | Helpers for implementers: `Facet` derives a facet from an interface, `Bind` attaches handlers by method name, `AssertImplements` checks a facet in one line. |
| `internal/gen/`, `cmd/gen/` | The generator. |
| `docs/` | Generated. The reference page of every interface, and `README.md` the list. |
| `vectors/` | Generated. Per interface: the canonical encoding, the hash, a conforming facet, a facet that does not conform, and a sample value of every type. `index.json` lists them. `interfaces.cbor` is the list of the current documents. |
| `../../api/src/index.ts`, `../platform/packages/api/src/index.ts` | Generated. The TypeScript types and method descriptors of `@aiviarium/rookery-api`, every interface the rookery program publishes, and of the platform's client package, every interface its program publishes. |

Run `go test ./...` here to check the definitions, the conformance helpers
and that the generated files are up to date.

## IDs

IDs are part of the wire format, so every ID is written down.

- Types and sigils 64 to 127 are the core library. They have the same IDs in
  every interface, and an interface carries only those it reaches.
- An interface's own types and sigils use 128 to 511.
- Libraries shared by a few interfaces use 512 and up.
- Methods are numbered in blocks per service, so a service can grow without
  renumbering.

## Adding or changing a method

1. Edit the interface's tree. Add the call to its service with a `///`
   description, and its entry in the interface's service block with an
   unused ID in the service's block, its level
   (`annotation("sparrow.level", "manage")` if it needs it) and the core
   codes it answers with (`annotation("rookery.errors", [...])`).
2. Put new types in the same tree, with an entry and an ID from 128. Use a
   library type when one fits rather than defining another.
3. Raise the minor version in the tree and in `all.go` or `platform.go` (1.0.0 to 1.1.0).
4. Run `heron/generate.sh`, `go run ./cmd/gen`, then `go test ./...`.
5. Commit the source and the generated files together.

The generator refuses a breaking change to an interface that is already in
`vectors/`. While the interfaces are unpublished, `-allow-breaking` lets a
change through. After publication a breaking change means a new major
version, which is a new interface (`rookery.host@2`) beside the old one.

## Evolution rules

Inside a major version an interface only grows (core 6.7). You may add
types, services, methods, sigils, enum values and union variants, add
optional fields with new tags, rename anything, change descriptions, move a
method to another service, and remove an optional field or a variant, which
stays as a tombstone. You may not change a method's input or output or its
flags 0x2, 0x8 and 0x10, change a field's type or kind, make a field
required or a required field optional, reuse a tag, or remove an enum value
or a required field. Readers handle enum values and variants they don't
know. When a change is not allowed, add a new definition instead, or start
a new major version.

## Rules for every interface

They follow the [topology](../spec/rookery/topology.heron.md) of Rookery's spec, `rookery.topology`. Check each one before a change is merged.

- [ ] **No assumed client.** The method works the same from the CLI, the
  module, another server, a node acting for a person, a service account or
  a script. It needs no prompts, redirects, links to open, tickets or web
  modules.
- [ ] **Identity comes from the call.** No parameter says who the caller
  is. A method for unknown callers says so with a `use` grant to `*`, and
  is safe to call that way.
- [ ] **Long work is a job.** A method that starts work returns a `JobRef`,
  and the caller follows it with `rookery.jobs` `Jobs.watch`.
- [ ] **Errors are core codes with typed details.** The method lists the
  codes it uses. Details are a core `ErrorDetail`, never text meant only
  for a person.
- [ ] **UI-only methods live in `rookery.console`.** Nothing outside the
  module depends on it, and everything it returns can also be had from the
  other facets.
- [ ] **The CLI uses no private surface.** Anything `rookery` can do,
  another program can do through the same facets.

And from how these are written:

- [ ] Shared types are defined once, in the core library or `libs.go`.
- [ ] Data that flows uses a stream, and bytes use a byte stream.
- [ ] New fields are optional. Choices that may grow are unions or enums.
- [ ] Names follow the neighbouring methods: `list`, `get`, `create`,
  `update`, `watch`. `remove` takes away something registered or
  configured; `delete` destroys content, such as rows, documents or blobs.
