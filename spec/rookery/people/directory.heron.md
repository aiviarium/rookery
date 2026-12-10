# The directory {#directory}

Rookery serves the hub's [directory](#sparrow.directory) from its people records, as the facet
`rookery.directory`, so any client can show people by name and avatar.

<rule id="serves_directory" refs="system.server">
<must>serve the facet `rookery.directory`, implementing `sparrow.directory`, from its [people records](#people.people), answering only with the people the caller may see</must>
</rule>

<rule id="names_from_records" refs="system.server">
<must>take a person's name, handle and avatar from their record in Rookery, which they set themselves</must>
<rationale>the hub passes on only a caller's principal and groups</rationale>
</rule>
