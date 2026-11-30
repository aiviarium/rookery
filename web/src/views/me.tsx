// You: what Rookery knows about the person signed in, and what they choose themselves: the handle @mentions use and
// their pronouns. Name and email come from the identity provider.

import { Badge, Button, Form, Props } from "@aiviarium/sparrow-client/ui"
import { Show } from "solid-js"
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
