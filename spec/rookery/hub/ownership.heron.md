# Bootstrap and ownership {#ownership}

<rule id="bootstrap" refs="system.server">
<must>take over a new hub as its bootstrap administrator: commit a hub document that adds the slice `rookery` (scope `rookery.*` and `host.*`) and grants `node:rookery` `manage` on its facet `sparrow.hub.slice.rookery` and nothing on `sparrow.hub.admin`, then the slice's document registering the node `rookery`, confirm both over a new session, and from then on act as `node:rookery` on the slice only</must>
<then>the hub's own document stays the hub operator's; Rookery's commits never touch nodes or grants outside its scope</then>
</rule>

<rule id="only_writer" refs="system.server">
<must>compute its slice's whole document, nodes, links, policy and interfaces within its scope, from its own records, overwrite any commit to the slice made by someone else, and group its commits to about one a second</must>
<then>the one exception is a node that enrolment adds with a token Rookery minted, which [enrolment](#hosts.enrolment) takes into its records</then>
</rule>

<rule id="guests_and_programs" refs="system.server">
<must>grant in its slice `use` on the facets a guest calls (`rookery.users`, `rookery.directory`, `rookery.spaces` and `rookery.settings`) to each guest `peer:<hub>/user:<sub>` that a grant on a resource names and to its peer, `node:<hub>`, and `use` on the platform's facets to each program `key:<fingerprint>` that one names</must>
<then>a guest of a peer hub, or a hub that mounts this one with a key, gets in through grants on resources alone, made as for anyone else, and the slice drops their grants with the last of those</then>
</rule>

<rule id="confirmed_commits" refs="system.server">
<must>commit with a confirmation window of at least three times the longest a call may take, 30 seconds unless configured, and confirm over a new session only once its own session still reaches the slice's facet</must>
<then>a bad commit rolls back by itself</then>
</rule>

<rule id="break_glass_credential" refs="system.server">
<must>keep the bootstrap administrator's credential, readable only by Rookery's account on the control host, for break-glass</must>
</rule>
