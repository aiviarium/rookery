// Inviting, as flows (sparrow.flow@1): a person's machine to the mesh (Invites.invite, what rookery mesh invite
// makes), with the command to run and live waiting until it joins; and a person to the identity provider
// (Directory.invite), with their groups, then the set-up link and the offer to invite their machine too.

import { Button, Callout, Control, createSteps, Field, Flow, Props, State } from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, Match, onCleanup, Show, Switch } from "solid-js"
import type { Group, Invite, Invited } from "../api"
import { meshJoinCommand, when } from "../format"
import { describe } from "../rpc"
import { CopyBlock, type Ctx } from "./common"

/** How often a flow asks whether an invite was used. */
export const INVITE_POLL_MS = 3_000

function Text(p: {
  id: string
  label: string
  value: string
  onChange: (v: string) => void
  help?: string
  error?: string
  required?: boolean
  kind?: "text" | "number"
  placeholder?: string
}) {
  return (
    <Field label={p.label} required={p.required} error={p.error} help={p.help} for={p.id}>
      <Control
        id={p.id}
        spec={{ key: p.id, kind: p.kind ?? "text", title: p.label, required: p.required, placeholder: p.placeholder }}
        value={p.kind === "number" ? (p.value === "" ? undefined : Number(p.value)) : p.value}
        invalid={!!p.error}
        onChange={(v) => p.onChange(v === undefined || v === null ? "" : String(v))}
      />
    </Field>
  )
}

function Switchy(p: { id: string; label: string; help?: string; value: boolean; onChange: (v: boolean) => void }) {
  return (
    <Field label={p.label} help={p.help} for={p.id} inline>
      <Control
        id={p.id}
        spec={{ key: p.id, kind: "boolean", title: p.label }}
        value={p.value}
        onChange={(v) => p.onChange(v === true)}
      />
    </Field>
  )
}

type MeshStep = "who" | "join"

