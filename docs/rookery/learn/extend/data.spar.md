# Data and views {#data}

A plugin's definition declares features, provisioners and services, and nothing Rookery keeps for it. Data and views belong to its services.

## Data {#data}

A plugin's feature service is an app like any other. Its node declares the collections, kinds of space and settings it keeps through `rookery.apps`, then reads and writes them through `rookery.data`, `rookery.entities`, `rookery.blobs`, `rookery.settings` and `rookery.storage`, and runs long work as jobs of `rookery.jobs`. It never reaches the database: the same calls work whether the server runs on Postgres or SQLite.

A definition that declares collections, settings or kinds of space itself is refused with the reason `plugins.platform_parts`, and its install fails; the other plugins of its source review and install as usual.

## Views {#views}

A plugin brings no code for clients. People see what it adds through views that a stock renderer draws:

| What | Its view |
| --- | --- |
| A feature's facet, `host.<id>.f2.<plugin>.<feature>` | Derived by the hub: a form for each action, labelled from the definition's `label`s and doc comments |
| A feature service's facet | The views its interface's Sparrow tree authors with `sparrow.facet`, or the view the hub derives when it authors none |
| A facet that builds its views as it runs | It implements `sparrow.views` itself, as an agent asking a person to approve a step does |

What a renderer can't draw from a facet's descriptions is a gap to fix in the descriptions, not a reason for a screen of the plugin's own.
