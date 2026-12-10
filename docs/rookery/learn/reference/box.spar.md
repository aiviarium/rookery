# box {#box}

`box` is the host's own end of Rookery. It is the `rookery` program under another name, `/usr/local/bin/box`, a link that `rookery host join` makes. It talks to rookeryd over the Unix socket `/run/rookeryd/rookeryd.sock`, never to the hub, so it works on the host without signing in.

```text
box status                          who the host is and how it is doing
box exec -- COMMAND...              run a command to its end, within a minute
```

`rookery box …` does the same. `ROOKERY_SOCKET` points it at another socket.

## Who may use it {#who_may_use_it}

rookeryd knows the caller from the socket's peer credentials. Only three accounts get in:

| Account | Level |
| --- | --- |
| root | `manage`: everything, and commands as any account |
| The agent account | `use`: commands as the agent |
| The operator account | `use` |

Anyone else is refused.
