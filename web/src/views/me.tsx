// You: what Rookery knows about the person signed in, and what they choose themselves: their picture, the handle
// @mentions use and their pronouns. Name and email come from the identity provider.

import { Badge, Button, Form, Props } from "@aiviarium/sparrow-client/ui"
import { Show } from "solid-js"
import { avatarProblem, avatarUrl } from "../avatar"
import { ago } from "../format"
import { load } from "../load"
import { type Ctx, Loading, Missing, Page, Section, useAction } from "./common"

export function MeView(p: { ctx: Ctx }) {
  const ctx = p.ctx
  if (!ctx.api.has("rookery.users")) return <Missing facet="rookery.users" what="Your profile" />
  const me = load(() => ctx.api.users.me())
  const act = useAction(ctx)
  return (
    <Loading data={me} what="your profile">
      {(m) => (
        <Page label="You">
          <Section
            title={m.user.name}
            sub={m.user.handle ? `@${m.user.handle}` : "No handle yet: people cannot @mention you"}
            end={
              <Show when={m.admin}>
                <Badge tone="warn">administrator</Badge>
              </Show>
            }
          >
            <Props
              items={[
                { label: "Signs in as", value: m.user.login ?? "" },
                { label: "Email", value: m.user.email ?? "" },
                { label: "Principal", value: m.user.principal, mono: true },
                { label: "Since", value: ago(m.user.createdAt) },
              ]}
            />
            <div class="sp-small sp-muted">Your name and email address come from the identity provider.</div>
          </Section>
          <Section title="Picture" sub="Shown beside your name, to everyone on this server">
            <Picture ctx={ctx} avatar={m.user.avatar} onChange={() => void me.reload().then(() => ctx.describeMe?.())} />
          </Section>
          <Section title="How others see you" sub="What @mentions call you, and how you would like to be referred to">
            <Form
              fields={[
                {
                  key: "handle",
                  kind: "text",
                  title: "Handle",
                  help: "2 to 32 lowercase letters, digits, dots, dashes and underscores",
                  mono: true,
                  placeholder: "ada",
                },
                { key: "pronouns", kind: "text", title: "Pronouns", placeholder: "she/her, they/them, …" },
              ]}
              value={{ handle: m.user.handle ?? "", pronouns: m.user.pronouns ?? "" }}
              submit="Save"
              onSubmit={(v) =>
                act.run(
                  "Saving your profile",
                  async () => {
                    await ctx.api.users.updateMe({
                      handle: String(v.handle ?? "").trim(),
                      pronouns: String(v.pronouns ?? "").trim(),
                    })
                    await me.reload()
                    ctx.describeMe?.()
                  },
                  "Saved",
                )
              }
            />
          </Section>
          <Section title="Your settings" sub="Settings you set for yourself follow you on every device">
            <div>
              <Button size="sm" onClick={() => ctx.ui.nav.go(`${ctx.ns}.settings`)}>
                Open settings
              </Button>
            </div>
          </Section>
        </Page>
      )}
    </Loading>
  )
}

/** The person's picture, with a button to choose a new one and one to take it away. */
function Picture(p: { ctx: Ctx; avatar?: string; onChange: () => void }) {
  const act = useAction(p.ctx)
  let input: HTMLInputElement | undefined
  const upload = (f: File) => {
    const problem = avatarProblem(f)
    if (problem) {
      p.ctx.ui.toast({ title: problem, tone: "danger" })
      return
    }
    void act.run(
      "Saving your picture",
      async () => {
        const blob = await p.ctx.api.blobs.put(f.name, f.type, new Uint8Array(await f.arrayBuffer()))
        await p.ctx.api.users.updateMe({ avatar: blob.id })
        p.onChange()
      },
      "Saved",
    )
  }
  return (
    <div style={{ display: "flex", gap: "16px", "align-items": "center" }}>
      <Show when={p.avatar} keyed fallback={<NoPicture />}>
        {(id) => <Avatar ctx={p.ctx} id={id} />}
      </Show>
      <input
        ref={input}
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif"
        style={{ display: "none" }}
        onChange={(e) => {
          const f = e.currentTarget.files?.[0]
          e.currentTarget.value = ""
          if (f) upload(f)
        }}
      />
      <Button size="sm" disabled={act.busy()} onClick={() => input?.click()}>
        {p.avatar ? "Change" : "Choose a picture"}
      </Button>
      <Show when={p.avatar}>
        <Button
          size="sm"
          variant="ghost"
          disabled={act.busy()}
          onClick={() =>
            void act.run(
              "Taking your picture away",
              async () => {
                await p.ctx.api.users.updateMe({ removeAvatar: true })
                p.onChange()
              },
              "Taken away",
            )
          }
        >
          Remove
        </Button>
      </Show>
      <span class="sp-small sp-faint">PNG, JPEG, WebP or GIF, at most 1 MiB</span>
    </div>
  )
}

const round = { width: "64px", height: "64px", "border-radius": "var(--sp-radius-full)" }

function NoPicture() {
  return <div class="sp-muted" style={{ ...round, border: "1px dashed currentColor" }} aria-hidden="true" />
}

/** One picture, read once. */
function Avatar(p: { ctx: Ctx; id: string }) {
  const url = load(() => avatarUrl(p.ctx.api, p.id))
  return (
    <Show when={url.value()} fallback={<NoPicture />}>
      {(u) => <img src={u()} alt="You" style={{ ...round, "object-fit": "cover" }} />}
    </Show>
  )
}
