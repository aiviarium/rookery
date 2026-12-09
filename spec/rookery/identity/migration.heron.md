# Moving off the Zitadel stack {#migration}

Earlier releases installed a stack of containers for signing in. A server installed that way
keeps signing people in through it after an upgrade, and an administrator moves its people
into the [embedded issuer](#identity.sign_in.embedded_issuer) from any client when they
choose. Nobody needs a shell on the server to keep it running or to move people off it.

<term id="zitadel_stack" aliases={["Zitadel stack"]}>
The containers that earlier releases installed for signing in: Zitadel, its login pages, its
Postgres database and the proxy in front of them.
</term>

## Before the move {#kept}

<rule id="stack_kept" refs="system.server">
<when>a server installed with the [Zitadel stack](#identity.migration.zitadel_stack) runs a release without it</when>
<must>keep trusting that Zitadel as an [external issuer](#identity.sign_in.external_issuer), and leave the stack running and serving as it did, the proxy's certificates included</must>
<then>an upgrade signs nobody out</then>
</rule>

<rule id="stack_unmanaged" refs="system.server">
<must_not>upgrade, restart, back up or remove the stack's containers while it keeps them</must_not>
</rule>

<rule id="stack_reported" refs="system.server">
<while>it keeps the stack</while>
<must>warn in `status` and in `rookery health` that the stack is no longer upgraded or backed up, naming the migration that ends it</must>
</rule>

## The move {#move}

<rule id="migrate_by_call" refs="system.server">
<must>migrate the stack's people into the embedded issuer as a job when an administrator calls `migrate_identity` on `rookery.server`, which needs `manage`</must>
<then>`rookery server migrate-identity` and any other client start it alike</then>
</rule>

<rule id="migrate_preflight" refs="system.server">
<must>refuse before it changes anything when Zitadel can't be reached or two of its accounts share a login, naming each problem and its fix</must>
</rule>

<rule id="migrate_accounts" refs="system.server">
<must>import every account of Rookery's project at Zitadel into the embedded issuer, with its subject, name, login, email address and the highest of its roles `admin`, `ops` and `member`</must>
</rule>

<rule id="migrate_switch" refs="system.server">
<must>then stop the stack, serve the embedded issuer at the name and port the stack's issuer had, and switch the hub's issuer entry to it under the same issuer ID</must>
<then>every principal, grant and record that names a person stays the same</then>
</rule>

<rule id="migrate_invites" refs="system.server">
<must>answer, in the job's result, an invite for each imported account that sets its first credential and lasts 7 days, and keep the invites in a file only root and Rookery's account may read</must>
<rationale>Zitadel gives out neither password hashes nor passkeys, so everyone sets a credential again</rationale>
</rule>

<rule id="migrate_rolls_back" refs="system.server">
<when>the server doesn't come up healthy with the embedded issuer</when>
<must>start the stack again, put the hub's issuer entry back, and fail the job with the reason `migration.rolled_back` and the cause</must>
<then>the imported people stay imported for another try</then>
</rule>

<rule id="migrate_fails" refs="system.server">
<when>the server can't put the stack back either</when>
<must>fail the job with the reason `migration.failed` and the cause</must>
</rule>

<rule id="migrate_keeps_stack" refs="system.server">
<must>keep the stopped stack's containers and data after a migration, and remove them only when an administrator calls `migrate_identity` again asking for that</must>
<then>a migration can be checked before what it replaced is gone</then>
</rule>
