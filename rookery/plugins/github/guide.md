# GitHub

This plugin installs GitHub's command line tool, `gh`, on a workstation and
sets git up to use its login for github.com.

## The feature `github/cli`

    rookery profile set HOST --feature github/cli
    rookery apply HOST

| Action | What it does |
| --- | --- |
| `status` | Whether `gh` is signed in for the agent account, and as whom. Part of "Show who is signed in". |
| `login` | Runs `gh auth login` as the agent in a terminal, with a one-time code for github.com/login/device. |

## Signing in

Sign in with the `login` action. The browser sign-in stays with gh on the host.

An `Access token` secret is the other way. Rookery keeps it sealed and writes
it to gh on standard input, so it never appears in a command line. Clearing
the secret leaves a browser sign-in as it is.
