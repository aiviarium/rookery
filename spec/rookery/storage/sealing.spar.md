# Sealing {#sealing}

Values that must never be readable from the database alone, such as secret settings. The server seals them before the backend sees them, so a backend
keeps only sealed bytes and never the key.

<term id="sealed_value" aliases={["sealed value", "sealed"]}>
A value encrypted with AES-256-GCM under the server's key, naming the key by a short id, and
bound to the record it belongs to, such as a setting's namespace, key and layer, as associated
data.
</term>

<rule id="key_outside" refs="system.server">
<must>keep the sealing key in a file outside the backend, readable only by the server's account</must>
<then>a copy of the database alone opens no secret</then>
</rule>

<rule id="bound_to_record" refs="system.server">
<must>bind each [sealed value](#storage.sealing.sealed_value) to its record, so that a value copied to another record doesn't open</must>
</rule>

<rule id="key_named" refs="system.server">
<must>name the key in each sealed value, so that values sealed under an older key are told from the new ones after a change of key</must>
</rule>

<rule id="sealed_opaque" refs="system.backend">
<must>keep a sealed value as the bytes it was given, and return it only to the server</must>
</rule>
