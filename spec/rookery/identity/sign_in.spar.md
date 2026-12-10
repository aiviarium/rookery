# Signing in {#sign_in}

Rookery signs its people in itself: the server serves Sparrow's
[embedded sign-in](#sparrow.sign_in) as its issuer, so signing in needs no container, identity
server or other program. A [single-machine install](#topology.shape.single_machine) signs nobody
in: its person is the local hub's administrator.

| Who                         | Principal                         | Authenticated by                                                |
| --------------------------- | --------------------------------- | --------------------------------------------------------------- |
| A person                    | `user:<sub>@<issuer ID>`          | An OIDC access token at the hub                                 |
| A program acting for itself | `key:<fingerprint>`               | Its key, through the hub's key sign-in                          |
| Rookery                     | `node:rookery`                    | A link credential made at install                               |
| A host                      | `node:host.<id>`                  | A link credential made at enrolment, with the hub's URL and pin |
| The agent on a host         | none at the hub                   | Its account's credentials on the host daemon's local socket     |

<term id="embedded_issuer" aliases={["embedded issuer"]}>
The issuer the server serves itself: Sparrow's embedded sign-in, with Rookery as its
[embedder](#sparrow.parts.embedder).
</term>

## The embedded issuer {#embedded}

<rule id="one_issuer" refs="system.command_line">
<must>turn the embedded issuer on at every [server install](#topology.shape.server_install) and list it as the hub's one trusted issuer, with the client `rookery-client`, and take no option that names another issuer</must>
<rationale>no install needs another provider; a second path through sign-in is code without a user</rationale>
</rule>

<rule id="served_by_server" refs="system.server">
<must>serve the embedded issuer from its own process, keeping its records in the [backend](#system.backend) through the sign-in's store for it, Postgres or SQLite, and sealing its keys with the key that seals the server's other secrets</must>
<then>a server signs people in with no container, database server or program beside the server and the hub</then>
</rule>

<rule id="issuer_address" refs="system.server">
<must>serve the embedded issuer at the identity provider's name and port on the edge, with a certificate from Let's Encrypt on a public edge and from Rookery's own authority otherwise</must>
</rule>

<rule id="issuer_client" refs="system.server">
<must>register one client, `rookery-client`, with any loopback redirect on `127.0.0.1` and, on a server with an edge, the hub's public address with the path `/`</must>
<then>a person signs in to the [hub's shell](#sparrow.reference_server.shell_sign_in) in a browser with the embedded issuer, as the command line does</then>
</rule>

<rule id="issuer_roles" refs="system.server">
<must>declare the roles `admin`, whose groups are `admin` and `member`, `ops`, whose groups are `ops` and `member`, and `member`, whose group is `member`, with `admin` administering accounts and `member` given by invites</must>
<then>the grants Rookery writes for the groups `admin`, `ops` and `member` apply to the embedded issuer's people as they did to the provider's roles before</then>
</rule>

<rule id="passwords_on" refs="system.server">
<must>allow passwords beside passkeys unless the operator turns them off</must>
<rationale>a server reached by an IP address can't use passkeys</rationale>
</rule>

<rule id="first_admin" refs="system.command_line">
<must>print, at the end of an install with the embedded issuer, the invite for the first administrator that the issuer made, and keep it in a file only root and Rookery's account may read until it is redeemed</must>
</rule>

<rule id="first_admin_again" refs="system.server">
<must>make another first administrator's invite with `rookery.accounts` `first_admin`, answered only on the local administration socket and only while no administrator is active, ending the invite made before it</must>
<then>an operator who lost the invite gets in through break-glass, without a password ever being generated</then>
</rule>

<rule id="no_minted_tokens" refs="system.server">
<must_not>issue a token for a person outside the embedded issuer's standard flows</must_not>
<then>a program that acts for itself signs in with a key, never with a token made for it</then>
</rule>

## Accounts {#accounts}

<rule id="directory" refs="system.server">
<while>it runs as a [server install](#topology.shape.server_install)</while>
<must>offer administrators its accounts through `rookery.accounts`: list, invite with a one-time link, deactivate, reactivate, remove, reset a sign-in, change a role and end a pause of password sign-in</must>
</rule>

<rule id="own_credentials" refs="system.server">
<while>it runs as a [server install](#topology.shape.server_install)</while>
<must>let every signed-in person list their own credentials, remove one and get a link that adds one, through `rookery.accounts`</must>
</rule>

<rule id="no_mail" refs="system.server">
<must>refuse with `invalid_argument` an invite or a reset that asks to be mailed, saying that the link in the answer is to be passed on</must>
</rule>

<rule id="last_admin" refs="system.server">
<must>refuse with `failed_precondition` a change the issuer refuses because it would leave no active administrator</must>
</rule>

<rule id="audit_sign_in" refs="system.server">
<must>record in its audit every security event the embedded issuer reports</must>
</rule>

<rule id="profile_from_issuer" refs="system.server">
<must>make a person's [record](#people.people), with the account's subject as its id and the account's name, login and email address, in the same transaction as each account the issuer makes, and leave later changes of the record to the person</must>
<rationale>the hub passes on only a caller's principal and groups</rationale>
</rule>

<rule id="remove_keeps_record" refs="system.server">
<must>disable a removed account's record, which stays so that history keeps its name</must>
</rule>

<rule id="rookery_accounts_accounts_methods" refs="system.server">
<must>offer `deactivate` of `rookery.accounts` as its declaration gives it: at `manage`, it stops an account from signing in</must>
</rule>

<rule id="rookery_accounts_accounts_methods_invite" refs="system.server">
<must>offer `invite` of `rookery.accounts` as its declaration gives it: at `manage`, it adds a person at the embedded issuer</must>
</rule>

<rule id="rookery_accounts_accounts_methods_list" refs="system.server">
<must>offer `list` of `rookery.accounts` as its declaration gives it: at `manage`, it answers the issuer's accounts, those who never signed in too</must>
</rule>

<rule id="rookery_accounts_accounts_methods_reactivate" refs="system.server">
<must>offer `reactivate` of `rookery.accounts` as its declaration gives it: at `manage`, it lets a deactivated account sign in again</must>
</rule>

<rule id="rookery_accounts_accounts_methods_remove" refs="system.server">
<must>offer `remove` of `rookery.accounts` as its declaration gives it: at `manage`, it removes an account at the issuer</must>
</rule>

<rule id="rookery_accounts_accounts_methods_reset" refs="system.server">
<must>offer `reset` of `rookery.accounts` as its declaration gives it: at `manage`, it resets an account's sign-in and answers the link that sets a new credential</must>
</rule>

## The command line {#command_line}

<rule id="device_sign_in" refs="system.command_line">
<must>sign in with PKCE in a browser, or with the device grant when asked, at the embedded issuer</must>
</rule>
