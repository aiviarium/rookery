# Settings {#settings}

Values that namespaces declare and people set at layers, read through a chain of layers from the
weakest to the strongest. The backend keeps the declarations and the values set; the chain is
resolved the same way on every backend.

<term id="layer">
Where a value of a setting is set: the namespace's changed default, the installation (`global`),
a machine, a [space](#storage.access.space), a person (`user`), or a person in one space
(`member`).
</term>

<term id="chain">
The layers a read resolves through, from the weakest: the default, the deployment's values, the
installation, the machine, each space from the outermost to the one read in, the person, and the
person in that space, with the fixed values over all of them.
</term>

<term id="client_key" aliases={["client key", "client keys"]}>
A key `client.<app>.<name>`, at most 200 characters, under which a client keeps a value of its
own in the namespace `magpie`, such as how a person arranged an app.
</term>

<rule id="value_per_layer" refs="system.backend">
<must>keep at most one value per namespace, key, [layer](#storage.settings.layer) and subject of the layer, a value set again replacing the one before, and answer whether a reset took one away</must>
</rule>

<rule id="value_checked" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a value its declaration's type doesn't allow, a layer its declaration doesn't list, and a lock on a value at the person's or the member's layer</must>
</rule>

<rule id="resolve_chain" refs="system.backend">
<must>resolve a setting to the value of the strongest layer of its [chain](#storage.settings.chain) that has one, ending the chain at the first locked value, and report which layer it came from</must>
<then>a project can fix what its people would otherwise choose themselves</then>
</rule>

<rule id="config_layers" refs="system.server">
<must>keep the deployment's values and the fixed values in the server's configuration, out of the backend, and refuse to set them through the primitive</must>
</rule>

<rule id="secret_settings" refs="system.backend">
<must>keep the values of a setting of type `secret` [sealed](#storage.sealing.sealed_value), and leave them out of every read but the server's own</must>
</rule>

<rule id="client_values" refs="system.backend">
<must>keep the value under a [client key](#storage.settings.client_key) as JSON of at most 64 KiB, at the person's, the space's or the member's layer, and leave it out of the listing of declared settings</must>
</rule>

<rule id="forget_settings" refs="system.backend">
<must>remove a namespace's declarations when it is uninstalled, and its values with them when it is uninstalled with its data</must>
</rule>
