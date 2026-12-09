# Access and sign-in {#access}

People sign in at an OpenID provider, Zitadel by default. The hub checks their tokens on every session and reads their roles as groups. Rookery keeps a row for each person, made at their first sign-in, and the grants on hosts, provisioners and records. Tokens for people come only from the provider.

## Signing in {#signing_in}

```bash
rookery login                    # sign in, in the browser
rookery login --device           # with a code, from SSH or a machine with no browser
rookery logout
```

The CLI signs in with PKCE and a loopback redirect on port 47999 (`--redirect-port`). `--no-browser` prints the URL instead of opening it. The tokens are kept per issuer in `tokens.json` in the CLI's config directory, and refreshed as needed.

On the server itself, `rookery login` finds the hub from the server's own files. To point the CLI at a hub by hand: `rookery login --hub https://hub.example.com:7443 --pin PIN`, with the pin `rookery server install` printed.

## Groups and levels {#groups_and_levels}

The install makes a project named Rookery in Zitadel, with three roles. Zitadel writes a person's roles in that project, and only those, into a `groups` claim. The hub names the provider by an issuer ID, the host of its URL (for login.example.com, that is `login.example.com`), and sees the roles as `group:admin@login.example.com`, `group:ops@login.example.com` and `group:member@login.example.com`. A person is `user:<sub>@login.example.com`. Set `id` in `hub.oidc` of `server.json` to name the issuer another way.

| Group | On Rookery's facets | On hosts |
| --- | --- | --- |
| `admin` | `manage` | `manage` |
| `ops` | `use` | `manage` |
| `member` | Every facet at `use` with per-resource checks, except `rookery.audit`, `rookery.plugins`, `rookery.profiles`, `rookery.release` and `rookery.server` | What their grants give |

Rookery has one rule for who administers it: a person in the admin group of their provider, or in Rookery's own `admins` group. The `admins` group is for installations without Zitadel, and the first person to sign in joins it. Either way, they manage everything in Rookery, including every space and plugin method marked for administrators.

Grants go to people, groups, nodes, and plugins as `plugin:<id>`. Plugins acting on their own get only what they were granted. The levels are `view`, `use` and `manage`. On a host, `use` acts as the agent account: sessions, files, `exec` and the actions the agent may run. `manage` also runs as root or another account, and runs the actions of level `manage`.

The install makes the first admin, the user `admin` with the email address it was given, and gives it the role `admin`. Its password is in `/var/lib/rookery/secrets/zitadel-admin-password` on the server.

## People {#people}

With Zitadel, Rookery manages its accounts: the console's Access place lists them under People, with their state (active, invited, deactivated or locked) and whether they have signed in, and an admin adds, deactivates, reactivates and removes people there or with the CLI:

```bash
rookery user list
rookery user invite bob@example.com --name "Bob Example" [--group ops] [--mail]
rookery user deactivate bob@example.com    # at Zitadel and in Rookery
rookery user reactivate bob@example.com
rookery user reset bob@example.com [--mail]
rookery user remove bob@example.com
```

An account is named by its email address, its login or its subject. An invited person gets an account whose login is their email address, the role `member` in the Rookery project, and the Rookery groups given with `--group`. Without `--mail` the command prints a one-time link that sets the account up, to pass on; with it Zitadel mails the invitation, which needs SMTP set up in Zitadel's console. Password resets work the same way. Removing someone deletes their account at Zitadel; Rookery keeps its record of them, disabled. Nobody can deactivate or remove their own account, and the last administrator stays.

`rookery serve` calls Zitadel as the machine user `rookery-users`, which holds only `ORG_USER_MANAGER` in the Rookery organisation. The install makes it, and its key is `/var/lib/rookery/secrets/zitadel-users-key.json`, readable by the rookery account. People's names, logins and email addresses come from Zitadel too: Rookery reads them the first time someone signs in, and again whenever an admin lists the accounts.

Roles other than `member` are given in Zitadel's console, at `https://id.example.com/ui/console`. A person signs in with `rookery login`, or with the Sparrow desktop app's connect link.

Each person sets their own handle, pronouns and picture under People › You. The picture is a PNG, JPEG, WebP or GIF of at most 1 MiB. Everyone on the server can see it, and Sparrow shows it beside the person's name.

## Guests from another hub {#guests_from_another_hub}

Someone a peer hub vouches for calls as `peer:<hub>/user:<sub>`. Rookery treats them as a guest:

| A guest | |
| --- | --- |
| Gets in | Through a grant to that principal on a project or team, made in its Members view like any other |
| Finds | The people of the spaces they can view, and nobody else |
| Calls | People search, their spaces and the settings there. Rookery refuses everything else |
| Settings | The values of the server and their spaces, with no personal layers |

People who can view such a space find its guests in search, shown as `name · hub`.

## Grants on one host {#grants_on_one_host}

Members get to a host only through a grant on it. Grants are made in the console's Access place and on each host's page, for a host, a provisioner or another resource. A grant can be to a person or a group, and grants are inherited from a resource's parents. Rookery writes grants on hosts into the hub's policy at once, as grants such as `[user:<sub>@<issuer ID>, host.<id>.*, use]`, which cover the host and its services.

Access stays Rookery's: groups and grants, whatever the provider.

## Another provider {#another_provider}

```bash
rookery server install --oidc-issuer https://login.example.com --oidc-client CLIENT_ID [--oidc-audience AUD]
```

The install then leaves Zitadel out, and people are managed at the provider: the Access place lists those who have signed in, by their subject, and says so; `rookery user` answers that it is not available. An admin can still stop someone in Rookery from the Access place. The provider needs a public client for the CLI with a loopback redirect, and a `groups` claim with `admin`, `ops` or `member` in the access token. The hub checks the tokens against the issuer, with `--oidc-audience` as the audience, which is the client ID by default.

## Automation {#automation}

Service accounts and personal access tokens come from the provider. Zitadel has both. The hub checks opaque tokens through introspection. A service account is a `user:<sub>@<issuer ID>` like a person and gets its access through roles and grants.

## Without the provider {#without_the_provider}

When Zitadel is down, `rookery` on the server still works over the local socket, without a token. See [Break-glass](#learn.use.break_glass).
