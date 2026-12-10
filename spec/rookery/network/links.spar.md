# Host links {#links}

Every host daemon, a machine's too, dials the hub's [edge](#network.edge) itself and serves
all its facets over that one link. Nothing dials a host, and no host talks to another.

| Attempt         | Transport                    | Where                                  |
| --------------- | ---------------------------- | -------------------------------------- |
| First           | QUIC, as WebTransport        | The hub port on the edge, over UDP     |
| When QUIC fails | WebSocket over TLS           | TCP port 443 on the edge, by hub name  |

<rule id="outbound_only" refs="system.host_daemon">
<must>serve every facet of the host over the one link it dials to the hub's edge, and open no inbound port for Rookery</must>
<then>a host behind NAT, or behind a firewall that allows only outbound connections, is a host like any other</then>
</rule>

<rule id="no_host_firewall" refs="system.server">
<must_not>write a host's firewall or ask for an inbound port on it</must_not>
</rule>

<rule id="quic_first" refs="system.host_daemon">
<must>dial the hub over QUIC first, and over WebSocket on TCP port 443 under the hub's name when QUIC has not connected within 5 seconds</must>
<rationale>a network that blocks UDP, or every port but 443, still lets the host link</rationale>
</rule>

<rule id="quic_again" refs="system.host_daemon">
<must>try QUIC first again on every new connection, so a host whose network lets UDP through again moves back to it</must>
</rule>

<rule id="addresses_in_order" refs="system.host_daemon">
<must>try its hub address, then each fallback address in the order it was given, with both transports for each, and keep that order when a fallback answers</must>
</rule>

<rule id="pinned_hub" refs="system.host_daemon">
<must>check the hub's certificate by the SHA-256 of its SubjectPublicKeyInfo, the pin it was enrolled with, in place of a certificate chain, on both transports and through a relay</must>
<then>a relay, a proxy or a certificate authority can't stand in for the hub</then>
</rule>

<rule id="pin_mismatch" refs="system.host_daemon">
<if>the hub's key doesn't match the pin</if>
<must>close the connection before it sends its credential, log the key it was shown, and try the next address</must>
</rule>

<rule id="hybrid_link" refs="system.host_daemon">
<must>offer the hybrid key exchange on its link, as [Sparrow's key exchange](#sparrow.security.key_exchange) asks, and log a link that settled on a classical group</must>
</rule>

<rule id="link_credential" refs="system.host_daemon">
<must>sign in on its link with the link credential it was enrolled with, never with a person's credential</must>
</rule>

<rule id="redial" refs={[system.host_daemon, survives_failures]}>
<must>dial again after a failed attempt or a lost link, from about half a second, doubling up to 30 seconds with jitter</must>
<then>its sessions, terminals and forwards keep running while the hub is away, and the host links again as soon as the hub is back</then>
</rule>

<rule id="link_status" refs="system.host_daemon">
<must>add to the answer of `rookery.host` `status` the hub address its link reached, whether the link runs over QUIC or WebSocket, and the key exchange group it settled on</must>
</rule>

<rule id="removal_ends_link" refs="system.server">
<must>take a removed host's node and link credential out of the hub's configuration with the host</must>
<then>the hub ends the host's link at once and refuses the credential from then on</then>
</rule>
