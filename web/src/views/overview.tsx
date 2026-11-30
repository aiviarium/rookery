// The console's start page: hosts with problems first, jobs running and failed, from rookery.console.

import { Badge, Button, Empty, Rows, Stat, State } from "@aiviarium/sparrow-client/ui"
import { onCleanup, Show } from "solid-js"
import type { HostSummary, JobRef } from "../api"
import { ago, hostTone } from "../format"
import { load } from "../load"
import { type Ctx, kinds, Loading, Missing, Page, Section } from "./common"
import type { hubName } from "./hubname"

/** How often the start page reads the overview again. */
export const OVERVIEW_EVERY_MS = 10_000

export function overviewPlace(ctx: Ctx, places: { hosts: string; jobs: string }, hub?: ReturnType<typeof hubName>) {
  const k = kinds(ctx.ns)
  const openHost = (h: HostSummary) => ctx.ui.nav.open({ kind: k.host, id: h.id, label: h.name }, { place: places.hosts })
  const openJob = (j: JobRef) => ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }, { place: places.jobs })
  return function Overview() {
    if (!ctx.api.has("rookery.console")) return <Missing facet="rookery.console" what="Rookery's views" />
    const data = load(() => ctx.api.console.overview())
    hub?.refresh()
    const timer = setInterval(() => void data.reload(), OVERVIEW_EVERY_MS)
    onCleanup(() => clearInterval(timer))
    return (
      <Page label="Rookery overview">
        <Loading data={data} what="the overview">
          {(o) => (
            <>
              <div class="sp-stats">
                <Stat label="Online" value={String(o.hostCounts.online ?? 0)} tone="ok" />
                <Stat
                  label="Offline"
                  value={String(o.hostCounts.offline ?? 0)}
                  tone={(o.hostCounts.offline ?? 0) > 0 ? "danger" : undefined}
                />
                <Stat label="Pending" value={String(o.hostCounts.pending ?? 0)} hint="invited, not joined yet" />
                <Stat label="Jobs running" value={String(o.running.length)} />
                <Stat label="Failed today" value={String(o.failed.length)} tone={o.failed.length > 0 ? "warn" : undefined} />
              </div>
              <Section
                title="Hosts"
                sub="Problems first"
                end={
                  <Button size="sm" onClick={() => ctx.ui.nav.go(places.hosts)}>
                    All hosts
                  </Button>
                }
              >
                <Rows
                  items={o.hosts.map((h) => ({
                    id: h.id,
                    label: h.name,
                    sub: h.state === "online" ? undefined : h.lastSeenAt ? `last seen ${ago(h.lastSeenAt)}` : "never connected",
                    end: <State tone={hostTone(h.state)}>{h.state}</State>,
                    onOpen: () => openHost(h),
                  }))}
                  empty={
                    <Empty icon="nodes" title="No hosts yet">
                      Add one under Hosts.
                    </Empty>
                  }
                />
              </Section>
              <Show when={o.running.length + o.failed.length > 0}>
                <Section title="Jobs">
                  <Rows
                    items={[...o.running, ...o.failed].map((j, i) => ({
                      id: `${j.id}-${i}`,
                      label: j.kind,
                      sub: j.subject ?? "",
                      end: i < o.running.length ? <Badge tone="info">running</Badge> : <Badge tone="danger">failed</Badge>,
                      onOpen: () => openJob(j),
                    }))}
                  />
                </Section>
              </Show>
              <Show when={o.unread > 0}>
                <div class="sp-muted">You have {o.unread} unread notifications.</div>
              </Show>
            </>
          )}
        </Loading>
        <Show when={hub && ctx.api.has("rookery.settings")}>
          <Section
            title="Name"
            sub='What Sparrow calls this hub in place of "Sparrow"'
            end={
              <Button size="sm" onClick={() => void hub?.rename()}>
                Rename
              </Button>
            }
          >
            <div class={hub?.name() ? undefined : "sp-muted"}>{hub?.name() || "Not named"}</div>
          </Section>
        </Show>
      </Page>
    )
  }
}
