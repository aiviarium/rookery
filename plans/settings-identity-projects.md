# Scoped settings, identity and projects

This plan lays the groundwork that every Rookery service will build on: who the person is, what they are called and how to mention them, and settings that come from layered scopes. Each layer is a place you can edit: the server, a project, yourself, yourself in a project, or a machine. Projects are the first thing to use those scopes, and nested projects inherit from their parents.

It starts from what exists and changes only what needs to change. The Rust system before it (Crow) and Nocturne's design worked out most of the model. Where this plan departs from them, it says so.

## 1. Where things stand

**Settings** (`platform/settings`, `interfaces/settings.go`, `platform/facets/settings.go`)

- The scopes are `default`, `global`, `space` and `user`. A value resolves as user, then space, then global, then a changed default, then the declared default, and the most specific one set wins. This is the same order as Crow.
- Plugins declare their settings with one struct per plugin and limit where each can be set with `rookery.settings.scopes`. Secret values are sealed.
- Who may write:
  - global: admins
  - space: `manage` on the space
  - user: only the caller's own values
  - default: the namespace owner
- Gaps:
  - Resolution has room for exactly one space and one principal. `setting_values` hard-codes `space_id` and `principal` in its CHECKs and its unique index, so there is no chain of parents, no user-in-space layer and no machine layer.
  - There are no locked (fixed) values and no deployment defaults.
  - The API returns `from`, but not the values set at each layer or which scopes the caller may edit.
  - The console only reads and writes `global`.
  - User-scope writes are not audited. That's fine, but a change is never announced, so open clients don't see it.
- Per-host configuration is a separate mechanism, revisioned Profiles in `interfaces/profiles.go`.

**Identity** (`rookery.users`, `interfaces/users.go`, `platform/facets/directory.go`)

- What exists:
  - A person is `user:<oidc sub>` with a name, a login and an email, filled from Zitadel the first time Rookery sees them.
  - The `User.avatar` field is declared but never stored.
  - There is no handle.
  - `Users.search` is a substring match with no ranking.
  - Mentions in documents are `user://<id>` links, but no `user` entity scheme is registered, so they don't resolve or show up in search.
- Gaps:
  - **Two notions of admin:** Zitadel's `group:admin` role, which the hub uses for its grants, and Rookery's own `admins` database group, which `IsAdmin` checks. They can disagree.
  - **Sparrow's Welcome carries no principal and no profile.** The client only knows who you are from the desktop config, which defaults to `user:local`.
  - **Federation:** through a user link the remote hub sees the real `user:<sub>`. Through a peer link it sees `peer:<hub>/user:<sub>`, which is a different principal with its own grants.

**Projects**

- Spaces are the only grouping. Each has a kind contributed by plugins, an owner, grants on `space://<id>`, and one personal space per person.
- Spaces are flat: there are no parents.
- `api.Access` already inherits grants along `rookery.parents`, so nested spaces get access inheritance for free.

## 2. Model

### 2.1 Scopes and the resolution chain

A **scope** is a kind of layer. A **subject** is the concrete layer, such as which space or which machine. A value is stored as `(namespace, key, scope, subject)`.

| Scope        | Subject                   | Shown as                    | Who may set it                           |
| ------------ | ------------------------- | --------------------------- | ---------------------------------------- |
| `default`    | –                         | Default                     | Declared by the plugin; namespace owner may change |
| `deployment` | –                         | Set by the server's config  | Server config file / environment, read-only in the app |
| `global`     | –                         | Server                      | Admins                                   |
| `host`       | `host:<id>`               | This machine                | Admins, or `manage` on the host           |
| `space`      | `space:<uuid>`            | This project / team         | `manage` on the space                    |
| `user`       | `user:<sub>`              | You                         | That person                              |
| `member`     | `user:<sub>@space:<uuid>` | You in this project         | That person, if they can view the space   |

A read happens **at a location**: who is asking, which space they are in (if any) and which machine (if any). The resolver builds the chain from that location. Each entry overrides the ones before it, from lowest to highest:

```
default → deployment → global → host → space(root) → … → space(parent) → space → user → member
```

