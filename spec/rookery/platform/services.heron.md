# Services {#services}

Rookery's own shared services, each one facet of the node `rookery` with an interface of its own.
Rookery's features, its plugins and its clients use them for Rookery's own resources: hosts,
services, machines and jobs.

| Facet                 | Offers                                                                                                  |
| --------------------- | ------------------------------------------------------------------------------------------------------- |
| `rookery.access`      | Grants on Rookery's resources ([grants](#platform.access))                                              |
| `rookery.jobs`        | Rookery's jobs and their logs, followed with `watch`                                                    |
| `rookery.secrets`     | Sealed values ([storage and secrets](#platform.secrets))                                                |
| `rookery.audit`       | The audit log of changes that need one                                                                  |
