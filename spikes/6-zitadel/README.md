# Spike 6: Zitadel v4 on the mesh, and the hub's OIDC check

## Question

Can `rookery server install` set Zitadel v4 up through its API, the way `crow/deploy/setup.sh` does, with the issuer at a stable mesh name (`https://id.mesh.internal`) and TLS from a small CA of our own? And does Sparrow's `web.OIDCAuthenticator` accept what real Zitadel hands out: a person's access token after PKCE sign-in (JWT and opaque), Zitadel's role claims and a flat `groups` claim, and a service account's personal access token through introspection?

## How it was tested

```sh
cd spikes/6-zitadel
WORK=/some/scratch/dir ./run.sh        # about 18 s with the images pulled; removes everything it made
KEEP=1 WORK=... ./run.sh               # leave it running; ./run.sh down removes it
```

It needs Docker, Go and Chrome (`CHROME=` picks the binary). Everything it makes is named `rk6-*`. The module uses `replace github.com/aiviarium/sparrow/go => /phome/Projects/sparrow/go`, so it tests the working tree of Sparrow's `rookery-prereqs` branch.

What `run.sh` does:

1. `go run . ca`: a mesh services CA (ECDSA P-256, name-constrained to `mesh.internal`) and a leaf for `id.mesh.internal` (`ca.go`).
2. Postgres 17, Zitadel v4.20.1 (`start-from-init`), its login container and Caddy on the Docker network `rk6-net`. Caddy has the network alias `id.mesh.internal` and serves the leaf, as the lighthouse's DNS and the mesh TLS CA would on the mesh. Zitadel's external domain is `id.mesh.internal:443`, secure. The first instance makes only a bootstrap org, `Instance`, with the setup service account and its key.
3. `setup` (`setup.go`, against the management API, plus the v2 API for the org), run in a container on `rk6-net`, so `id.mesh.internal` resolves by name there and TLS is checked against the CA only. It runs twice; the second run must print `nothing changed`. It makes: the org `Rookery` with a human admin; the project `Rookery` (role assertion on) with roles `admin`, `ops`, `member`; the PKCE native app `rookery-cli` (no secret, loopback redirect, JWT access tokens); a second PKCE app `spike-opaque` with opaque tokens, for the test only; the API app `rookery-hub` with basic auth for introspection; the action `rookeryGroups` on the complement-token flow (triggers 4 and 5); registration off; test users alice (`ops`, `member`) and bob (`member`); the service account `rk-ci` (`ops`) with a PAT and a client secret. A second project `Elsewhere`, with its own `ops` role (granted to bob) and app, is there for the cross-project checks.
4. `check` (`check.go`, `login.go`), on the host, dialing `id.mesh.internal:443` at `127.0.0.1:48443` with the same CA. It signs alice and bob in through Zitadel's real login pages in headless Chrome (chromedp; the browser trusts the leaf by its SPKI pin), with the scopes Sparrow's desktop app asks for by default (`openid profile email offline_access`), catching the code on a loopback listener as the CLI would. Then it runs every token through `web.OIDCAuthenticator` and prints one line per case.

The raw claims and introspection answers are written to `$WORK/*.json`.

## Measured (2026-11-29, this machine, Zitadel v4.20.1)

| What | Result |
| --- | --- |
| Zitadel ready from an empty database | 4.9 s; login pages and proxy 5.7 s |
| Setup, first run | 2.3 s, 24 changes |
| Setup, second run | 0.1 s, nothing changed |
| One browser sign-in through the login pages | 1.7 to 2.3 s |
| Whole `run.sh` | 18 s |
| Hub check of a JWT access token, JWKS cached | 27 to 70 µs |
| Hub check by introspection (opaque, PAT) | 2.7 to 3.4 ms per call |

All 24 cases pass. The important ones:

