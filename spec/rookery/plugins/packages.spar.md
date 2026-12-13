# Packages {#packages}

<rule id="package_selection" refs="system.server">
<must>take a feature configuration field of the plugin kinds' `Packages` type as a Sparrow struct of `add` and `remove` lists of package ids, annotated `rookery.ui.packages` with the field's sources, the plugin's defaults and its groups, and store in a profile only what it adds and removes, so that an empty value is the defaults and the selection is the defaults plus what it adds minus what it removes</must>
<then>a task reads the final selection as `rookery_<plugin>_<field>`, a list of each package's id, source and name</then>
</rule>

<rule id="package_ids" refs="system.server">
<must>name a package by `<source>:<name>` with a source of `apt`, `npm`, `pipx` or `recipe`, and take a recipe only from a plugin as `recipe:<plugin>/<name>`, its plugin's tasks file</must>
<then>an id that no catalogue entry has is valid when a host's search finds it</then>
</rule>

<rule id="package_catalogue" refs="system.server">
<must>ship a curated catalogue in `rookery/catalogue/catalogue.json`, embedded in the server, in the groups `office`, `graphics`, `documents-ocr`, `build`, `cli`, `fonts`, `python` and `node`, each entry with an id, a label, a description, a group and, when known, its approximate installed size; let a plugin add entries with a top-level `catalogue` in its definition, reviewed with the plugin; and let an entry a plugin adds with the same id replace the core's</must>
<then>recipe entries come only from plugins</then>
</rule>

<rule id="package_install" refs="system.host_daemon">
<must>install each applied feature's selection in the core role `rookery_packages`, after the feature's fixed `packages` and before its `tasks`: apt packages together first and then one at a time on failure, naming the packages that failed; npm with `npm install -g <name>@latest` and pipx with `pipx install <name>`, or `pipx upgrade` when it is already there, as the agent through mise's shims; and a recipe through its plugin's tasks file</must>
</rule>

<rule id="package_remove" refs="system.host_daemon">
<must>write what it installed to `/var/lib/rookery/packages/<plugin>.<feature>.json`, and remove a package that leaves the selection, is absent from both the host extras and every other applied feature's selection and is in that file, with `apt-get remove` without purge or autoremove, `npm uninstall -g` or `pipx uninstall`</must>
<then>Rookery never removes a package it did not install, and a recipe has no uninstall unless it gives a `remove` tasks file</then>
</rule>

<rule id="package_no_pins" refs="system.server">
<must>install a package at its latest version, and pin one only when its catalogue entry gives the pin and the reason in `pin` and `why`</must>
</rule>

<rule id="catalogue_methods" refs="system.server">
<must>offer each `Catalogue` method of `rookery.catalogue` as its declaration gives it: `list` at `use` answers the catalogue's entries filtered by text, group and sources, a page at a time with a cursor, 50 by default and 200 at most; `search` at `use` answers the catalogue's matches first, marked curated, then a host's packages whose ids are not already there, and marks a curated entry the host reported as installed</must>
<then>search picks the host a call names, or else the first connected host of type workstation, and answers the catalogue's matches with a note saying so when no host is online, or with the error's message when the host's call fails</then>
</rule>

<rule id="host_packages_methods" refs="system.host_daemon">
<must>publish `host.<id>.packages` implementing `rookery.packages` with `search` and `show` at `use`: search answers at most the limit it asks for, 20 by default and 50 at most, from apt through `apt-cache search --names-only` and one `apt-cache show` for the names, from npm through its registry's search, and from pipx through PyPI's JSON API by exact name; show looks up the ids it names; each package has its id, name, description, approximate installed size when apt knows one, and whether the host has it installed; and a source whose program is missing answers an empty list</must>
<then>refuse text longer than 100 characters or holding a control character as invalid argument, and run every program with an argument list and `--` before the text</then>
</rule>
