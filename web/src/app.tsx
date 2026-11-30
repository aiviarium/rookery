// What the console adds to the hub's UI: its places, the views of its refs, and commands. Every id is under the
// module's namespace, its facet's name (spec/ui.md 1.2).

import type { Ui } from "@aiviarium/sparrow-client/ui"
import type { Api } from "./api"
import { accessPlace, groupView } from "./views/access"
import { type Ctx, kinds } from "./views/common"
import { hostViews } from "./views/host"
import { hostsPlace, hostsStore } from "./views/hosts"
import { hubName } from "./views/hubname"
import { auditPlace, jobsPlace, jobView } from "./views/jobs"
import { machinesPlace, provisionersPlace } from "./views/machines"
import { meshPlace } from "./views/mesh"
import { overviewPlace } from "./views/overview"
import { pluginsPlace, pluginView } from "./views/plugins"
import { profileView } from "./views/profile"
import { remoteDesktopView } from "./views/remotedesktop"
import { hostServicesView, servicesPlace, serviceViews } from "./views/services"
import { sessionView } from "./views/session"
import { hostVolumesView } from "./views/volumes"

/** The ids of the console's places under a namespace. */
export const placeIds = (ns: string) => ({
  overview: `${ns}.overview`,
  hosts: `${ns}.hosts`,
  machines: `${ns}.machines`,
  services: `${ns}.services`,
  provisioners: `${ns}.provisioners`,
  plugins: `${ns}.plugins`,
  access: `${ns}.access`,
  mesh: `${ns}.mesh`,
  jobs: `${ns}.jobs`,
  audit: `${ns}.audit`,
})

export const GROUP = "Rookery"

/** Registers the console on a UI handle. Everything goes when the handle is disposed; the result stops the watches. */
export function registerConsole(ui: Ui, api: Api, ns: string, nameHub?: (name: string) => void): () => void {
  const ctx: Ctx = { api, ui, ns }
  const ids = placeIds(ns)
  const k = kinds(ns)
  const hosts = hostsStore(ctx)

  const name = hubName(ctx, nameHub)
  ui.place({
    id: ids.overview,
    label: "Rookery",
    icon: "home",
    group: GROUP,
    order: 0,
    view: overviewPlace(ctx, ids, name),
    actions: () => (api.has("rookery.settings") ? [{ label: "Name this hub", run: () => void name.rename() }] : []),
  })
  const hp = hostsPlace(ctx, hosts)
  ui.place({
    id: ids.hosts,
    label: "Hosts",
    icon: "nodes",
    group: GROUP,
    order: 1,
    view: hp.view,
    layer: hp.layer,
    actions: hp.actions,
    count: () => hosts.value()?.length,
    records: () =>
      (hosts.value() ?? []).map((h) => ({
        id: h.id,
        label: h.name,
        icon: "nodes",
        tone: h.state === "online" ? "ok" : h.state === "pending" ? "neutral" : "danger",
        meta: h.state,
        ref: { kind: k.host, id: h.id, label: h.name },
        menu: hp.menu(h),
      })),
  })
  const mp = machinesPlace(ctx)
  ui.place({ id: ids.machines, label: "Machines", icon: "overview", group: GROUP, order: 1.5, ...mp })
  ui.place({ id: ids.services, label: "Services", icon: "copy", group: GROUP, order: 1.55, view: servicesPlace(ctx) })
  ui.place({
    id: ids.provisioners,
    label: "Provisioners",
    icon: "chevrons",
    group: GROUP,
    order: 1.6,
    view: provisionersPlace(ctx),
  })
  ui.place({ id: ids.plugins, label: "Plugins", icon: "sliders", group: GROUP, order: 2, view: pluginsPlace(ctx) })
  ui.place({ id: ids.access, label: "Access", icon: "key", group: GROUP, order: 3, view: accessPlace(ctx) })
  ui.place({ id: ids.mesh, label: "Mesh", icon: "link", group: GROUP, order: 4, view: meshPlace(ctx) })
  ui.place({ id: ids.jobs, label: "Jobs", icon: "refresh", group: GROUP, order: 5, view: jobsPlace(ctx) })
  ui.place({ id: ids.audit, label: "Audit", icon: "shield", group: GROUP, order: 6, view: auditPlace(ctx) })

  const hv = hostViews(ctx, ids)
  const host = [
    ["overview", "Overview", "activity", hv.HostOverview],
    ["actions", "Actions", "zap", hv.HostActions],
    ["profile", "Profile", "sliders", profileView(ctx)],
    ["sessions", "Sessions", "terminal", hv.HostSessions],
    ["files", "Files", "folder", hv.HostFiles],
    ["desktop", "Remote desktop", "monitor", remoteDesktopView(ctx)],
    ["services", "Services", "box", hostServicesView(ctx)],
    ["volumes", "Volumes", "database", hostVolumesView(ctx)],
    ["units", "Units", "list", hv.HostUnits],
    ["logs", "Logs", "file", hv.HostLogs],
    ["access", "Access", "key", hv.HostAccess],
  ] as const
  // The desktop is one big thing; the other views keep the immersive renderer's reading column.
  const fills = new Set(["desktop"])
  host.forEach(([id, label, icon, render], order) => {
    ui.view({ id: `${ns}.host.${id}`, for: k.host, label, icon, order, fill: fills.has(id), render })
  })
  const sv = serviceViews(ctx, ids)
  const service = [
    ["overview", "Overview", "activity", sv.ServiceOverview],
    ["settings", "Settings", "sliders", sv.ServiceSettings],
    ["revisions", "Revisions", "refresh", sv.ServiceRevisions],
    ["logs", "Logs", "file", sv.ServiceLogs],
    ["terminal", "Terminal", "terminal", sv.ServiceTerminal],
  ] as const
  service.forEach(([id, label, icon, render], order) => {
    ui.view({ id: `${ns}.service.${id}`, for: k.service, label, icon, order, fill: id === "terminal", render })
  })
  ui.view({ id: `${ns}.session.terminal`, for: k.session, label: "Session", fill: true, render: sessionView(ctx) })
  ui.view({ id: `${ns}.job.detail`, for: k.job, label: "Job", render: jobView(ctx) })
  ui.view({ id: `${ns}.group.members`, for: k.group, label: "Members", render: groupView(ctx) })
  ui.view({ id: `${ns}.plugin.detail`, for: k.plugin, label: "Plugin", render: pluginView(ctx) })

  ui.command({ id: `${ns}.go.hosts`, label: "Rookery: hosts", group: GROUP, run: () => ui.nav.go(ids.hosts) })
  ui.command({ id: `${ns}.go.access`, label: "Rookery: access", group: GROUP, run: () => ui.nav.go(ids.access) })
  ui.command({ id: `${ns}.go.machines`, label: "Rookery: machines", group: GROUP, run: () => ui.nav.go(ids.machines) })
  ui.command({ id: `${ns}.go.services`, label: "Rookery: services", group: GROUP, run: () => ui.nav.go(ids.services) })
  ui.command({ id: `${ns}.go.plugins`, label: "Rookery: plugins", group: GROUP, run: () => ui.nav.go(ids.plugins) })

  // The hosts list feeds the place's count and records even before the place is opened.
  if (api.has("rookery.hosts")) void hosts.reload()
  return () => hosts.stop()
}
