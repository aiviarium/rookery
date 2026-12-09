# Break-glass {#break_glass}

| What fails                         | The way in                                                                          |
| ---------------------------------- | ----------------------------------------------------------------------------------- |
| The hub                            | The server's local socket, without a token, and the bootstrap credential            |
| The identity provider              | The local socket, and the bootstrap administrator, which needs no provider          |
| Rookery                            | Hosts keep running; terminals and files still go through the hub                    |
| A host's SSH, its link still up    | A root terminal through `rookery.host` `open_privileged`, which needs `manage`      |
| A host's link                      | Whatever SSH the host had before enrolment, which Rookery never closes, plus re-pointing its daemon at the edge (`late_host`) |
| A machine's link                   | Its engine, through `rookery.machines` `exec` from its nest                         |
| The control host's edge or relay   | SSH to the control host, which its firewall leaves open                             |
| SSH as well                        | The provider's console or rescue boot                                               |

<rule id="local_socket" refs="system.server">
<must>serve its local administration facet on a socket on the control host that only Rookery's and the operator's accounts reach, without the hub</must>
</rule>

<rule id="setup_is_local" refs="system.server">
<must>serve the calls that set a machine up on that machine's own socket, never through the hub</must>
</rule>
