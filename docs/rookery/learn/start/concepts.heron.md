# How it fits together {#concepts}

Every part of Rookery is a node or a client of one Sparrow hub. The hub routes every call, and every machine reaches it over one authenticated link it dials itself.

```text
 your machine                    the server (control host)
 ┌──────────────┐               ┌─────────────────────────────────────────────┐
 │ rookery CLI  │── link ──────▶│ rookery hub ◀── rookery serve (node rookery)│
 │ desktop app  │               │                  └ extension host (Bun)     │
 └──────────────┘               │ state file, Zitadel, the edge               │
 │ rookery CLI  │── mesh ──────▶│ rookery hub ◀── rookery serve (node rookery)│
 │ desktop app  │               │                                             │
 └──────────────┘               │ state file, Zitadel, Nebula lighthouse       │
                                └───────────────────────▲─────────────────────┘
                                                        │ link
                                ┌───────────────────────┴─────────────────────┐
                                │ a host: rookeryd (node host.<id>)           │
                                │         box on its socket                   │
                                └─────────────────────────────────────────────┘
```

## The parts {#the_parts}

All of them are the one `rookery` program, run as different commands by their own systemd units.

| Part | Runs on | What it does |
| --- | --- | --- |
| `rookery hub` | The server | The Sparrow hub. It checks who each caller is and what they may call, and routes the call |
| `rookery serve` | The server | Node `rookery`. It keeps hosts, profiles, provisioners, plugins and grants in its own state file, a SQLite database. It is the only writer of the hub's configuration |
| The extension host | The server, as a child of `rookery serve` | Runs the host halves of plugins on Bun |
| `rookery serve` | The server | Node `rookery`. It keeps hosts, profiles, provisioners, plugins and grants in its own state file, a SQLite database, and signs mesh certificates. It is the only writer of the hub's configuration |
| Zitadel | The server, in Docker | The default identity provider. Any OpenID provider can take its place |
| Postgres | The server, in Docker | Zitadel's database. `rookery serve` does not use it |
| `rookeryd` | Every host, as root | Node `host.<id>`. It serves the host's sessions, files, units, logs, actions and applies |
| `box` | Every host | The host's own end of Rookery, for programs on the host. It reaches rookeryd over its local socket |
| `rookery` | Your machine | The command line. It calls the hub as you, over the link it dials |

## Where calls go {#where_calls_go}

- **Control**, such as applying a profile or making a machine, goes from you to the hub to `rookery serve`. Rookery then calls the host through the hub.
- **Data paths**, such as terminals, files and logs, go from you through the hub to the host directly. A restart of `rookery serve` doesn't end a terminal.
- **Programs on a host** talk to rookeryd over its Unix socket. They never reach the hub themselves.

## Words used in these docs {#words_used_in_these_docs}

| Word | Meaning |
| --- | --- |
| Server, control host | The machine `rookery server install` set up. It runs the hub and `rookery serve` |
| Host | A machine rookeryd runs on, enrolled with Rookery. Its node at the hub is `host.<id>` |
| Host type | `managed`, `nest` or `workstation`. See [Hosts](#learn.use.hosts.host_types) |
| Profile | A host's type, plugin features and settings, kept by Rookery in numbered revisions |
| Apply | Running a host's profile on the host. Rookery sends a bundle, and Ansible runs there |
| Feature | Something a plugin installs on a host, named `plugin/feature`, such as `docker/engine` |
| Provisioner | A facet that makes machines, such as an Incus server on a nest |
| Machine | A container or VM a provisioner made. It becomes a host |
| Invite | A one-time token that lets a machine enrol as a host |
| Agent account | The account on a host that sessions and files act as at level `use`, `agent` by default |
| Facet | A named API at the hub, such as `rookery.hosts` or `host.<id>` |

## Links {#links}

Every host daemon, and every machine's, dials the hub's edge itself: QUIC first, then WebSocket on TCP port 443 when QUIC fails. A relay can stand in front of a server with no public address, carrying the edge's bytes without reading them. People reach the hub and the sign-in pages on the same edge. See [Hosts](#learn.use.hosts) and [The server](#learn.use.server.the_edge).

## Identity {#identity}

People sign in at the identity provider. The hub checks their tokens and reads their roles in Rookery's project as groups: `admin`, `ops` and `member`. Rookery adds grants on single hosts and provisioners. Hosts and `rookery serve` reach the hub with link credentials of their own. See [Access and sign-in](#learn.use.access).