/** Inviting a person's machine to the mesh, then waiting until it joins. */
export function MeshInviteFlow(p: { ctx: Ctx; open: boolean; onClose: () => void; onMade?: () => void; name?: string }) {
  const [typed, setWho] = createSignal<string>()
  const who = () => typed() ?? p.name ?? ""
  const [hours, setHours] = createSignal("24")
  const [uses, setUses] = createSignal("1")
  const [errors, setErrors] = createSignal<{ hours?: string; uses?: string }>({})
  const [made, setMade] = createSignal<Invite>()
  const [joined, setJoined] = createSignal(0)
  const [expired, setExpired] = createSignal(false)
  const s = createSteps<MeshStep>({
    steps: () => ["who", "join"],
    label: (x) => (x === "who" ? "Who" : "Join"),
    final: ["join"],
    describe,
  })
  let timer: ReturnType<typeof setTimeout> | undefined
  const stop = () => {
    if (timer) clearTimeout(timer)
    timer = undefined
  }
  onCleanup(stop)
  const watch = (inv: Invite) => {
    const end = new Date(inv.expiresAt).getTime()
    const poll = async () => {
      timer = undefined
      try {
        const open = (await p.ctx.api.mesh.invites()).find((x) => x.id === inv.id)
        const used = open ? inv.uses - open.uses : inv.uses
        setJoined(used)
        if (used >= inv.uses) return
      } catch {
        // Asked again below.
      }
      if (Date.now() < end) timer = setTimeout(() => void poll(), INVITE_POLL_MS)
      else setExpired(true)
    }
    timer = setTimeout(() => void poll(), INVITE_POLL_MS)
  }
  const reset = () => {
    stop()
    setWho(undefined)
    setHours("24")
    setUses("1")
    setErrors({})
    setMade(undefined)
    setJoined(0)
    setExpired(false)
    s.reset()
  }
  const close = () => {
    reset()
    p.onClose()
  }
  const make = () =>
    s.run(async () => {
      const h = Number(hours())
      const u = Number(uses())
      const errs: { hours?: string; uses?: string } = {}
      if (!Number.isInteger(h) || h < 1 || h > 24) errs.hours = "1 to 24 hours."
      if (!Number.isInteger(u) || u < 1 || u > 20) errs.uses = "1 to 20 machines."
      setErrors(errs)
      if (Object.keys(errs).length) return
      const inv = await p.ctx.api.mesh.invite({ name: who().trim() || undefined, expiresInMs: h * 3600_000, uses: u })
      setMade(inv)
      p.onMade?.()
      s.go("join")
      watch(inv)
    })
  const all = () => !!made() && joined() >= made()!.uses
  const heading = () => {
    if (s.is("who")) return "Invite a person's machine"
    if (all()) return made()!.uses === 1 ? "It joined" : "They all joined"
    return "Run this on the machine"
  }
  const description = () =>
    s.is("who")
      ? "It joins the mesh with a certificate of its own, and its owner signs in."
      : all()
        ? "The machine is on the mesh. Its owner signs in with rookery login."
        : "With the rookery CLI installed. This page follows the invite until it is used."
  return (
    <Flow
      open={p.open}
      onClose={close}
      title="Invite a machine"
      steps={s.flowSteps()}
      step={s.step()}
      heading={heading()}
      description={description()}
      onBack={s.onBack()}
      closeLabel={s.closeLabel()}
      size="sm"
      footer={
        s.is("who") ? (
          <Button variant="primary" busy={s.busy()} onClick={() => void make()}>
            Make the invite
          </Button>
        ) : undefined
      }
    >
      <Show when={s.error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Switch>
        <Match when={s.is("who")}>
          <Text id="mesh-invite-who" label="Who it is for" value={who()} onChange={setWho} placeholder="Ada's laptop" />
          <Text
            id="mesh-invite-hours"
            label="Works for (hours)"
            kind="number"
            value={hours()}
            onChange={setHours}
            error={errors().hours}
          />
          <Text
            id="mesh-invite-uses"
            label="Machines"
            kind="number"
            value={uses()}
            onChange={setUses}
            error={errors().uses}
            help="How many machines it lets join"
          />
        </Match>
        <Match when={s.is("join")}>
          <Show when={made()}>
            {(inv) => (
              <>
                <Show when={!all()}>
                  <CopyBlock ctx={p.ctx} text={meshJoinCommand(inv())} label="join command" />
                  <div class="sp-small">It works until {when(inv().expiresAt)}, and is shown only now.</div>
                </Show>
                <div style={{ display: "flex", gap: "8px", "align-items": "center" }}>
                  <State tone={all() ? "ok" : "info"}>
                    {all() ? "joined" : inv().uses > 1 ? `${joined()} of ${inv().uses} joined` : "waiting"}
                  </State>
                  <Show when={expired() && !all()}>
                    <span class="sp-muted">The invite has expired.</span>
                  </Show>
                </div>
              </>
            )}
          </Show>
        </Match>
      </Switch>
    </Flow>
  )
}

type PersonStep = "who" | "access" | "done"

/** Adding a person at the identity provider: who, their groups, then the link to pass on. */
export function AddPersonFlow(p: {
  ctx: Ctx
  open: boolean
  groups: Group[]
  provider?: string
  onClose: () => void
  /** After the flow is left, when someone was added. */
  onAdded: () => void
}) {
  const [name, setName] = createSignal("")
  const [email, setEmail] = createSignal("")
  const [errors, setErrors] = createSignal<{ name?: string; email?: string }>({})
  const [groups, setGroups] = createSignal<string[]>([])
  const [mail, setMail] = createSignal(false)
  const [invited, setInvited] = createSignal<Invited>()
  const [inviting, setInviting] = createSignal(false)
  const s = createSteps<PersonStep>({
    steps: () => ["who", "access", "done"],
    label: (x) => ({ who: "Who", access: "Access", done: "Invited" })[x],
    final: ["done"],
    describe,
  })
  const reset = () => {
    setName("")
    setEmail("")
    setErrors({})
    setGroups([])
    setMail(false)
    setInvited(undefined)
    s.reset()
  }
  // The list is read again once the flow is left: the flow is drawn inside it.
  const close = () => {
    const added = !!invited()
    reset()
    p.onClose()
    if (added) p.onAdded()
  }
  const checkWho = () => {
    const errs: { name?: string; email?: string } = {}
    if (!name().trim()) errs.name = "Their name."
    if (!/^[^@\s]+@[^@\s]+$/.test(email().trim())) errs.email = "An email address."
    setErrors(errs)
    setName(name().trim())
    setEmail(email().trim())
    return Object.keys(errs).length === 0
  }
  const add = () =>
    s.run(async () => {
      setInvited(await p.ctx.api.users.invite(email(), name(), groups(), mail()))
      s.go("done")
    })
  const groupNames = createMemo(() =>
    groups()
      .map((id) => p.groups.find((g) => g.id === id)?.name ?? id)
      .join(", "),
  )
  const canMesh = p.ctx.api.has("rookery.mesh")
  return (
    <>
      <Flow
        open={p.open && !inviting()}
        onClose={close}
        title="Add a person"
        steps={s.flowSteps()}
        step={s.step()}
        heading={
          s.is("who") ? "Who are they?" : s.is("access") ? "What may they do?" : `${invited()?.account.name ?? ""} is invited`
        }
        description={
          s.is("who")
            ? `They get an account at ${p.provider ?? "the identity provider"}, and sign in with their email.`
            : s.is("access")
              ? "Their access is Rookery's groups and grants. More from a group's page, or a resource's Access."
              : invited()?.link
                ? "Pass this link on to set up their account; it works once."
                : `${p.provider ?? "The identity provider"} emails ${invited()?.account.login ?? "them"} the invitation.`
        }
        onBack={s.onBack()}
        closeLabel={s.closeLabel()}
        size="sm"
        footer={
          <Switch>
            <Match when={s.is("who")}>
              <Button variant="primary" onClick={() => void s.next(checkWho)}>
                Next
              </Button>
            </Match>
            <Match when={s.is("access")}>
              <Button variant="primary" busy={s.busy()} onClick={() => void add()}>
                Add them
              </Button>
            </Match>
            <Match when={s.is("done") && canMesh}>
              <Button onClick={() => setInviting(true)}>Invite their machine</Button>
            </Match>
          </Switch>
        }
      >
        <Show when={s.error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
        <Switch>
          <Match when={s.is("who")}>
            <Text id="add-person-name" label="Name" required value={name()} onChange={setName} error={errors().name} />
            <Text
              id="add-person-email"
              label="Email"
              required
              value={email()}
              onChange={setEmail}
              error={errors().email}
              help="Also how they sign in"
            />
          </Match>
          <Match when={s.is("access")}>
            <Show when={p.groups.length} fallback={<div class="sp-muted">No groups yet: grant them access later.</div>}>
              <div class="sp-section__title">Groups</div>
              <For each={p.groups}>
                {(g) => (
                  <Switchy
                    id={`add-person-group-${g.id}`}
                    label={g.name}
                    help={g.description}
                    value={groups().includes(g.id)}
                    onChange={(on) => setGroups((l) => (on ? [...l, g.id] : l.filter((x) => x !== g.id)))}
                  />
                )}
              </For>
            </Show>
            <Switchy
              id="add-person-mail"
              label="Email the invitation"
              help="Needs mail (SMTP) set up at the identity provider. Otherwise you get a link to pass on."
              value={mail()}
              onChange={setMail}
            />
          </Match>
          <Match when={s.is("done")}>
            <Show when={invited()?.link}>{(l) => <CopyBlock ctx={p.ctx} text={l()} label="link" />}</Show>
            <Props
              items={[
                { label: "Sign-in", value: invited()?.account.login ?? email() },
                { label: "Groups", value: groupNames() || "none" },
              ]}
            />
          </Match>
        </Switch>
      </Flow>
      <Show when={canMesh}>
        <MeshInviteFlow
          ctx={p.ctx}
          open={p.open && inviting()}
          name={`${name()}'s machine`}
          onClose={() => {
            setInviting(false)
            close()
          }}
        />
      </Show>
    </>
  )
}
