# Building and testing {#building}

## The repository {#the_repository}

| Path | Holds |
| --- | --- |
| `rookery/` | The one Go module of Rookery. The program is in `cmd/rookery`, the CLI in `cli/` and rookeryd in `hostd/`. The install, the mesh, provisioning and machines have packages of their own. Its records are on the platform's storage, in `store/` |
| `rookery/interfaces/` | The interface documents of every facet, with test vectors and their generator |
| `rookery/plugin/` | The Heron kinds a plugin's `plugin.heron` is written in, at the version of Rookery's plugin API |
| `rookery/plugins/` | The built-in plugins, embedded in the program with their Heron definitions |
| `rookery/provision/ansible/` | The Ansible role an apply runs on a host, embedded in the program |
| `rookery/platform/` | The platform: the primitives and the first-party apps, with a program and installer of their own for now |
| `spec/`, `docs/rookery/` | The specs, in Heron, and these pages |
| `recipes/rescue-install/` | Installing Ubuntu from a provider's rescue system |

## Build {#build}

Building needs Go, at the version `go.work` names, and a checkout of Sparrow beside this repository at the commit in `sparrow.rev`. The go.mod requires Sparrow's modules at `v0.0.0`, and `scripts/go-work` writes the workspace file that points them at the checkout.

```bash
export GOWORK=$(scripts/go-work)
go build -o rookery ./rookery/cmd/rookery
./rookery version
```

The program embeds the role and the built-in plugins, both of which are committed. A release sets the version and commit with `-ldflags "-X main.version=0.5.0 -X main.commit=SHA"`. Without them, `rookery version` prints `dev`.

`make dist` builds what a release publishes: the program for each system, the install scripts, the manifest `release.json`, and `SHA256SUMS` over all of them. `release.json` is what `rookery version --json` prints: the interfaces and contracts the release provides, such as `rookery.hosts 1.4.0`, `rookery.plugin-api` and each plugin capability, and the ones its command line requires. The release workflow runs it for a tag `vX.Y.Z` and attaches the files to a GitHub release.

After changing a built-in plugin's `plugin.heron`, raise its version there. The program embeds the definitions as they are, and nothing is generated from them.

## Check {#check}

`scripts/check LANE...` runs the checks CI runs, one job for each lane, and `scripts/check -l` lists them. It builds against the Sparrow checkout beside the repository, or the one `SPARROW_DIR` names.

| Lane | Runs |
| --- | --- |
| `go` | gofmt, build, vet and golangci-lint of the module |
| `gen` | The interface documents and generated files, which must regenerate with no diff |
| `rookery` | The unit tests of `rookery/` outside `rookery/platform/` |
| `integration` | The whole program on its SQLite state |
| `platform` | The platform's tests that need no Postgres, and the conformance coverage of the storage spec |
| `pg`, `s3` | The platform's tests on Postgres and its byte stores on S3, in throwaway Docker containers |
| `spec` | `heron check`, `lint` and `fmt` on the specs and these pages, and Vale on the plugins' guides |
| `sh` | The install scripts: syntax, shellcheck and an install against signed releases |
| `plugins` | A built-in plugin that changed has a new version |

Unit tests have a 60 s budget and must not need Postgres, Incus or Docker.

## Slower tests {#slower_tests}

| Target | Needs | Runs |
| --- | --- | --- |
| `make e2e` | Incus and Docker | `rookery server install root@ADDRESS` over SSH into an Incus container, ending linked and signed in, then hosts, another hub that mounts it, applies, machines, backups and a restore through the hub; then a server behind a relay (`make e2e-relay` alone) and a single machine that joins as its own host (`make e2e-single`) |
| `make e2e-vm` | Incus with KVM, and Docker | What `make e2e` runs, inside an Incus VM that has Incus, from its upstream packages, and Docker of its own, so that nothing of Rookery runs on this machine |
| `make e2e-machines` | Incus and Docker | A nest in an Incus container, joined to a server in the test's process, makes machines that join and are applied |
| `make apply-contract` | Incus | The fake Ansible against `ansible-playbook` |
| `make engine-contract` | Incus and Docker | The fakes of Incus and Docker against the real engines |
| `make machine-images` | Incus and Docker | Builds the machine image `rookery-machine` for both, and its variant `rookery-machine-apply` that the e2e's hosts start from |

CI runs them nightly, with the macOS and Windows builds, and on request.

## The docs {#the_docs}

These pages are in `docs/rookery/` and the spec in `spec/rookery/`. `scripts/heron` builds the `heron` of the Sparrow checkout, and `scripts/heron generate docs` builds them. The [command reference](#cli) is a copy of what the program's own flags say: `rookery help --json` writes it, and each release publishes it as `cli.json`.
