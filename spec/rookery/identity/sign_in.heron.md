# Signing in {#sign_in}

Rookery signs its people in itself by default: the server serves Sparrow's
[embedded sign-in](#sparrow.sign_in) as its issuer, so signing in needs no container, database
server or other program. Any other OpenID Connect provider, such as Zitadel, Keycloak or Okta,
can take its place.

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

<term id="external_issuer" aliases={["external issuer"]}>
An OpenID Connect provider that someone else runs, named at install with `--oidc-issuer`,
which the hub trusts instead of the [embedded issuer](#identity.sign_in.embedded_issuer).
</term>

## The embedded issuer {#embedded}

<rule id="embedded_by_default" refs="system.command_line">
<must>turn the embedded issuer on at install unless `--oidc-issuer` names an external one, and list it among the hub's trusted issuers with the client `rookery-client`</must>
</rule>

<rule id="served_by_server" refs="system.server">
<must>serve the embedded issuer from its own program, keeping its records in the server's own state on the SQLite backend and sealing its keys with the key that seals the state's other secrets</must>
<then>a server signs people in with no container, database server or program beside the server and the hub</then>
</rule>

<rule id="issuer_address" refs="system.server">
<must>serve the embedded issuer at the identity provider's name and port on the edge, with a certificate from Let's Encrypt on a public edge and from Rookery's own authority otherwise</must>
<then>the issuer keeps the name, and so the issuer ID, that a server installed earlier gave its identity provider</then>
</rule>

<rule id="issuer_client" refs="system.server">
<must>register one client, `rookery-client`, with any loopback redirect on `127.0.0.1` and, when the hub serves a web build, the hub's web address</must>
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
<while>the embedded issuer is on</while>
<must>offer administrators its accounts through `rookery.accounts`: list, invite with a one-time link, deactivate, reactivate, remove, reset a sign-in, change a role and end a pause of password sign-in</must>
</rule>

<rule id="own_credentials" refs="system.server">
<while>the embedded issuer is on</while>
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
<must>read a person's name, login and email address from the embedded issuer's account the first time Rookery sees them and whenever an administrator lists the accounts</must>
<rationale>the hub passes on only a caller's principal and groups</rationale>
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

## An external issuer {#external}

<rule id="external_issuer_flags" refs="system.command_line">
<must>trust the external issuer that `--oidc-issuer` names, with the client `--oidc-client` and the audience `--oidc-audience`, the client ID unless given, and leave the embedded issuer off</must>
</rule>

<rule id="external_groups" refs="system.hub">
<must>read a person's groups from the external issuer's `groups` claim</must>
</rule>

<rule id="external_accounts" refs="system.server">
<while>the issuer is an external one</while>
<must>answer `rookery.accounts` with `unavailable`, saying that accounts are managed at that issuer</must>
</rule>

<rule id="device_sign_in" refs="system.command_line">
<must>sign in with PKCE in a browser, or with the device grant when asked, at whichever issuer the hub trusts</must>
</rule>
