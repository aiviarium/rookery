# Its own sign-in {#accounts}

Magpie can run the issuer its people sign in through: Sparrow's
[embedded sign-in](#sparrow.sign_in), with passkeys, passwords as a fallback and invite links,
which Magpie serves and configures. The hub trusts it as it trusts any issuer. It is on by
default when Magpie installs its own hub, and off when Magpie joins one. Its administration is
the interface `magpie.accounts`.

What the issuer does as an OpenID Connect provider, how it keeps keys and secrets, and how it
protects its endpoints are the embedded sign-in's rules. This page states what Magpie chooses
and adds as the [embedder](#sparrow.parts.embedder).

<term id="issuer">
Magpie's own OpenID Connect provider, at an HTTPS URL of its own, which the hub lists among
its trusted issuers.
</term>

<term id="account">
A person who signs in through the [issuer](#node.accounts.issuer), an
[account](#sparrow.sign_in.accounts.account) of the embedded sign-in with the role `admin` or
`member`. An account is the person's [record](#people.people) too.
</term>

## The issuer {#issuer_rules}

<rule id="embedded_issuer" refs="system.issuer">
<must>serve Sparrow's embedded sign-in as Magpie's issuer, with nothing the hub has to know about beyond an issuer entry</must>
<rationale>the hub checks Magpie's tokens as it checks any issuer's</rationale>
</rule>

<rule id="one_client" refs="system.issuer">
<must>register one client, `magpie-client`, with any loopback redirect `http://127.0.0.1:<port>/callback` and the redirects the operator lists</must>
</rule>

<rule id="roles" refs="system.issuer">
<must>declare the roles `admin`, whose groups are `admin` and `member`, and `member`, whose group is `member`, with `admin` administering accounts and `member` given by invites</must>
<then>the hub's groups `group:admin@<issuer id>` and `group:member@<issuer id>` are the ones Magpie's slice grants by default</then>
</rule>

<rule id="issuer_storage" refs="system.issuer">
<must>keep the issuer's records in Magpie's own [backend](#system.backend), Postgres or SQLite, and seal its keys with Magpie's sealing key</must>
<then>a backup of Magpie holds its accounts, and restoring one brings them back</then>
</rule>

<rule id="account_is_record" refs="system.server">
<must>make a person's record, with the account's id as the record's, in the same transaction as each account the issuer makes</must>
</rule>

<rule id="passwords_by_default" refs="system.issuer">
<must>allow passwords unless the operator turns them off</must>
</rule>

<rule id="tls" refs="system.issuer">
<must>serve with the operator's certificate when given, and otherwise with the issuer's own certificate authority, whose certificate the install hands the hub as the issuer's `caFile`</must>
</rule>

<rule id="first_admin" refs="system.command_line">
<when>Magpie installs its own hub with its own sign-in</when>
<must>ask the issuer for the first administrator's invite, print it, and keep it in a file only root and Magpie's account may read</must>
</rule>

<rule id="first_admin_again" refs="system.command_line">
<must>ask the issuer for another first administrator's invite when an operator asks on the server itself, while no administrator is active</must>
</rule>

## Administration {#administration}

<rule id="accounts_interface" refs="system.server">
<while>its own sign-in is on</while>
<must>serve `magpie.accounts` to administrators: list and look up accounts, invite, reset a sign-in, change a role, deactivate, unlock and remove; and to every person, their own credentials, removing one, and a link to add one</must>
</rule>

<rule id="last_admin" refs="system.server">
<must>refuse with `failed_precondition` a change the issuer refuses because it would leave no active administrator</must>
</rule>

<rule id="remove_keeps_record" refs="system.server">
<must>disable a removed account's record, which stays so history keeps its name</must>
</rule>

<rule id="audit" refs="system.server">
<must>record in the audit every security event the issuer reports</must>
</rule>

<rule id="magpie_accounts_accounts_methods" refs="system.server">
<must>offer each `Accounts` method of `magpie.accounts` as its declaration gives it: `get` at `manage` answers one account; `invite` at `manage` makes an account, inactive until the link it answers is used; `list` at `manage` answers the accounts, oldest first; `remove` at `manage` removes an account with its ways to sign in and its sessions; `reset_sign_in` at `manage` ends an account's sessions and refresh tokens and answers a link, lasting 24 hours, that replaces its ways to sign in; `set_active` at `manage` lets an account sign in, or stops it and ends its sessions and refresh tokens; `set_role` at `manage` changes an account's role; `unlock` at `manage` ends a pause of password sign-in after failed attempts</must>
</rule>

<rule id="magpie_accounts_me_methods" refs="system.server">
<must>offer each `Me` method of `magpie.accounts` as its declaration gives it: `add_credential_link` at `use` answers a link that adds a passkey or password to the caller's account; `credentials` at `use` answers the caller's ways to sign in; `remove_credential` at `use` removes one of the caller's ways to sign in</must>
</rule>
