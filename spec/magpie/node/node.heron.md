# The node and its slice {#node}

Magpie is the node `magpie` of a Sparrow hub. It doesn't own the hub's document: it manages a
[slice](#sparrow.hub_admin.slices) of it, the part a hub administrator hands to it, and writes
nothing else.

<term id="slice">
The slice `magpie` of the hub's document, confined to the scope `magpie.*`, whose controller is
Magpie: it holds the node `magpie`, the node's link credential as a slice secret, and the grants
on `magpie.*`.
</term>

<term id="controller_key" aliases={["controller key"]}>
The key Magpie signs in to the hub with to manage its [slice](#node.node.slice), generated at
install and kept in a file only Magpie's account reads.
</term>

<rule id="one_node" refs="system.server">
<must>open no Sparrow node but `magpie`, and name every facet it serves `magpie.<name>`, the name of the interface it implements</must>
<then>a facet's name tells a caller that Magpie serves it, and Magpie's facets never collide with another system's on the same hub</then>
</rule>

<rule id="slice_only" refs="system.server">
<must>write only its [slice](#node.node.slice), never the hub's own document, signed in with its [controller key](#node.node.controller_key): the node `magpie` with its link credential, and the grants of `use` on `magpie.*` to the groups its configuration names for members and of `manage` to those it names for administrators</must>
<then>Magpie shares a hub with any other system that manages a slice of its own or the hub's document</then>
</rule>

<rule id="commit_when_changed" refs="system.server">
<must>commit the slice's document only when it differs from the one the hub applies, confirm the commit once the node `magpie` has linked, and commit again when the slice's document changes under it</must>
</rule>

<rule id="no_slice_yet" refs="system.server">
<while>the hub has no slice `magpie`, or the controller key holds no `manage` on it</while>
<must>keep running, report the missing slice or grant in its status with the JSON a hub administrator adds to the hub's document, and try again every 30 seconds</must>
</rule>

<rule id="link_credential_kept" refs="system.server">
<must>keep the node's link credential across restarts, storing it among the slice's secrets only when the slice lacks it</must>
</rule>

<rule id="hub_unreachable" refs="system.server">
<while>the hub can't be reached</while>
<must>keep retrying with Sparrow's backoff and report since when the hub has been unreachable on the server's local socket</must>
</rule>

<rule id="identity_from_call" refs="system.server">
<must>take the caller's identity from the call's context, never from a parameter</must>
</rule>

<rule id="long_work_is_a_job" refs="system.server">
<must>answer a call that starts long work with a job id at once, and report the work's progress, log and result through `magpie.jobs.watch`</must>
</rule>

<rule id="names_nobody" refs="system.server">
<must_not>depend on, or name in its code, configuration, interfaces or tests, any other system that shares its hub or calls it</must_not>
<then>Magpie runs on a hub of its own or beside anything else, and its callers decide what they use it for</then>
</rule>
