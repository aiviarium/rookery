# GitLab

This plugin installs GitLab's command line tool, `glab`, on a workstation and
sets git up to use its login for gitlab.com or a self-managed GitLab.

## The feature `gitlab/cli`

    rookery profile set HOST --feature gitlab/cli
    rookery apply HOST

| Part | Set-up |
| --- | --- |
| glab | GitLab's latest release, checked against the release's `checksums.txt` |
| The host | `gitlab.com`, or the feature's `host` |
| Git | Uses glab's login through `glab auth setup-git`, or its https protocol |

| Action | What it does |
| --- | --- |
| `status` | Whether `glab` is signed in for the agent account, and as whom. |
| `login` | Runs `glab auth login` as the agent in a terminal. Sign in through your browser or paste a token. |

## Signing in

Sign in with the `login` action. The browser sign-in stays with glab on the
host.

An `Access token` secret is the other way. It needs the `api` and
`write_repository` scopes. Rookery keeps it sealed and writes it to glab on
standard input, so it never appears in a command line. A token that is
cleared leaves a browser sign-in as it is.
