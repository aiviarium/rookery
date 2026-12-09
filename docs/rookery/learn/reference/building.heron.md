# Building and testing {#building}

## The repository {#the_repository}

| Path | Holds |
| --- | --- |
| `rookery/` | The Go module of the domain. The program is in `cmd/rookery`, the CLI in `cli/` and rookeryd in `hostd/`. The install, the relay, provisioning and machines have packages of their own |
| `platform/` | The Go module of the platform. It has the store on Postgres, data, jobs, documents, secrets and the plugin runtime. `rookery serve` does not run it; it takes the plugin runtime only. Rookery's own state, SQLite, is `rookery/state` |
| `rookery/` | The Go module of the domain. The program is in `cmd/rookery`, the CLI in `cli/` and rookeryd in `hostd/`. The install, the mesh, provisioning and machines have packages of their own |
| `platform/` | The Go module of the platform. It has the store on Postgres, data, jobs, documents and secrets. `rookery serve` does not run it; Rookery's own state, SQLite, is `rookery/state` |
| `rookery/` | The Go module. The program is in `cmd/rookery`, the CLI in `cli/` and rookeryd in `hostd/`. The install, the mesh, provisioning and machines have packages of their own |
| `interfaces/` | The interface documents of every facet, with test vectors and their generator |
| `api/` | `@rookery/api`, the TypeScript types of every interface. The console that uses them is Crow's |
| `rookery/plugin/` | The Heron kinds a plugin's `plugin.heron` is written in, at the version of Rookery's plugin API |
| `rookery/plugins/` | The built-in plugins, embedded in the program with their Heron definitions |
| `rookery/provision/ansible/` | The Ansible role an apply runs on a host, embedded in the program |
| `recipes/rescue-install/` | Installing Ubuntu from a provider's rescue system |

## Build {#build}

Building needs Go, at the version `go.work` names.

```bash
go build -o rookery ./rookery/cmd/rookery
./rookery version
```

The program embeds the role and the built-in plugins, both of which are committed. A release sets the version and commit with `-ldflags "-X main.version=0.5.0 -X main.commit=SHA"`. Without them, `rookery version` prints `dev`.

`make dist` builds what a release publishes: the program for each system, `webdev-linux-amd64` (the hub with fakes that clients test against), the install scripts, `release.json` and `SHA256SUMS` over all of them. `release.json` is what `rookery version --json` prints: the interfaces and contracts the release provides, such as `rookery.hosts 1.4.0`, `rookery.plugin-api` and each plugin capability, and the ones its command line requires.

After changing a built-in plugin's `plugin.heron`, raise its version there. The program embeds the definitions as they are, and nothing is generated from them.

## Check {#check}

`make help` lists every target:

| Target | Runs |
| --- | --- |
| `make go-check` | Build, vet, golangci-lint, gofmt, the unit tests and `gen-check`, which checks every generated file |
| `make test` | The unit tests of `rookery/` and `interfaces/`, with no Postgres |
| `make integration` | The whole program on its SQLite state |

Unit tests have a 60 s budget and must not need Postgres, Incus or Docker.

## Slower tests {#slower_tests}

| Target | Needs | Runs |
| --- | --- | --- |
| `make e2e` | Incus, Docker and Chrome | `rookery server install root@ADDRESS` over SSH into an Incus container, ending linked and signed in, then hosts, applies and machines |
| `make e2e-machines` | Incus and Docker | A nest in an Incus container, joined to a server in the test's process, makes machines that join and are applied |
| `make apply-contract` | Incus | The fake Ansible against `ansible-playbook` |
| `make engine-contract` | Incus and Docker | The fakes of Incus and Docker against the real engines |
| `make machine-images` | Incus and Docker | Builds the machine image `rookery-machine` for both, and its variant `rookery-machine-apply` that the e2e's hosts start from |

## The docs {#the_docs}

These pages and the spec are in [aiviarium/specs](https://github.com/aiviarium/specs), under `rookery/docs/` and `rookery/spec/`, and `heron generate docs` builds them. The [command reference](#cli) comes from the program's own flags: `rookery help --json` writes it, each release publishes it as `cli.json`, and these pages pin that file in `references.json` of aiviarium/specs.
