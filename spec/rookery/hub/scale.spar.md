# Many facets {#scale}

One facet per applied feature per host makes ten thousand facets for a hundred hosts with a
hundred features each, nearly all copies of about a hundred definitions.

<rule id="byte_stream_credit" refs="system.server">
<must>raise the flow-control credit of its byte-stream calls above the transport's default, so a stream over a 10 ms round trip isn't capped near 6 MiB/s</must>
</rule>
