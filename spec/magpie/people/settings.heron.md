# Settings {#settings}

A setting is declared by an app or by Magpie, with its type, its default and the scopes it
may be set at. A value is stored for a scope and a subject, and a read resolves a chain of
layers from the location it is made at.

| Scope        | Subject                  | Who may set it                                  |
| ------------ | ------------------------ | ----------------------------------------------- |
| `default`    | none                     | Declared; the namespace's owner may change it   |
| `deployment` | none                     | The server's configuration, read-only           |
| `global`     | none                     | Administrators                                  |
| `host`       | `host:<id>`              | Administrators, or `manage` on the host         |
| `space`      | `space:<uuid>`           | `manage` on the space                           |
| `user`       | `user:<sub>`             | That person                                     |
| `member`     | `user:<sub>@space:<uuid>` | That person, if they can view the space        |
| `fixed`      | none                     | The server's configuration, read-only over all  |

<term id="location">
Where a read happens: who asks, which space they are in, if any, and which host, if any.
</term>

<term id="client_preference" aliases={["client preference"]}>
An opaque value stored under `client.<app>.<name>` in the `magpie` namespace for a client's own
settings, without Magpie declaring the key or knowing which clients exist.
</term>

<rule id="chain" refs="system.server">
<must>resolve a setting through the chain `default`, `deployment`, `global`, `host`, each space from the root down to the current one, `user`, `member`, `fixed`, each layer overriding the ones before it, skipping the scopes the setting may not be set at</must>
<then>personal values win over a project's unless the project locks its value or the server fixes it</then>
</rule>

<rule id="locks" refs="system.server">
<must>let any layer up to and including `space` lock its value, end the chain at the outermost lock, and refuse writes to the layers after it</must>
<then>a server lock beats a project lock, and a team enforces its rules over a person's preference</then>
</rule>

<rule id="merge_modes" refs="system.server">
<must>replace a structured value as a whole, unless its declaration asks to merge objects or lists per entry, whose entries stay lockable</must>
</rule>

<rule id="entries_explain" refs="system.server">
<must>answer a read of a setting with its value, the layer it comes from, every layer of the chain with its value and lock, and the layers the caller may write it at</must>
</rule>

<rule id="changes_announced" refs="system.server">
<must>announce every change of a setting with its namespace, key and layer, so clients read it again</must>
</rule>

<rule id="audited_layers" refs="system.server">
<must>audit writes at `global`, `host` and `space`</must>
</rule>

<rule id="secret_settings" refs="system.server">
<must>seal a setting declared secret and return it only to the app that declared it</must>
</rule>

<rule id="client_preferences" refs="system.server">
<must>accept any [client preference](#people.settings.client_preference) key of the form `client.<app>.<name>` (each segment letters, digits, `-` and `_`, up to 200 characters) in the `magpie` namespace at `user`, `space` and `member` scopes without declaring it, resolve it through those scopes as any setting does, and omit it from listings of declared settings</must>
<then>any client stores per-person and per-space settings without Magpie knowing which clients exist</then>
</rule>

<rule id="client_preference_limits" refs="system.server">
<must>store each [client preference](#people.settings.client_preference) as an opaque structured value capped at 64 KiB, refusing larger values and never interpreting its content</must>
</rule>

<rule id="device_layer_stays" refs="system.client">
<must>keep window and layout state that belongs to one device on that device, never in Magpie's settings</must>
</rule>

<rule id="magpie_settings_settings_methods" refs="system.server">
<must>offer each `Settings` method of `magpie.settings` as its declaration gives it: `get` at `use` answers a setting as it resolves for the caller; `list` at `use` answers every setting of a namespace as it resolves for the caller; `namespaces` at `use` answers the namespaces that declare settings, Magpie's first; `reset` at `use` takes a value at a layer away; `set` at `use` sets a value at a layer</must>
</rule>
