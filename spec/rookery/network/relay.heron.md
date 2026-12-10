# Relays {#relay}

A relay lets a server with no public address, behind NAT, keep a public edge. The server
dials out to the relay and keeps that link up, and the relay forwards every client
connection to the edge's ports over it. The relay only carries bytes: TLS and QUIC run end
to end between each client and the server.

<term id="relay">
A small program on a machine with a public address, run as `rookery relay serve`, that
forwards the edge's ports to the one server paired with it.
</term>

<term id="relay_link" aliases={["relay link"]}>
What a new relay prints for its server to pair with: the relay's address and link port, the
SHA-256 pin of the relay's key and a one-time pairing token.
</term>

| Relay port              | What it forwards                                       |
| ----------------------- | ------------------------------------------------------ |
| 80 and 443, TCP         | Every connection, to the same port on the edge         |
| The hub port, TCP       | Every connection, to the hub port on the edge          |
| The hub port, UDP       | Every datagram, by the client's address and port       |
| The link port, UDP, TCP | The server's link to the relay, 7445 unless given      |

## Setting a relay up {#setup}

<rule id="relay_install" refs="system.command_line">
<must>install a relay with `rookery relay install`, on the machine it runs on or over SSH by copying itself there and running the local install, as a service that starts at boot, and print its [relay link](#network.relay.relay_link) once</must>
</rule>

<rule id="relay_address" refs="system.command_line">
<must>take as the relay's address the one `--address` gives, also one that isn't globally routable, else the globally routable address of its machine's default route or of the SSH target, and refuse to guess a private one</must>
<then>a relay on a private network carries the edge for a server that network has no route to, certified by the server's own authority like any edge that isn't public</then>
</rule>

<rule id="relay_firewall" refs="system.command_line">
<must>install, with the relay, a firewall on the relay's machine that admits only SSH, 80 and 443, the hub's port and the link's port, loopback, ICMP, established connections and DHCP, keep it across upgrades and reinstalls, and drop everything else</must>
</rule>

<rule id="relay_key" refs="system.relay">
<must>make the relay's key on the relay's machine, keep it readable only by the relay's account, and keep it across restarts and upgrades</must>
<then>the relay's pin never changes</then>
</rule>

<rule id="pairing_token" refs="system.relay">
<must>make a pairing token that works once and for a day, and print a new relay link with a fresh token when `rookery relay token` runs on the relay's machine</must>
</rule>

<rule id="relay_link_secret" refs="system.command_line">
<must>read the relay link for `--relay` from standard input or a prompt without echo, never from an argument, as it holds the pairing token</must>
</rule>

<rule id="pairing" refs="system.command_line">
<when>the install is given `--relay`</when>
<must>dial the relay, check its pin, redeem the pairing token for a lasting credential, and keep the relay's address, pin and credential in the server's private files</must>
</rule>

<rule id="relay_names" refs="system.command_line">
<must>make the relay's public address the edge address with `--relay`, naming the edge after it as for any edge address</must>
<then>DNS for the edge's names gives the relay's address, and Let's Encrypt reaches the server through the relay</then>
</rule>

<rule id="one_server" refs="system.relay">
<must>accept a link only with the credential of the server it was paired with last, so a new pairing replaces the server before it</must>
<then>a server rebuilt elsewhere pairs again with a fresh token, and a server restored from a backup keeps its relay</then>
</rule>

## Carrying the edge {#carrying}

<rule id="server_dials_relay" refs="system.server">
<must>dial its relay's link port over QUIC, or over TLS on TCP when QUIC fails, check the relay's pin and present its credential</must>
</rule>

<rule id="relay_redial" refs={[system.server, survives_failures]}>
<must>keep the link to its relay up, dialing again after a failed attempt or a lost link, from about half a second, doubling up to 30 seconds with jitter</must>
</rule>

<rule id="relay_hybrid" refs="system.server">
<must>offer the hybrid key exchange of [Sparrow's key exchange](#sparrow.security.key_exchange) on the link to its relay, as on every other TLS and QUIC connection it makes</must>
</rule>

<rule id="relay_forwards" refs="system.relay">
<must>forward over its link, unchanged, every connection and every datagram that reaches one of the relay ports, and send the server's answers back the same way</must>
</rule>

<rule id="relay_no_tls" refs="system.relay">
<must_not>terminate, decrypt or read the TLS and QUIC it forwards, or hold any key or certificate of the edge</must_not>
<then>a host's pin and a person's certificate checks hold end to end through the relay</then>
</rule>

<rule id="client_address" refs="system.relay">
<must>send each forwarded connection's and datagram's client address and port with it</must>
</rule>

<rule id="relayed_source" refs="system.server">
<must>use the client address its relay sent as the source of a forwarded connection, in its logs and its rate limits</must>
</rule>

<rule id="relay_without_server" refs="system.relay">
<while>its server's link is down</while>
<must>refuse new connections on the relay ports at once and drop their datagrams</must>
<then>clients fail fast and retry, instead of waiting on a connection nothing answers</then>
</rule>

<rule id="relayed_proxy_header" refs="system.server">
<must>start every forwarded TCP connection, to the hub port and to ports 80 and 443, with a PROXY protocol version 2 header naming the client address and port its relay sent, on loopback listeners that take PROXY protocol headers and are not exposed beyond the machine</must>
<then>the hub and the sign-in log and rate-limit a relayed client by its own address</then>
</rule>

<rule id="relayed_web_source" refs="system.server">
<must>take a PROXY protocol header on its listeners for ports 80 and 443 only from a loopback source, and close a connection from any other source that starts with one</must>
<then>nobody outside the machine can claim another client address</then>
</rule>

<rule id="relayed_web_to_hub" refs="system.server">
<must>start a connection that port 443 hands on to the hub's loopback listener with a PROXY protocol version 2 header naming the client</must>
<then>a request relayed to port 443 reaches the hub with the client's address</then>
</rule>

<rule id="relayed_datagrams" refs="system.server">
<must>log the client address and port of a forwarded datagram beside the local address of the socket it forwards that client's datagrams from, when it opens that socket</must>
<then>a relayed WebTransport session, which the hub sees from that local address, can be traced to its client</then>
</rule>

<rule id="relayed_like_edge" refs="system.server">
<must>treat a connection that came through its relay as one that reached the edge directly: the same names, certificates, listeners and sign-in rules</must>
</rule>

<rule id="no_inbound_with_relay" refs="system.command_line">
<must>install a server that has a relay with no inbound port open but SSH, and no public listener</must>
</rule>

<rule id="link_through_firewall" refs="system.command_line">
<must>let in, through the server's firewall, the packets that come from its relay's address and link port</must>
<then>a firewall loaded after the link came up, which connection tracking may not have seen start, drops none of its packets</then>
</rule>

## Keeping a relay current {#current}

<rule id="relay_status" refs="system.server">
<must>answer in `rookery.server` `status` the relay's address, whether the link to it is up and since when, the transport it runs over, the relay's version and the last error, and show a relay whose link is down in `rookery health`</must>
</rule>

<rule id="relay_offered_build" refs="system.server">
<must>offer its relay its own build for the relay's system over the link, with its SHA-256 and size, whenever the relay runs another build</must>
</rule>

<rule id="relay_self_update" refs="system.relay">
<when>its server offers another build</when>
<must>fetch it over the link, check its size, its SHA-256 and that it runs, replace its own program with it and restart</must>
<then>a relay follows the server's version without anyone logging in to it</then>
</rule>
