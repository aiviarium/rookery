// Access: the people who signed in, the groups, and the grants on resources. Rookery compiles grants on hosts
// into the hub's policy, so a grant here is what the hub checks.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Callout, Dialog, Empty, Form, Props, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, Show } from "solid-js"
import type { Grant, Group, Level, User } from "../api"
import { ago, parsePrincipal, principalLabel, when } from "../format"
import { load } from "../load"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"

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
        <Section title="People" sub="Everyone who has signed in. The identity provider adds people; Rookery keeps their access.">
          <Loading data={users} what="the people">
            {(list) => (
              <Table
                rows={list}
                key={(u: User) => u.id}
                columns={[
                  { key: "name", title: "Name", sortable: true },
                  { key: "principal", title: "Sign-in", value: (u: User) => principalLabel(u.principal) },
                  { key: "email", title: "Email", value: (u: User) => u.email ?? "" },
                  { key: "groups", title: "Groups", value: (u: User) => u.groups.map(groupName).join(", ") },
                  { key: "lastSeenAt", title: "Last seen", value: (u: User) => ago(u.lastSeenAt) },
                  {
                    key: "disabled",
                    title: "",
                    render: (u: User) => (u.disabled ? <Badge tone="danger">disabled</Badge> : <span />),
                  },
                ]}
                menu={(u: User) => [
                  { label: u.disabled ? "Let sign in" : "Disable", danger: !u.disabled, run: () => void toggle(u) },
                ]}
                empty={<Empty title="Nobody yet" />}
              />
            )}
          </Loading>
        </Section>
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
