# Forgejo and Gitea

This plugin installs `tea`, the Forgejo and Gitea command line tool, on a
workstation and signs it in to a server such as Codeberg.

## The feature `forgejo/cli`

    rookery profile set HOST --feature forgejo/cli
    rookery apply HOST

| Part | Set-up |
| --- | --- |
| tea | Gitea's latest release, checked against the release's `checksums.txt` |
| The server | `https://codeberg.org`, or the feature's `url` |
| tea's config | `~/.config/tea/config.yml`, owned by the agent, 0600 |

| Action | What it does |
| --- | --- |
| `status` | Whether tea is signed in for the agent account, and as whom. |
| `login` | Runs `tea login add` as the agent in a terminal, which asks for a token. |

## Signing in

Sign in with the `login` action. It asks for a token, and tea keeps it.

An `Access token` secret is the other way. It needs repository read and
write. Rookery keeps it sealed and writes it to tea's own config, as
`tea login add` does, so it never appears in a command line. Clearing the
secret removes only a config Rookery wrote.
