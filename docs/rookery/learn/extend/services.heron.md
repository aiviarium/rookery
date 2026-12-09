# Host services {#services}

A feature can bring a service, which is a program rookeryd keeps running on each host the feature is applied to. The program speaks Sparrow on its standard input and output. rookeryd publishes the facets it names under the host's node, so people and other nodes call it through the hub like any facet of the host.

## Declaring a service {#declaring_a_service}

```
import("git+https://github.com/aiviarium/rookery//rookery/plugin@v1")

demo: plugin(
  name = "Demo",
  version = "0.1.0",
  permissions = [machines_apply],
  interfaces = ["interfaces/demo.agents.cbor"],
) {
  agents: feature(label = "Agents", tasks = "tasks/agents.yml") {
    service: daemon(command = ["demo-agents", "serve", "--stdio"], facets = ["agents"])
  }
}
```

| Field | Meaning |
| --- | --- |
| `command` | The program and its arguments. The program is an absolute path, or a name on the account's `PATH` |
| `account` | The account it runs as: `agent`, the default, or `root` |
| `facets` | The facets of the service's Hello that rookeryd publishes, by name: lowercase letters, digits, `-` and `_` |
| `uses` | The interfaces of the hub it calls, by name, optionally with a major version |

The feature's tasks install the program. rookeryd starts it once an apply that lists the feature succeeds, and again when rookeryd restarts.

## How rookeryd runs it {#how_rookeryd_runs_it}

| When | What rookeryd does |
| --- | --- |
| An apply lists the feature | Starts the service in a session of its account, with `ROOKERY_FEATURE` set to `plugin/feature`, `ROOKERY_NODE` to the host's node and `ROOKERY_CONFIG` to the feature's config |
| The service exits | Withdraws its facets and starts it again after a pause, from one second up to a minute |
| An apply changes the command, the account, the facets, the feature's config or the plugin's version | Stops the service and starts the new one |
| An apply no longer lists the feature, or rookeryd stops | Sends the service's process group `SIGTERM`, then `SIGKILL` after five seconds |

## Its config {#its_config}

`ROOKERY_CONFIG` holds the feature's [config](#learn.extend.features.config) as one JSON object, with a key for each field the last good apply recorded: the values the profile gave, and the defaults of the fields it left out. A field that is optional and has no value is left out. A list is a JSON array, a number a number, and a bool `true` or `false`. A change to the config, such as a profile that sets another value, starts the service again with the new object.

A secret is never in it. A declared secret is delivered with the apply for the tasks, and is not recorded.

```ts
const config = JSON.parse(process.env.ROOKERY_CONFIG ?? "{}") as { greeting?: string; names?: string[] }
```

The command is the same on every host. A service reads what differs from the config.

The service is the Sparrow client on its pipe, and rookeryd the server. Its standard error goes to rookeryd's log, one line at a time.

## Its facets {#its_facets}

Each facet named in `facets` is published as `host.<id>.svc.<plugin>.<feature>.<name>`, such as `host.<id>.svc.demo.agents.agents`. The host's grants cover it, so whoever may use the host may call it. rookeryd forwards each call to the service with the caller's principal, groups and context as the hub set them. The service reads them as on any trusted link, and makes its own checks for anything finer.

On the same pipe, the service can call the host's own facet, `host.<id>`, as its account, as a program on the host can through rookeryd's local socket.

A facet that claims an interface is published only with that interface's document. rookeryd's node brings it, from the plugin's `interfaces` or, when the service lists its own documents in `sparrow.interfaceDocuments`, from the service. Without a document the hub refuses the claim, and rookeryd logs it and carries on with the rest.

## Interface documents {#interface_documents}

The `interfaces` of the plugin node list Sparrow interface documents in the plugin's folder, each a file in Sparrow's CBOR encoding. Rookery reads them when it evaluates the definition. They are reviewed and stored with it. An apply sends them to the host with each feature that has a service, and the host keeps them in its record. rookeryd's node lists them with the service's facets, so the hub accepts the claims and clients can look the interfaces up in the hub's `sparrow.interfaces`. The hub's own document holds none, however many plugins or releases link.

```ts title="scripts/interfaces.ts"
import { writeFileSync } from "node:fs"
import { schema } from "@aiviarium/sparrow"
import { agents } from "../src/interface"

writeFileSync("interfaces/demo.agents.cbor", schema.encodeInterface(schema.canonicalInterface(agents)))
```

| Rule | Why |
| --- | --- |
| At most 16 documents, each up to 256 KiB | They travel in the hub's document |
| Names under `rookery.` and `sparrow.` are refused | Those are Rookery's and Sparrow's own |
| No two documents of one name and version | The hub keys them so |
| The file is inside the plugin's folder | The definition is reviewed with what it brings |
