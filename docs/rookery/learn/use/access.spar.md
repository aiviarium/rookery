# Access and sign-in {#access}

People sign in at the server's own sign-in, which `rookery serve` serves at the edge: passkeys, and passwords unless the operator turns them off. No other provider takes its place. The hub checks their tokens on every session and reads their roles as groups. Rookery keeps a record for each person, made with their account, and the grants on hosts, provisioners and records.

## Signing in {#signing_in}

```bash
rookery login                    # sign in, in the browser
rookery login --device           # with a code, from SSH or a machine with no browser
rookery logout
```

The CLI signs in with PKCE and a loopback redirect on port 47999 (`--redirect-port`). `--no-browser` prints the URL instead of opening it. The tokens are kept per issuer in `tokens.json` in the CLI's config directory, and refreshed as needed.

On the server itself, `rookery login` finds the hub from the server's own files. To point the CLI at a hub by hand: `rookery login --hub https://hub.example.com:7443 --pin PIN`, with the pin `rookery server install` printed.

## Groups and levels {#groups_and_levels}

Every account has one role: `admin`, `ops` or `member`. The hub names the sign-in by its issuer ID, the host of its URL (for `id.example.com`, that is `id.example.com`), and sees the roles as `group:admin@id.example.com`, `group:ops@id.example.com` and `group:member@id.example.com`. A person is `user:<sub>@id.example.com`.

| Group | On Rookery's facets | On hosts |
| --- | --- | --- |
| `admin` | `manage` | `manage` |
| `ops` | `use` | `manage` |
| `member` | Every facet at `use` with per-resource checks, except `rookery.audit`, `rookery.plugins`, `rookery.profiles`, `rookery.release` and `rookery.server` | What their grants give |

Administrators are the people with the role `admin`, and the hub's bootstrap administrator. They manage everything in Rookery, including every space and plugin method marked for administrators.

Grants go to people, groups, nodes, and plugins as `plugin:<id>`. Plugins acting on their own get only what they were granted. The levels are `view`, `use` and `manage`. On a host, `use` acts as the agent account: sessions, files, `exec` and the actions the agent may run. `manage` also runs as root or another account, and runs the actions of level `manage`.

The install prints the first admin's invite link, and keeps it in `/var/lib/rookery/serve/first-admin-link.json`, readable by root, until it is used. `sudo rookery server first-admin` makes another while no admin is active.

## People {#people}

An admin adds, deactivates, reactivates and removes people with the CLI, or with the calls of `rookery.accounts` from any client:

```bash
rookery user list
rookery user invite bob@example.com --name "Bob Example" [--group ops]
rookery user deactivate bob@example.com
rookery user reactivate bob@example.com
rookery user reset bob@example.com
rookery user role bob@example.com admin
rookery user remove bob@example.com
```

An account is named by its email address, its login or its subject. An invited person gets an account whose login is their email address and the role `member`, or the one `--group` gives. The command prints a one-time link that sets the account up, to pass on: Rookery sends no mail. A reset works the same way, for an account that has been set up: one that was invited and never set up has no sign-in to reset, so remove it and invite the person again. `rookery user role` makes a person an administrator (`admin`) or returns them to `member`; you cannot change your own role, and the last administrator stays. Removing someone deletes their account; Rookery keeps their record, disabled, so history keeps their name. Nobody can deactivate or remove their own account, and the last administrator stays.

Each person adds and removes their own passkeys and password through `rookery.accounts`, and signs in with `rookery login`.

Each person sets their own handle, pronouns and picture under People › You. The picture is a PNG, JPEG, WebP or GIF of at most 1 MiB. Everyone on the server can see it, and Sparrow shows it beside the person's name.

## Guests from another hub {#guests_from_another_hub}

Someone a peer hub vouches for calls as `peer:<hub>/user:<sub>`. Rookery treats them as a guest:

| A guest | |
| --- | --- |
| Gets in | Through a grant to that principal, or to a group it is in, on a project or another space, made in its Members view like any other |
| Finds | The people of the spaces they can view, and nobody else |
| Calls | People search, their spaces and the settings there. Rookery refuses everything else |
| Settings | The values of the server and their spaces, with no personal layers |

People who can view such a space find its guests in search, shown as `name · hub`.

## Grants on one host {#grants_on_one_host}

Members get to a host only through a grant on it. Grants are made with `rookery.access`, for a host, a provisioner or another resource. A grant can be to a person or a group, and grants are inherited from a resource's parents. Rookery writes grants on hosts into the hub's policy at once, as grants such as `[user:<sub>@<issuer ID>, host.<id>.*, use]`, which cover the host and its services.

## Automation {#automation}

A program that acts for itself signs in to the hub with a key, `key:<fingerprint>`, made with `sparrow key new`, and gets its access through grants. The sign-in issues no tokens for programs.

## Without the sign-in {#without_the_provider}

When the sign-in is down, `rookery` on the server still works over the local socket, without a token. See [Break-glass](#learn.use.break_glass).