- **Nested spaces:** a space has an optional parent, so an organisation or team space can hold projects, and a project can hold sub-projects. The chain walks from the root down to the current space, so a project inherits from its team.
- **Locks:** any layer up to and including `space` can lock its value. A locked value stops the chain there, and nothing after it applies. This is how a team enforces its formatting rules over a person's preference, and how an admin fixes a value for the whole server. Crow only had a server-wide lock (`[settings]`). Allowing a lock at space level is what IntelliJ and VS Code workspace settings give you without a separate "policy" mechanism. When several layers are locked, the outermost lock wins, so a server lock beats a project lock.
- **Precedence: personal wins unless locked.** This keeps Crow's order (user above space) and adds the `member` layer for "my settings in this project". VS Code puts the workspace above the user. Here the project gets the same effect with a lock, without taking away personal preferences such as theme or font.
- **Limiting scopes per setting:** a declaration lists the scopes the setting may be set at. Machine-only settings declare `host`; a theme declares `user` and `member`; a project's cycle length declares `space`. Layers that aren't allowed are skipped.
- **Structured values** are replaced as a whole by default. A declaration can choose `merge: "object"` or `merge: "list"` to layer them per entry instead (Crow's `crow.chrome` merged this way). Entries stay lockable.
- **Shared settings** mean settings that apply to everyone in a space or team, as opposed to `user`/`member`, which are only yours. There is no separate "shared" scope. A space at any level of the tree is the shared place. If shared presets are needed later (one set of values applied to several spaces), they fit in as a `group:<name>` layer between `global` and the space chain, without changing anything else.

### 2.2 Storage

`rookery.setting_values` becomes:

```
namespace, key, scope, subject text not null default '', value jsonb, sealed bytea,
locked bool not null default false, updated_by, updated_at
unique (namespace, key, scope, subject)
```

- `subject` is `''` for `default`/`global` and a URI-like string otherwise.
- Resolving is one query, `scope_subject IN (...chain...)`, ordered by the chain position the resolver passes in (`array_position`). Locks are applied in Go over at most a dozen rows.
- Rookery's rules say no migration, so the old columns are dropped and the table recreated.
- Deployment values come from `[settings.defaults]` and fixed values from `[settings.fixed]` in the server config. They are loaded into memory at start and never written to the table.

### 2.3 API (`rookery.settings@2`)

```
Location   { space?: uuid, host?: string, user?: principal }   // user only for admins / plugins
Layer      { scope, space?, host? }                           // where a write goes

Entry      { namespace, key, declaration,
             value, source: Layer | "deployment" | "fixed" | "default",
             layers: [{ layer, value?, locked }],             // every layer in the chain, set or not
             editable: [Layer] }                              // where this caller may write it

Settings.view(namespace?, at: Location) -> [Entry]            // the settings page
Settings.get(namespace, key, at: Location) -> Entry
Settings.set(namespace, key, layer: Layer, value, locked?)
Settings.reset(namespace, key, layer: Layer)
event settings.changed { namespace, key, layer }              // clients re-read; the value depends on who asks
```

- `get` without a location resolves for the caller in their current space.
- A plugin's host half gets `ctx.settings.get(key)`, which uses the caller and the space of the call.
- `getFor(user)` reads another person's non-secret value, for services that act on someone's behalf.
- Secret values are never returned. Only the declaring plugin can read them, through `SecretValue`.
- Writes at `global`, `host`, `space` and `deployment` are audited.

### 2.4 Identity

- **One user record per person, with a profile:**
  - `handle`: unique, lowercase, used for `@handle`. Defaults to the Zitadel login and can be changed.
  - `name`, `avatar` (a blob), `pronouns`, `timezone`, `email`.
  - Profile fields that are preferences, such as time zone and locale, are `user`-scope settings, not columns. That way they get the same UI and the same defaults.
- **A `user://<uuid>` entity scheme:**
  - It indexes name and handle, so people show up in global search and resolve as entities.
  - Mentions keep the URI form (`[Ada](user://…)`), so a rename doesn't break them, and the editor's `@` picker searches users.
  - Writing a mention notifies that person. That's done once in the documents facility, not per plugin.
- **`Users.search` ranks:** handle prefix, then name prefix, then substring. It is limited to people the caller can see:
  - everyone, for members of the server
  - only the space's members, for guests
- **One admin rule:** `IsAdmin` is true for members of `group:admin` from the identity provider or of the database `admins` group, and the console shows which one applies. The database group stays for installations without Zitadel and for the first person seen. Hub grants and Rookery agree because both read the same `PrincipalsOf`.
- **Who am I, in Sparrow:**
  - Welcome gains a `principal` field, which is generic and costs nothing. This is a small spec and hub change in Sparrow.
  - Rookery's web module provides `sparrow.hub.user` = `{principal, name, handle, avatar}` on the capability bus, the same way it names the hub.
  - The shell shows the avatar and name and drops the `user:local` guess.
- **Federated people:**
  - Through a user link, the remote hub sees the real person, so their settings and profile there are their own.
  - Through a peer link, `peer:<hub>/user:<sub>` is a guest:
    - they show up in search and mentions as "name · hub"
    - they get no `user`/`member` settings layer, only the defaults of the spaces they can see
    - they can be granted space access like anyone else
  - Linking a peer identity to a local person comes later, if it is ever needed.

### 2.5 Projects

- **A project is a space of kind `project`, built into Rookery.** Crow did the same ("a project is a space"). The space gains:
  - `parent` (nullable, no cycles; also written to `rookery.parents`, so access inherits)
  - `key` (short, unique, never changes; used in references such as `ROOK-12`)
  - `archived`
- **Other kinds:**
  - `team`, the shared parent of projects, is a second built-in kind.
  - Plugins keep contributing kinds.
  - Personal spaces can't have children and can't be parents.
- **Membership** is the space's grants:
  - view to read
  - use to take part
  - manage to change members and settings
- Inherited grants show in the members list as "from Team".
- **Project configuration goes through the settings system at `space` scope.** Crow kept some project fields on the project row, which split project configuration across two places. That doesn't happen here. Only identity fields (name, key, parent, archived) live on the row.
- **The current space** is part of every call's location:
  - the console's route sets it (`/s/<slug>`)
  - the shell keeps it as a context
  - plugin calls carry it, so `ctx.settings` and `ctx.space` agree

### 2.6 UI

- **Settings page**, following Crow's `SettingsView` and Nocturne's `SettingRow`:
  - **Header**
    - A location picker. It has a "You" option and a "You in <project>" option. It shows <project> along with its parents, "This machine" when the console is on one, and "Server" for admins.
    - Each option carries a one-line description of who it affects. The default is "You".
    - "N changed here", a `@modified` filter and an "Open as JSON" view.
  - **Each row** shows:
    - the effective value
    - where it comes from ("From Team", "From Server", "Default")
    - a Modified chip that resets to the inherited value
    - a lock chip when a layer above has fixed it
    - a lock toggle for people who may lock at this layer
  - Rows that can't be set at the chosen layer are muted, not hidden, so you can see where to change them.
- **Plugin settings, the hub's name and future project settings** all use this one view. The plugin page links into it, filtered by namespace.
- **Profile page:** name, handle, avatar and pronouns, plus the `user`-scope preferences.
- **Project pages:**
  - "Settings" opens the settings view at that project.
  - "Members" shows grants, including inherited ones.

## 3. Work, in order

Each item is one PR that can be reviewed and released on its own. The items marked *Sparrow* go to the Sparrow repository first.

1. **Settings storage and resolver.**
   - Recreate `setting_values` with `(scope, subject, locked)`.
   - Make `Target` a chain built from a `Location`, resolve in one query and apply locks.
   - Load `deployment` and `fixed` from config.
   - Tests cover the order, locks at every level, allowed scopes, secrets and merge modes.
   - The current four scopes keep working through the new code.
2. **Settings API v2 and events.**
   - `view`/`get` return `Entry` with layers, source and editable.
   - `set`/`reset` take a `Layer` and `locked`.
   - Emit `settings.changed`. Write rules go in `facets/settings.go`, and audit covers host and space.
   - Update the SDK so `ctx.settings.get` resolves at the call's location, and add `getFor`.
3. **Settings view in the console.** Build the location picker and rows as in 2.6, and move the plugin settings and the hub name onto it. Before this, the console can only edit `global`.
4. **Profiles and handles.**
   - Add handle, avatar and pronouns columns, fill `userOut.avatar`, and add a profile page.
   - Time zone and locale become `user` settings.
   - Rank `Users.search` and limit it by visibility.
5. **`user://` entities and mentions.**
   - Register the scheme and index users.
   - The editor's `@` picker uses `Users.search`.
   - Mentions written in documents notify the person.
6. **One admin rule.** `IsAdmin` reads both sources and the console shows which one applies. Docs: `use/access.mdx`.
7. ***Sparrow:* principal in Welcome.** Add the field to the spec and the hub. The client uses it, with the desktop `user:local` default as a fallback.
8. **Who am I in the shell.** Rookery's web module provides `sparrow.hub.user`, and the shell shows the person. Spec section next to 5.4 in `spec/ui.md`.
9. **Nested spaces and projects.**
   - Add `parent`, `key` and `archived` to spaces, and keep `rookery.parents` in step.
   - Add the built-in `project` and `team` kinds.
   - Create and move projects, while preventing cycles.
   - Resolve settings through the parents.
   - The members list shows inherited grants.
10. **Current space in every call.**
    - The console route and shell context carry the current space.
    - Plugin calls pass it on, and `ctx.space`/`ctx.settings` use it.
11. **Host scope.**
    - Read `host`-scope settings by the hostd's location.
    - Decide whether role settings in Profiles move onto it or stay revisioned (see 4).
12. **Federated guests.** Peer principals in search and mentions, with no personal layers.

Items 1 to 3 are the settings foundation and should land first. Items 4 to 8 (identity) don't depend on them and can run alongside. Item 9 needs 1 and 2.

## 4. Open decisions

1. **What we call a space.** Crow said "space", Nocturne says "workspace", and the console will show "project" and "team". The proposal is to keep `space` in the code and show only the kind's name.
2. **Personal over project.** The proposal is that personal wins unless the project locks the value (Crow's order, plus locks). The alternative is VS Code's order, where the workspace wins over the user.
3. **Host scope versus Profiles.** Profiles are revisioned and rolled out to machines as a whole; settings are live values. The proposal is to keep role configuration in Profiles and use the `host` scope only for single values that services read live.
4. **Setting key format.** The proposal is to keep `<namespace>.<key>` as it is now (Crow's form). Nocturne's `rookery/timezone` example is only a doc string.
5. **Settings on the server versus on the device.** The heron spec keeps a person's settings on their device; Crow moved them to the server so they follow the person. This plan keeps them on the server. A device-only layer, for window and layout state, stays in the client and never reaches Rookery.
