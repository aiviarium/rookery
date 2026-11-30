// Access: the people, the groups, and the grants on resources. Rookery compiles grants on hosts into the hub's
// policy, so a grant here is what the hub checks. When Rookery set the identity provider up (Zitadel), People
// lists its accounts, with adding, deactivating, removing and password resets; with another OIDC provider it lists
// those who signed in, and people are managed at the provider.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Callout, Dialog, Empty, Form, Props, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, Show } from "solid-js"
import type { Account, AccountState, Grant, Group, Level, Tone, User } from "../api"
import { ago, parsePrincipal, principalLabel, when } from "../format"
import type { Loaded } from "../load"
import { load } from "../load"
import { CopyBlock, type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"

/** The grants on one resource, with adding and taking away. */
export function GrantsEditor(p: { ctx: Ctx; resource: string; title?: string }) {
  const ctx = p.ctx
  if (!ctx.api.has("rookery.access")) return <Missing facet="rookery.access" what="Grants" />
  const grants = load(() => ctx.api.access.grants(p.resource))
  const act = useAction(ctx)
  const [adding, setAdding] = createSignal(false)
  const revoke = async (g: Grant) => {
    const ok = await ctx.ui.confirm({
      title: `Take ${g.level} away from ${principalLabel(g.principal)}?`,
      confirm: "Take away",
      danger: true,
    })
    if (ok)
      await act.run("Taking the grant away", async () => {
        await ctx.api.access.revoke(p.resource, g.principal)
        await grants.reload()
      })
  }
  return (
    <Section
      title={p.title ?? "Grants"}
      sub={<span class="sp-mono">{p.resource}</span>}
      end={
        <Button size="sm" icon="plus" onClick={() => setAdding(true)}>
          Grant
        </Button>
      }
    >
      <Loading data={grants} what="the grants">
        {(gl) => (
          <>
            <Show when={gl.owner}>
              {(o) => <div class="sp-small">Owner: {principalLabel(o())}, who holds manage on it.</div>}
            </Show>
            <Table
              rows={[...gl.grants, ...gl.inherited.map((g) => ({ ...g, inherited: true }))]}
              key={(g: Grant & { inherited?: boolean }) => `${g.principal}@${g.resource}`}
              columns={[
                { key: "principal", title: "Who", value: (g: Grant) => principalLabel(g.principal) },
                {
                  key: "level",
                  title: "Level",
                  render: (g: Grant) => <Badge tone={g.level === "manage" ? "warn" : "neutral"}>{g.level}</Badge>,
                },
                {
                  key: "from",
                  title: "From",
                  value: (g: Grant & { inherited?: boolean }) => (g.inherited ? `inherited from ${g.resource}` : "here"),
                },
                {
                  key: "createdBy",
                  title: "Granted by",
                  value: (g: Grant) => `${principalLabel(g.createdBy)}, ${ago(g.createdAt)}`,
                },
              ]}
              menu={(g: Grant & { inherited?: boolean }) => [
                { label: "Take away", danger: true, disabled: !!g.inherited, run: () => void revoke(g) },
              ]}
              empty={<Empty title="No grants">Only administrators and the owner reach it.</Empty>}
            />
          </>
        )}
      </Loading>
      <Dialog open={adding()} onClose={() => setAdding(false)} title="Grant a level" description={p.resource}>
        <Form
          fields={[
            {
              key: "principal",
              kind: "text",
              title: "Who",
              required: true,
              help: "A person's sign-in name, group:<name>, or * for everyone signed in",
              mono: true,
            },
            {
              key: "level",
              kind: "enum",
              title: "Level",
              required: true,
              segmented: true,
              options: [
                { value: "view", label: "View" },
                { value: "use", label: "Use" },
                { value: "manage", label: "Manage" },
              ],
            },
          ]}
          value={{ level: "use" }}
          submit="Grant"
          onSubmit={async (v) => {
            await ctx.api.access.grant(p.resource, parsePrincipal(String(v.principal)), v.level as Level)
            setAdding(false)
            await grants.reload()
          }}
        />
      </Dialog>
    </Section>
  )
}

const stateTone: Record<AccountState, Tone> = { active: "ok", inactive: "danger", initial: "info", locked: "warn" }
const stateLabel: Record<AccountState, string> = {
  active: "active",
  inactive: "deactivated",
  initial: "invited",
  locked: "locked",
}

/** People: the identity provider's accounts when Rookery manages them, else the records of those who signed in. */
function People(p: {
  ctx: Ctx
  groups: Group[]
  groupName: (id: string) => string
  users: Loaded<User[]>
  toggle: (u: User) => Promise<void>
}) {
  const ctx = p.ctx
  // Directory's methods are for administrators: anyone else sees the records.
  const people = load(async () => {
    const d = await ctx.api.users.directory().catch(() => ({ available: false, provider: undefined, reason: undefined }))
    return { d, accounts: d.available ? await ctx.api.users.accounts() : [] }
  })
  const act = useAction(ctx)
  const [adding, setAdding] = createSignal(false)
  const [resetting, setResetting] = createSignal<Account>()
  const [link, setLink] = createSignal<{ title: string; body: string; link: string }>()
  const reload = async () => {
    await people.reload()
    await p.users.reload()
  }
  const setActive = async (a: Account, active: boolean) => {
    if (!active) {
      const ok = await ctx.ui.confirm({
        title: `Deactivate ${a.name}?`,
        body: "They can no longer sign in, and Rookery refuses their calls. You can reactivate them.",
        confirm: "Deactivate",
        danger: true,
      })
      if (!ok) return
    }
    await act.run(active ? "Reactivating" : "Deactivating", async () => {
      await ctx.api.users.setActive(a.subject, active)
      await reload()
    })
  }
  const remove = async (a: Account) => {
    const ok = await ctx.ui.confirm({
      title: `Remove ${a.name}?`,
      body: `Their account ${a.login} goes from the identity provider and cannot be brought back. Rookery keeps its record of them, disabled.`,
      confirm: "Remove",
      danger: true,
    })
    if (ok)
      await act.run("Removing", async () => {
        await ctx.api.users.remove(a.subject)
        await reload()
      })
  }
  return (
    <Loading data={people} what="the identity provider">
      {({ d, accounts }) => (
        <Show
          when={d.available}
          fallback={
            <Section title="People" sub="Everyone who has signed in. Rookery keeps their access.">
              <Show when={d.reason}>{(r) => <Callout tone="info">{r()}</Callout>}</Show>
              <Loading data={p.users} what="the people">
                {(list) => (
                  <Table
                    rows={list}
                    key={(u: User) => u.id}
                    columns={[
                      { key: "name", title: "Name", sortable: true },
                      { key: "login", title: "Sign-in", value: (u: User) => u.login ?? principalLabel(u.principal) },
                      { key: "email", title: "Email", value: (u: User) => u.email ?? "" },
                      { key: "groups", title: "Groups", value: (u: User) => u.groups.map(p.groupName).join(", ") },
                      { key: "lastSeenAt", title: "Last seen", value: (u: User) => ago(u.lastSeenAt) },
                      {
                        key: "disabled",
                        title: "",
                        render: (u: User) => (u.disabled ? <Badge tone="danger">disabled</Badge> : <span />),
                      },
                    ]}
                    menu={(u: User) => [
                      { label: u.disabled ? "Let sign in" : "Disable", danger: !u.disabled, run: () => void p.toggle(u) },
                    ]}
                    empty={<Empty title="Nobody yet" />}
                  />
                )}
              </Loading>
            </Section>
          }
        >
          <Section
            title="People"
            sub={`The accounts at ${d.provider ?? "the identity provider"}. Rookery keeps their access through groups and grants.`}
            end={
              <Button size="sm" icon="plus" onClick={() => setAdding(true)}>
                Add person
              </Button>
            }
          >
            <Table
              rows={accounts}
              key={(a: Account) => a.subject}
              columns={[
                { key: "name", title: "Name", sortable: true },
                { key: "login", title: "Sign-in" },
                { key: "email", title: "Email", value: (a: Account) => a.email ?? "" },
                {
                  key: "state",
                  title: "State",
                  render: (a: Account) => (
                    <span>
                      <Badge tone={stateTone[a.state] ?? "neutral"}>{stateLabel[a.state] ?? a.state}</Badge>
                      {a.machine ? " service account" : ""}
                      {a.user?.disabled && a.state !== "inactive" ? " disabled in Rookery" : ""}
                    </span>
                  ),
                },
                { key: "groups", title: "Groups", value: (a: Account) => (a.user?.groups ?? []).map(p.groupName).join(", ") },
                {
                  key: "lastSeenAt",
                  title: "Last seen",
                  value: (a: Account) => (a.user?.lastSeenAt ? ago(a.user.lastSeenAt) : "never"),
                },
              ]}
              menu={(a: Account) => [
                a.state === "inactive"
                  ? { label: "Reactivate", run: () => void setActive(a, true) }
                  : { label: "Deactivate", danger: true, run: () => void setActive(a, false) },
                { label: "Reset password", disabled: a.machine, run: () => setResetting(a) },
                { label: "Remove", danger: true, run: () => void remove(a) },
              ]}
              empty={<Empty title="Nobody yet" />}
            />
          </Section>
          <Dialog
            open={adding()}
            onClose={() => setAdding(false)}
            title="Add person"
            description="They get an account at the identity provider; their access is Rookery's groups and grants."
          >
            <Form
              fields={[
                { key: "name", kind: "text", title: "Name", required: true },
                { key: "email", kind: "text", title: "Email", required: true, help: "Also how they sign in" },
                {
                  key: "group",
                  kind: "enum",
                  title: "Group",
                  help: "A Rookery group to put them in; more from the group's page",
                  options: [{ value: "", label: "None" }, ...p.groups.map((g) => ({ value: g.id, label: g.name }))],
                },
                {
                  key: "mail",
                  kind: "boolean",
                  title: "Email the invitation",
                  help: "Needs mail (SMTP) set up at the identity provider. Otherwise you get a link to pass on.",
                },
              ]}
              value={{ group: "", mail: false }}
              submit="Add"
              onSubmit={async (v) => {
                const email = String(v.email).trim()
                if (!email.includes("@")) throw new Error("That is not an email address.")
                const r = await ctx.api.users.invite(
                  email,
                  String(v.name).trim(),
                  v.group ? [String(v.group)] : [],
                  v.mail === true,
                )
                setAdding(false)
                await reload()
                if (r.link)
                  setLink({
                    title: `${r.account.name} is invited`,
                    body: "Pass this link on to set up their account; it works once.",
                    link: r.link,
                  })
                else ctx.ui.toast({ title: `The provider emails ${r.account.login} the invitation`, tone: "ok" })
              }}
            />
          </Dialog>
          <Dialog
            open={!!resetting()}
            onClose={() => setResetting(undefined)}
            title={`Reset ${resetting()?.name ?? ""}'s password`}
          >
            <Form
              fields={[
                {
                  key: "mail",
                  kind: "boolean",
                  title: "Email them the link",
                  help: "Needs mail (SMTP) set up at the identity provider. Otherwise you get a link to pass on.",
                },
              ]}
              value={{ mail: false }}
              submit="Start the reset"
              onSubmit={async (v) => {
                const a = resetting()
                if (!a) return
                const r = await ctx.api.users.resetPassword(a.subject, v.mail === true)
                setResetting(undefined)
                if (r.link)
                  setLink({ title: `A new password for ${a.name}`, body: "Pass this link on; it works once.", link: r.link })
                else ctx.ui.toast({ title: `The provider emails ${a.login} a link`, tone: "ok" })
              }}
            />
          </Dialog>
          <Dialog open={!!link()} onClose={() => setLink(undefined)} title={link()?.title ?? ""}>
            <Show when={link()}>
              {(l) => (
                <div style={{ display: "flex", "flex-direction": "column", gap: "12px" }}>
                  <div class="sp-small">{l().body}</div>
                  <CopyBlock ctx={ctx} text={l().link} label="link" />
                </div>
              )}
            </Show>
          </Dialog>
        </Show>
      )}
    </Loading>
  )
}

export function accessPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  return function Access() {
    if (!ctx.api.has("rookery.users")) return <Missing facet="rookery.users" what="People and groups" />
    const users = load(() => ctx.api.users.list(true))
    const groups = load(() => ctx.api.users.groups())
    const act = useAction(ctx)
    const [newGroup, setNewGroup] = createSignal(false)
    const [resource, setResource] = createSignal<string>()
    const groupName = (id: string) => groups.value()?.find((g) => g.id === id)?.name ?? id
    const toggle = async (u: User) => {
      if (!u.disabled) {
        const ok = await ctx.ui.confirm({
          title: `Stop ${u.name} from signing in?`,
          body: "Their calls are refused from now on. You can let them in again.",
          confirm: "Disable",
          danger: true,
        })
        if (!ok) return
      }
      await act.run(u.disabled ? "Enabling" : "Disabling", async () => {
        await ctx.api.users.setDisabled(u.id, !u.disabled)
        await users.reload()
      })
    }
    const removeGroup = async (g: Group) => {
      const ok = await ctx.ui.confirm({
        title: `Delete the group ${g.name}?`,
        body: "Its grants go with it. Its members stay.",
        confirm: "Delete",
        danger: true,
      })
      if (ok)
        await act.run("Deleting the group", async () => {
          await ctx.api.users.deleteGroup(g.id)
          await groups.reload()
        })
    }
    return (
      <Page label="Access">
        <People ctx={ctx} groups={groups.value() ?? []} groupName={groupName} users={users} toggle={toggle} />
        <Section
          title="Groups"
          sub="Grants name groups as group:<name>"
          end={
            <Button size="sm" icon="plus" onClick={() => setNewGroup(true)}>
              New group
            </Button>
          }
        >
          <Loading data={groups} what="the groups">
            {(list) => (
              <Table
                rows={list}
                key={(g: Group) => g.id}
                onOpen={(g: Group) => ctx.ui.nav.open({ kind: k.group, id: g.id, label: g.name })}
                columns={[
                  { key: "name", title: "Group", sortable: true },
                  { key: "description", title: "For", value: (g: Group) => g.description ?? "" },
                  { key: "members", title: "Members", align: "end" },
                  { key: "builtin", title: "", render: (g: Group) => (g.builtin ? <Badge>built in</Badge> : <span />) },
                ]}
                menu={(g: Group) => [
                  { label: "Members", run: () => ctx.ui.nav.open({ kind: k.group, id: g.id, label: g.name }) },
                  { label: "Delete", danger: true, disabled: g.builtin, run: () => void removeGroup(g) },
                ]}
              />
            )}
          </Loading>
        </Section>
        <Section title="Grants on a resource" sub="Such as host://<id>, provisioner://<id> or a plugin's records">
          <Form
            fields={[{ key: "resource", kind: "text", title: "Resource", required: true, mono: true, placeholder: "host://…" }]}
            submit="Show grants"
            onSubmit={(v) => {
              setResource(undefined)
              queueMicrotask(() => setResource(String(v.resource).trim()))
            }}
          />
          <Show when={resource()} keyed>
            {(r) => <GrantsEditor ctx={ctx} resource={r} />}
          </Show>
        </Section>
        <Dialog open={newGroup()} onClose={() => setNewGroup(false)} title="New group">
          <Form
            fields={[
              { key: "name", kind: "text", title: "Name", required: true },
              { key: "description", kind: "text", title: "What it is for" },
            ]}
            submit="Make the group"
            onSubmit={async (v) => {
              await ctx.api.users.createGroup(String(v.name).trim(), v.description ? String(v.description) : undefined)
              setNewGroup(false)
              await groups.reload()
            }}
          />
        </Dialog>
      </Page>
    )
  }
}

