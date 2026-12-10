# Other protocols {#bridges}

Programs that speak HTTP, JSON-RPC, gRPC or Connect call Rookery through the hub's
bridges, which Sparrow's `bridges` section specifies, and API explorers read the hub's OpenAPI, OpenRPC and gRPC
reflection. Rookery serves no API of its own beside Sparrow.

<rule id="hosted_protocols" refs="system.server">
<must>list every protocol the hub hosts, HTTP, JSON-RPC, gRPC, gRPC-Web and Connect, in `host.protocols` of the hub document it commits when it takes the hub over ([ownership](#hub.ownership))</must>
<then>every facet a caller sees is callable over each protocol from the moment the server runs</then>
</rule>

<rule id="no_api_of_its_own" refs="system.server">
<must_not>serve an HTTP, JSON-RPC, gRPC or WebSocket endpoint of its own, beyond the embedded issuer's pages and endpoints and ACME's HTTP-01 challenges</must_not>
</rule>

<rule id="defaults_suffice" refs="system.server">
<must>leave each method to the bridges' default mapping, writing a binding in an interface's tree only where a caller of another protocol needs a route, a name or a status the defaults don't give</must>
</rule>

<rule id="byte_streams_stay" refs="system.client">
<must>make the calls that stream bytes, terminals, files, forwards and endpoints, over Sparrow or gRPC</must>
<rationale>the other bridges carry no byte streams</rationale>
</rule>
