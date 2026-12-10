# Names and ids {#ids}

## Things you name {#things_you_name}

| Thing | Name | Rules |
| --- | --- | --- |
| Host | Its name, such as `dev-1` | 1 to 63 letters, digits and `-`. The name a seed gives the machine is its hostname too |
| Plugin | Its id, such as `incus` | Lowercase letters, digits and `-`, starting with a letter, at most 40 long. `rookery` is Rookery's own |
| Feature | `plugin/feature`, such as `incus/server` | The feature's part is lowercase letters, digits, `-` and `_` |
| Provisioner type | `plugin/type`, such as `incus/vm` | |
| Provisioner | Its name, such as `big-incus-vm` | Rookery names a nest's own `<host>-<plugin>-<type>`, with `-2` and so on when that is taken. `--name` renames one |
| Plugin job | `<plugin>.<name>` | |
| Account on a host | Such as `agent` | Lowercase letters, digits, `-` and `_`, starting with a letter or `_`, at most 32 long |

Commands take a host by its name, or by its node name `host.<id>`. A plugin source is taken by its id, as `rookery plugin source list` prints it, or `builtin`.

## Ids Rookery makes {#ids_rookery_makes}

| Thing | Id |
| --- | --- |
| Host | 32 hex digits. Its node at the hub is `host.<id>` |
| Source, job, session, machine | A UUID, printed as Rookery's commands print it |

## Nodes and facets {#nodes_and_facets}

| Node | Facets |
| --- | --- |
| `rookery` | The domain's facets, such as `rookery.hosts`, `rookery.profiles` and `rookery.plugins`. The platform's, such as `rookery.data` and `rookery.jobs`. And `rookery.console` |
| `rookery`, for plugins | `rookery.p.<plugin>` and `rookery.p.<plugin>.<service>` |
| `host.<id>` | `host.<id>`, of the interface `rookery.host@1` |
| | `host.<id>.svc.<plugin>-<name>`, a service on the host |
| | `host.<id>.f2.<plugin>.<feature>`, an applied feature, whose methods `rookery run` calls |
| | `host.<id>.prov.<plugin>.<type>`, a provisioner a nest offers |

The interfaces are in `rookery/interfaces/` of the repository, such as `rookery.host@1` and `rookery.provisioner@1`.

## Principals {#principals}

| Principal | Who |
| --- | --- |
| `user:<sub>@<issuer ID>` | A person or a service account, by the subject the identity provider gives, with the issuer ID after the `@` |
| `group:admin@<issuer ID>`, `group:ops@<issuer ID>`, `group:member@<issuer ID>` | The roles in Rookery's project at the provider |
| `node:rookery` | `rookery serve` |
| `node:host.<id>` | rookeryd on a host |
| `local:<account>` | A program on a host, at rookeryd's socket |

## Names on the edge {#names_on_the_edge}

| Name | Is |
| --- | --- |
| `hub.<domain>` | The hub, port 7443 |
| `id.<domain>` | The sign-in, port 443 |
