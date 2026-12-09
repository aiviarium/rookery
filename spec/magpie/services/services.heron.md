# Services {#services}

Each service is one facet of the node `magpie`, with an interface of its own of the same name.

| Facet               | Offers                                                                                                  |
| ------------------- | ------------------------------------------------------------------------------------------------------- |
| `magpie.data`       | Collections of typed rows, a structured filter, live queries and a change feed as streams, references, history and search |
| `magpie.entities`   | Entities by URI scheme, resolved and searched across every collection and service that registers a scheme |
| `magpie.documents`  | Rich-text documents and pages with live collaborative editing, versions and search ([documents](#services.documents)) |
| `magpie.issues`     | Issues of keyed spaces, workflow states, boards, saved views, comments and history ([issues](#projects.issues)) |
| `magpie.messages`   | Space channels, direct and group conversations, threads, reactions, read state and retention ([messaging](#projects.messages)) |
| `magpie.sources`    | Repositories, change requests, statuses, actions and timelines, and folder sources ([sources](#node.sources)) |
| `magpie.jobs`       | Jobs, leases and their logs, followed with `watch`                                                      |
| `magpie.topics`     | Durable topics with subscriptions, acknowledgements and dead letters, for services                      |
| `magpie.events`     | At-most-once events                                                                                     |
| `magpie.notify`     | Each person's inbox of notifications, answers, read state and preferences ([notifications](#services.notifications)) |
| `magpie.settings`   | Settings resolved through layered scopes ([settings](#people.settings))                                 |
| `magpie.storage`    | Revisioned values by namespace                                                                          |
| `magpie.secrets`    | Sealed values ([storage and secrets](#services.secrets))                                                |
| `magpie.blobs`      | Content-addressed files                                                                                 |
| `magpie.spaces`     | Spaces: personal, team and project spaces and the kinds apps declare ([projects](#projects))            |
| `magpie.access`     | Grants on spaces, documents and rows ([grants](#services.access))                                       |
| `magpie.audit`      | The audit log of changes that need one                                                                  |
| `magpie.users`      | People and groups ([people](#people.people))                                                            |
| `magpie.apps`       | The collections, kinds of space and settings each app declares ([apps](#node.apps))                     |
| `magpie.directory`  | People for any client, as the hub's `sparrow.directory` interface ([directory](#node.directory))        |
| `magpie.server`     | The server's version, the newest release, and upgrading it ([upgrades](#node.install.upgrade))          |

<rule id="app_collections_apart" refs="system.server">
<must>keep each app's collections apart from Magpie's own and from other apps', and let an app reach only its own namespace's through the data service unless a grant says otherwise</must>
</rule>
