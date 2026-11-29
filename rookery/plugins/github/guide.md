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

A `GH_TOKEN` secret given to the host works without signing in and takes
precedence over a login.
