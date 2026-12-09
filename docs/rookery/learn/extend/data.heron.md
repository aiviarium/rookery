# Data and settings {#data}

A plugin's definition declares features and provisioners, and nothing that Rookery would keep for it. Rookery runs no database for plugins, so a definition that declares any of these is refused: collections, settings, kinds of space or `migrateData`.

A review shows such a plugin refused with the reason `plugins.platform_parts`, and its install fails; the other plugins of its source review and install as usual. The plugin kinds have no nodes for them. The built-in plugins and Parrot's declare none of them.

## Values a client keeps {#values_a_client_keeps}

A client stores values of its own, such as how a person arranged its navigation or a dashboard, in `rookery.settings` under the namespace `rookery` and keys starting with `client.`. The client picks the rest of the key, as `client.<app>.<name>`, with names of letters, digits, `-` and `_`, up to 200 characters in all. Rookery declares none of these keys and doesn't read the values: each is any JSON value of up to 64 KiB. `Settings.list` leaves them out, and a settings page built on it doesn't show them.

They are set at three scopes, and resolve like any setting:

| Scope | Whose | Who writes it |
| --- | --- | --- |
| `space` | A space's, shared with everyone in it | Those who manage the space |
| `user` | The person's own | The person |
| `member` | The person's in one space | The person, if they can view the space |

`Settings.get` with a `space` gives the caller's value there: of the rows of the table, the last one that is set. The space's own value is in `layers`, the layer with scope `space` and that space. `Settings.reset` takes a value away, and the next one shows through. `rookery.settings.changed` tells the person, or the space's members, when one changes.

A value is sent as the core `Value`, with JSON's objects and arrays as its `map` and `list`.