export function groupView(ctx: Ctx) {
  return function GroupView(p: { target: Ref }) {
    const id = p.target.id
    const members = load(() => ctx.api.users.members(id))
    const users = load(() => ctx.api.users.list(false))
    const act = useAction(ctx)
    const [adding, setAdding] = createSignal(false)
    const others = () => (users.value() ?? []).filter((u) => !(members.value() ?? []).some((m) => m.id === u.id))
    return (
      <Page label="Group">
        <Section
          title={p.target.label ?? "Group"}
          sub={<span class="sp-mono">group:{p.target.label}</span>}
          end={
            <Button size="sm" icon="plus" onClick={() => setAdding(true)}>
              Add someone
            </Button>
          }
        >
          <Loading data={members} what="the members">
            {(list) => (
              <Table
                rows={list}
                key={(u: User) => u.id}
                columns={[
                  { key: "name", title: "Name" },
                  { key: "principal", title: "Sign-in", value: (u: User) => principalLabel(u.principal) },
                  { key: "createdAt", title: "First seen", value: (u: User) => when(u.createdAt) },
                ]}
                menu={(u: User) => [
                  {
                    label: "Take out of the group",
                    danger: true,
                    run: () =>
                      void act.run("Taking them out", async () => {
                        await ctx.api.users.removeMember(id, u.id)
                        await members.reload()
                      }),
                  },
                ]}
                empty={<Empty title="Nobody in it" />}
              />
            )}
          </Loading>
        </Section>
        <Dialog open={adding()} onClose={() => setAdding(false)} title="Add someone">
          <Show when={others().length} fallback={<Callout>Everyone who has signed in is in it already.</Callout>}>
            <Form
              fields={[
                {
                  key: "user",
                  kind: "enum",
                  title: "Person",
                  required: true,
                  options: others().map((u) => ({ value: u.id, label: `${u.name} (${principalLabel(u.principal)})` })),
                },
              ]}
              submit="Add"
              onSubmit={async (v) => {
                await ctx.api.users.addMember(id, String(v.user))
                setAdding(false)
                await members.reload()
              }}
            />
          </Show>
        </Dialog>
        <Props items={[{ label: "Id", value: id, mono: true }]} />
      </Page>
    )
  }
}
