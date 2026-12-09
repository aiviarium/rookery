# The console in the desktop app {#console}

Rookery's console is a web module, `rookery.console.web`, which the hub serves from the facet `rookery.console`. Sparrow's desktop app loads it after you connect to the hub and sign in.

## What it has {#what_it_has}

| Place | Shows |
| --- | --- |
| Overview | How many hosts are online, offline and pending, failed units and jobs |
| Hosts | Every host you may view. A host's page has its overview, sessions, files, units, logs, actions and access. A terminal is a view of a host's session |
| Machines | The machines provisioners made, and making new ones |
| Provisioners | The registered provisioners, their settings and health |
| Plugins | Sources, installed plugins, and accepting newer commits |
| Access | People, groups and grants |
| Network | The edge and its relay, and every host's link |
| Jobs | Applies, roll-outs and other jobs, with their logs |
| Audit | Who did what |

Everything the console does goes through the same facets as the CLI. Each place shows only what you may view.

## Connect the desktop app {#connect_the_desktop_app}

The desktop app connects to the hub on its edge. In the app, connect a hub with its address, `https://hub.example.com:7443`, and the pin `rookery server install` printed. `sudo rookery server status` on the server shows both again. Sign in at Zitadel when the app asks. The console appears once the module is loaded.

## Plugins in the console {#plugins_in_the_console}

A plugin's client half is a web module of its own, `rookery.p.<plugin>.client`. It loads beside the console. See [Client halves](#learn.extend.client_halves).

## Trying it from a checkout {#trying_it_from_a_checkout}

`make web-dev` runs a hub with fakes and a host, and serves Sparrow's desktop page against them, to try the console in a browser. See [Building and testing](#learn.reference.building).
