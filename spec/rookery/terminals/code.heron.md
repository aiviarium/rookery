# Files and code {#code}

<rule id="file_streams" refs="system.host_daemon">
<must>read and write files as byte streams, refusing a write whose expected revision no longer matches, so an editor detects a conflict instead of overwriting</must>
</rule>

<rule id="file_rename" refs="system.host_daemon">
<must>rename a file, a folder or a link with `Files.rename`, and as another account with `Files.renameAs` at `manage`, as one atomic step within a single writable root, refusing a new path that is taken and neither copying across roots or filesystems nor making missing folders</must>
<then>a client renames in one call, and a name that is taken is never overwritten</then>
</rule>

<rule id="language_servers" refs="system.host_daemon">
<must>run a language server next to the files it serves, as the agent account, and relay its standard input and output over a byte stream to the caller</must>
<then>an editor in any client gets completion and diagnostics from the host's own toolchain</then>
</rule>