| Token | Hub audience | Result |
| --- | --- | --- |
| alice's JWT access token | client ID or project ID | `user:<sub>`, `group:member group:ops` |
| alice's opaque access token | project ID or client ID, introspection | the same |
| `rk-ci`'s PAT | project ID, introspection | `user:<sub>`, `group:ops` |
| `rk-ci`'s PAT | client ID | refused: its `aud` is the project and the introspecting app only |
| `rk-ci`'s client credentials token (scope `urn:zitadel:iam:org:project:id:<project>:aud`) | project ID | accepted, `group:ops` |
| alice's ID token sent as a bearer token | client ID | refused (after the fix below) |
| bob through an app of project `Elsewhere`, asking for the Rookery project as audience | project ID | accepted, only `group:member` (after the fix below) |
| A token for another project | that project's ID | refused |
| A refreshed access token | | same login session as before (after the fix below) |
| The old opaque token after a refresh | | refused: Zitadel ends it at the refresh |

## What was wrong in Sparrow, and is fixed (`go/web/oidc.go`)

1. **Roles from another project.** Sparrow read `urn:zitadel:iam:org:project:roles`. Zitadel fills that claim with the roles in the project of the *client the token was issued to*. An app of another project can ask for the hub's project as audience, and then its users' roles there became groups at the hub: bob got `group:ops` from project `Elsewhere`. Now the authenticator reads `urn:zitadel:iam:org:project:<id>:roles` for `ZitadelProjectID`, which defaults to `Audience`. Only when no project is known (the audience is the client ID, so the token was issued to that client) does it read the generic claim.
2. **ID tokens were accepted as access tokens.** Zitadel signs both with the same key, gives both `typ: JWT` and the same `aud`. A JWT carrying `nonce`, `at_hash` or `c_hash` (claims only ID tokens have) is now refused.
3. **The login session changed at every refresh.** With no `sid` claim the session was the token's `jti`, which is new for each token, so `AuthRefresh` after the client renewed its token was refused and the session ended when the first token did (12 hours). Zitadel's token IDs are `V2_<session>-at_<token>`, and the session part stays across refreshes, for JWT and opaque tokens alike. The session is now `sid`, else that part, else `jti`.

Tests in `go/web/oidc_test.go` (`TestOIDCZitadelRolesOfTheAudienceProject`, `TestOIDCRefusesIDTokens`, `TestOIDCLoginSessionSurvivesRefresh`). `go test -race ./web ./cmd/sparrow-hub` passes.

## Other facts found

- **The hub's audience must be the project ID.** User tokens carry the project ID and every app ID of the project in `aud`; PATs and client credentials tokens carry only the project (and, for a PAT, the introspecting API app). `sparrow-hub`'s `web.oidc.audience` takes it, and the Zitadel roles then follow by default.
- **The action has to filter by project.** `ctx.v1.user.grants` holds grants of every project. Crow's action copies all of them into `groups`, which has the same cross-project leak as point 1. This spike's action keeps only grants whose `projectId` is Rookery's.
- **Service accounts' grants do reach the action** in v4.20.1 (a PAT's `groups` was `["ops"]` with the metadata set to something else). Crow's metadata fallback is not needed.
- With project role assertion on, the roles come with Sparrow's default scopes; no role scope is needed.
- Introspection with `client_secret_basic` works for an API app. Zitadel's other choice for API apps, a private key JWT, is not supported by Sparrow's introspection.
- Introspection is 3 ms per call and Sparrow does not cache it. That is fine for `/sparrow/connect`, once per connection and refresh.
- The SELinux policy on this machine refuses Docker bind mounts of these directories, so `run.sh` copies files in with `docker cp`.

## Verdict

**Confirmed**, with three fixes to Sparrow (above). Zitadel v4 runs at a stable mesh name with our own CA, the whole setup is a few idempotent API calls from Go (2.3 s, then 0.1 s), and the hub accepts people's JWT and opaque tokens and service accounts' PATs and client credentials tokens.

For the plan: in section 7, the hub's static file gets the project ID as `audience` (not only the client ID), and the action writes only the Rookery project's roles. Section 14's "role claims checked against a real Zitadel" needed the fixes, not only a test. Not tested here: the Sparrow desktop app's own PKCE code against this Zitadel (its scopes and loopback redirect are the ones used here), and the issuer reached over real Nebula (spikes 2 and 4).
