# Workstation

This plugin comes with Rookery and sets up what people and an agent work
with on a workstation.

| Feature | What it installs |
| --- | --- |
| `workstation/desktop` | One XFCE session on display :1 as the agent, in TigerVNC with noVNC beside it, and a guide for agents |
| `workstation/toolchains` | Node.js and the toolchains of the chosen categories, through mise and Ubuntu's packages, and Chrome |
| `workstation/applications` | LibreOffice, GIMP, Firefox, the command line programs the agent works with and Python tools for documents |

Each feature's config is in its `plugin.ts`, with a label and a default for
every field; `rookery plugin check` prints them.
