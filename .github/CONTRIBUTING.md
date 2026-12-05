# Contributing to Rookery

Thanks for wanting to help. This page says what Rookery is trying to be, and how
a change gets from an idea to `main`. Coding agents working in the repository
should also read [AGENTS.md](../AGENTS.md).

## What Rookery is

Rookery sets up Ubuntu hosts for coding agents and manages them afterwards. It
installs a desktop, an agent account, and whatever a host's profile switches
on. It can also create the machines, through provisioner plugins. Once the host
runs, Rookery shows its status and handles its sign-ins, updates, secrets and
shells.

It's a tool at the level of a framework, and it's kept narrow on purpose:

- **Not an agent runner.** Rookery doesn't run agents, schedule their work or judge
  their output. It prepares the machine they run on. An
  orchestrator is something a plugin installs, and Rookery doesn't try to
  become one.
- **Not a bundle.** The core is small, and we want it no larger. Coding agents, provisioners,
  toolchains and services are plugins, and a host only gets the ones its
  profile names. Whatever works as a plugin should be one, often in a
  repository of its own.
- **One host, described once.** A profile says what a host is. Installing and applying again read the same file. A feature that only
  works by logging in to the host and changing things by hand doesn't fit.
- **Built from plain parts.** Hosts are applied with an Ansible role, and every
  capability is a Sparrow facet any program can call. We prefer the plain way over the clever one, so that someone
  can read what happens to their machine.

A change that makes Rookery do more is weighed against these points. Doing the
same with less is always welcome.

## Before you write code

**Open an issue first.** This goes for features, for changes in behaviour and
for anything larger than an obvious fix. Say what you want to do and why. The
scope should be small enough to review in one sitting. Several small issues are
better than one large one.

Choose the form that fits:

| Form | For |
| --- | --- |
| Feature | Something Rookery can't do at all yet |
| Improvement | Something Rookery does already, but could do more easily, faster or more clearly |
| Integration | An agent, tool, provider or service, as a new plugin or in one that exists |

You don't have to wait for an answer before you start. Once the issue is
there, you can begin on the pull request straight away if you like. The order
is what matters, since the issue is where we find out whether the change
belongs in Rookery at all, and it's cheaper to find that out before the work is
done.

A few rules follow from that:

- A feature pull request with no issue behind it will be closed.
- Opening the pull request first and then filing an issue that summarises it
  doesn't count. The issue comes first.
- A first contribution always starts with an issue. Pull requests from
  accounts with no earlier issues or history in the project will be closed,
  however good the code is.

Typo fixes, broken links and small documentation corrections can go straight
to a pull request.

## How issues are handled

An issue's type, such as Bug, Feature or Improvement, says what kind it is.
Labels say the rest:

| Labels | Say |
| --- | --- |
| `area: …` | The task it's about, such as `area: deploy` or `area: access` |
| `needs triage`, `needs info`, `accepted`, `blocked` | Where the issue stands |
| `duplicate`, `out of scope`, `plugin candidate` | Why it was closed |

A new issue starts with `needs triage`. When it belongs in Rookery, it gets
`accepted`, and a pull request is welcome from then on. An idea that would
work better as a plugin is closed with `plugin candidate`, and one that
doesn't fit what Rookery is with `out of scope`.

## Using language models

Using a model to help is fine, and welcome. Most of Rookery was written with
one. What we ask:

- **You review it.** Read every line of a change before you submit it, and be
  able to explain it. The maintainer reviews it as well, but that's the second
  review, and yours comes first.
- **Use a capable model.** Weak models produce code that looks right and
  isn't, and reviewing that costs more than writing it would have.
- **No unattended submissions.** Issues and pull requests opened by an agent
  with nobody reading them will be closed.
- **Prose passes Vale.** The repository has style rules that catch the usual
  machine phrasing in documentation. They have to pass, see below.

Issues and commit messages may be written with a model too. We'd ask you to
write the core of an issue yourself first, even if a model tidies it
afterwards. A short account in your own words tells us more than a formatted page.

## Making the change

Sparrow's TypeScript package comes from the `deps/sparrow` submodule, so
clone with `--recurse-submodules` (or run `git submodule update --init`)
before `bun install`.

Everything runs through `make`, the same way as in CI. Go, Bun and Docker
cover most of it; `make help` lists the targets:

```bash
make go-check       # build, vet, lint, gofmt and the unit tests
make pg-up && make platform-test integration   # the platform on Postgres
make bun-check exthost-test                    # the TypeScript parts
make e2e-machines   # real machines in Incus and Docker, from a server in the test's process
make e2e            # the install and real machines in Incus (needs Incus, Docker and Chrome)
```

The [building reference](https://aiviarium.helight.dev/rookery/learn/reference/building/)
has the rest. Most behaviour is tested in one process with fakes, which
doesn't settle whether a change works on a real machine. Try a change that
touches a host on one as well: a server, a node's machine or a laptop
Rookery installed. Say in the pull request what you tried it on.

A pull request is ready when:

- The `make` targets of what it touches pass.
- You ran the change on a real host, when it touches anything a host does.
- Behaviour that changed has a test.
- The guide in aiviarium/specs (`rookery/docs/`) is updated in a pull
  request there, `docs/cli.md` is regenerated (`make cli-reference`), and
  `make vale` doesn't report warnings.
- What the command line does, another program can do through the same
  facets: a capability is a facet method first, and then a command.
- Commits have a short subject that says what changed.
- The pull request links its issue and stays within it. Leave unrelated
  cleanups for a pull request of their own.

## Reporting bugs

Open an issue with what you ran, what you expected and what happened. The
output of `rookery --version`, `rookery server doctor` and `rookery host status HOST` helps. Take
addresses, tokens and passwords out before you paste anything.

Don't report security problems in an issue. [SECURITY.md](SECURITY.md) says
where they go.

## Licence

Rookery is licensed under either of the [Apache License, Version 2.0](../LICENSE-APACHE)
or the [MIT license](../LICENSE-MIT), at your option. By contributing you agree
that your contribution is licensed the same way, with no further terms.
