// What the console adds to the hub's UI: its places, the views of its refs, and commands. Every id is under the
// module's namespace, its facet's name (spec/ui.md 1.2).

import type { Ui } from "@aiviarium/sparrow-client/ui"
import type { Api } from "./api"
import { accessPlace, groupView } from "./views/access"
import { type Caps, type Ctx, chooseTab, kinds, tabbed } from "./views/common"
import { hostViews } from "./views/host"
import { hostsPlace, hostsStore } from "./views/hosts"
import { hubName } from "./views/hubname"
import { auditPlace, jobsPlace, jobView } from "./views/jobs"
import { machinesPlace, provisionersPlace } from "./views/machines"
import { MeView } from "./views/me"
import { meshPlace } from "./views/mesh"
import { overviewPlace } from "./views/overview"
import { pluginsPlace, pluginView } from "./views/plugins"
import { profileView } from "./views/profile"
import { projectsPlace } from "./views/projects"
import { remoteDesktopView } from "./views/remotedesktop"
import { hostServicesView, servicesPlace, serviceViews } from "./views/services"
import { sessionView } from "./views/session"
import { SettingsPage, showAppLevel } from "./views/settings"
import { hostVolumesView } from "./views/volumes"

/** The ids of the console's places under a namespace. */
export const placeIds = (ns: string) => ({
  overview: `${ns}.overview`,
  hosts: `${ns}.hosts`,
  machines: `${ns}.machines`,
  projects: `${ns}.projects`,
  infrastructure: `${ns}.infrastructure`,
  people: `${ns}.people`,
  activity: `${ns}.activity`,
  settings: `${ns}.settings`,
  // Older ids, which links may still name: each is now a tab of the places above.
  services: `${ns}.infrastructure`,
  provisioners: `${ns}.infrastructure`,
  mesh: `${ns}.infrastructure`,
  plugins: `${ns}.settings`,
  access: `${ns}.people`,
  jobs: `${ns}.activity`,
  audit: `${ns}.activity`,
})

export const GROUP = "Rookery"

/** Registers the console on a UI handle. Everything goes when the handle is disposed; the result stops the watches. */
export function registerConsole(ui: Ui, api: Api, ns: string, nameHub?: (name: string) => void, caps?: Caps): () => void {
  const ctx: Ctx = { api, ui, ns, caps }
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
  ui.place({ id: ids.machines, label: "Machines", icon: "overview", group: GROUP, order: 2, ...mp })
  const pp = projectsPlace(ctx)
  ui.place({
    id: ids.projects,
    label: "Projects",
    icon: "folder",
    group: GROUP,
    order: 3,
    view: pp.view,
    layer: pp.layer,
    actions: pp.actions,
    records: pp.records,
    count: pp.count,
  })
  // The rest are places of several screens each, so the hub lists a handful of apps and not one per list.
  ui.place({
    id: ids.infrastructure,
    label: "Infrastructure",
    icon: "server",
    group: GROUP,
    order: 4,
    view: tabbed(ids.infrastructure, [
      { id: "services", label: "Services", hidden: () => !api.has("rookery.services"), view: servicesPlace(ctx) },
      { id: "provisioners", label: "Provisioners", hidden: () => !api.has("rookery.provisioners"), view: provisionersPlace(ctx) },
      { id: "mesh", label: "Mesh", hidden: () => !api.has("rookery.mesh"), view: meshPlace(ctx) },
    ]),
  })
  ui.place({
    id: ids.people,
    label: "People",
    icon: "users",
    group: GROUP,
    order: 5,
    view: tabbed(ids.people, [
      { id: "people", label: "People", view: accessPlace(ctx, "people") },
      { id: "groups", label: "Groups", view: accessPlace(ctx, "groups") },
      { id: "grants", label: "Grants", view: accessPlace(ctx, "grants") },
      { id: "you", label: "You", view: () => MeView({ ctx }) },
    ]),
  })
  ui.place({
    id: ids.activity,
    label: "Activity",
    icon: "activity",
    group: GROUP,
    order: 6,
    view: tabbed(ids.activity, [
      { id: "jobs", label: "Jobs", view: jobsPlace(ctx) },
      { id: "audit", label: "Audit", view: auditPlace(ctx) },
    ]),
  })
  ui.place({
    id: ids.settings,
    label: "Settings",
    icon: "sliders",
    group: GROUP,
    order: 7,
    view: tabbed(ids.settings, [
      { id: "settings", label: "Settings", view: () => SettingsPage({ ctx }) },
      { id: "plugins", label: "Plugins", view: pluginsPlace(ctx) },
    ]),
  })

  // The client's own settings page points here, where they show as the app's level (spec/ui.md 5.5). Only the
  // hub's own Rookery offers it, as only it names the hub.
  const appView =
    nameHub && caps && api.has("rookery.settings")
      ? caps.provide("sparrow.app.settings.view", () => {
          showAppLevel()
          chooseTab(ids.settings, "settings")
          ui.nav.go(ids.settings)
        })
      : undefined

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
  const space = [
    ["overview", "Overview", "activity", pp.views.SpaceOverview],
    ["members", "Members", "key", pp.views.SpaceMembers],
    ["settings", "Settings", "sliders", pp.views.SpaceSettings],
  ] as const
  space.forEach(([id, label, icon, render], order) => {
    ui.view({ id: `${ns}.space.${id}`, for: k.space, label, icon, order, render })
  })

  const go = (id: string, label: string, place: string) =>
    ui.command({ id: `${ns}.go.${id}`, label: `Rookery: ${label}`, group: GROUP, run: () => ui.nav.go(place) })
  go("hosts", "hosts", ids.hosts)
  go("machines", "machines", ids.machines)
  go("projects", "projects", ids.projects)
  go("infrastructure", "services, provisioners and the mesh", ids.infrastructure)
  go("people", "people and access", ids.people)
  go("activity", "jobs and audit", ids.activity)
  go("settings", "settings and plugins", ids.settings)

  // The hosts list feeds the place's count and records even before the place is opened.
  if (api.has("rookery.hosts")) void hosts.reload()
  if (api.has("rookery.spaces")) pp.reload()
  return () => {
    hosts.stop()
    pp.stop()
    appView?.()
  }
}
