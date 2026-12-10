# The edge {#edge}

People, hosts and machines all reach the hub and the identity provider on one edge address.
It is the server's public address unless the install is given another, such as a LAN,
WireGuard or Tailscale address, or a [relay](#network.relay) that carries the edge for a
server with no public address.

| Port                    | What it serves                                                          |
| ----------------------- | ----------------------------------------------------------------------- |
| The hub port, UDP       | The hub over QUIC, 7443 unless the install is given another             |
| The hub port, TCP       | The hub over WebSocket and the Web Profile                              |
| 443, TCP                | The identity provider, and the hub over WebSocket under the hub's name  |
| 80, TCP                 | Let's Encrypt's HTTP-01 challenges, on a public edge                    |

<rule id="edge_names" refs="system.command_line">
<must>name the edge `hub.<domain>` and `id.<domain>` for a given domain, or, without one, the edge address under `sslip.io`, which needs no DNS work</must>
</rule>

<rule id="edge_ports" refs="system.server">
<must>serve the hub on the edge on its hub port, over QUIC and over TCP, and serve its WebSocket endpoint on TCP port 443 under the hub's name too, beside the identity provider</must>
<rationale>a host on a network that lets only TCP port 443 out still reaches the hub</rationale>
</rule>

<rule id="edge_certificates" refs="system.server">
<must>serve Let's Encrypt certificates on a public edge, fetched over HTTP-01, and certificates of its own authority on any other edge</must>
</rule>

<rule id="stable_pin" refs="system.server">
<must>keep the hub's own key in every certificate the hub is served with, on every port, across renewals, upgrades, moves and restores</must>
<then>the pin every host was enrolled with never changes</then>
</rule>

<rule id="signed_in_edge" refs="system.hub">
<must>accept on the edge, and through a relay, only sessions and bridged calls that present a credential: a person's, a host's link credential or a key for enrolling</must>
</rule>

<rule id="no_anonymous_on_edge" refs="system.hub">
<must>accept anonymous sessions only on loopback, never on the edge or through a relay</must>
</rule>

<rule id="connect_link" refs="system.command_line">
<must>print, after an install and in the server's status, a `sparrow://connect` link with the hub's edge URL and `pin`, the hub certificate's public-key pin</must>
</rule>

<rule id="set_edge_address_call" refs="system.server">
<must>set the edge address when `rookery.server` is asked for `set_edge_address`, which needs `manage`, and start serving the edge as an install with `--edge-address` does</must>
<then>a server installed without an edge gains one from any client, without a server shell</then>
</rule>

## A private edge {#private}

A private server's edge is on a network that only its people and hosts are on. Rookery
ships no VPN of its own: the network is the operator's, such as a LAN, WireGuard or
Tailscale.

<rule id="private_edge" refs="system.command_line">
<must>take `--private` only with `--edge-address` naming an address that isn't globally routable, such as a private, a carrier-grade NAT or a unique local address</must>
</rule>

<rule id="private_refusals" refs="system.command_line">
<must>refuse `--relay` with `--private`, and an edge address that is globally routable, naming the refusal and the fix</must>
</rule>

<rule id="private_listeners" refs="system.server">
<while>it is installed with `--private`</while>
<must>listen on no address but loopback and the edge address, and certify the edge with its own authority</must>
<then>nothing of Rookery's answers on a public address</then>
</rule>
