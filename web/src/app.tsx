// What the console adds to the hub's UI: its places, the views of its refs, and commands. Every id is under the
// module's namespace, its facet's name (spec/ui.md 1.2).

import type { Ui } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import type { Api } from "./api"
import { avatarUrl } from "./avatar"
import type { CodeModule } from "./code/api"
import type { CollabModule, EditorModule } from "./editor/api"
import { accessPlace, groupView } from "./views/access"
import { type Caps, type Ctx, kinds } from "./views/common"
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
import { hostServicesView, servicesPlace, servicesStore, serviceViews } from "./views/services"
import { sessionView } from "./views/session"
import { SettingsPage, showAppLevel } from "./views/settings"
import { hostVolumesView } from "./views/volumes"

/** The ids of the console's places under a namespace. */
export const placeIds = (ns: string) => ({
  overview: `${ns}.overview`,
  hosts: `${ns}.hosts`,
  machines: `${ns}.machines`,
  projects: `${ns}.projects`,
  services: `${ns}.services`,
  provisioners: `${ns}.provisioners`,
  mesh: `${ns}.mesh`,
  people: `${ns}.people`,
  activity: `${ns}.activity`,
  settings: `${ns}.settings`,
  plugins: `${ns}.plugins`,
  // Older ids, which links may still name.
  infrastructure: `${ns}.services`,
  access: `${ns}.people`,
  jobs: `${ns}.activity`,
  audit: `${ns}.activity`,
})

type PlaceSpec = Parameters<Ui["place"]>[0]
/** Sparrow's own screens a place can extend (spec/ui.md 5.6). */
type Screen = "overview" | "nodes" | "access" | "settings"
/**
 * A place that belongs to one of Sparrow's own screens, or is listed with them: Rookery adds to what Sparrow has
 * rather than beside it. A kit without these fields lists the place as an app.
 */
const extending = (p: PlaceSpec, ext: { extends?: Screen; section?: "apps" | "manage" }) => ({ ...p, ...ext }) as PlaceSpec

export const GROUP = "Rookery"

/** Registers the console on a UI handle. Everything goes when the handle is disposed; the result stops the watches. */
export function registerConsole(
  ui: Ui,
  api: Api,
  ns: string,
  nameHub?: (name: string) => void,
  caps?: Caps,
  editor?: () => Promise<EditorModule>,
  collab?: () => Promise<CollabModule>,
  code?: () => Promise<CodeModule>,
): () => void {
  const ctx: Ctx = { api, ui, ns, caps, editor, collab, code }
  const ids = placeIds(ns)
  const k = kinds(ns)
  const hosts = hostsStore(ctx)

  const name = hubName(ctx, nameHub)
  // Rookery's overview is a tab of the hub's overview.
  ui.place(
    extending(
      {
        id: ids.overview,
        label: "Rookery",
        icon: "home",
        group: GROUP,
        order: 1,
        view: overviewPlace(ctx, ids, name),
        actions: () => (api.has("rookery.settings") ? [{ label: "Name this hub", run: () => void name.rename() }] : []),
      },
      { extends: "overview" },
    ),
  )
  // Hosts and the infrastructure they run are tabs of Nodes & peers.
  const hp = hostsPlace(ctx, hosts)
  ui.place(
    extending(
      {
        id: ids.hosts,
        label: "Hosts",
        icon: "nodes",
        group: GROUP,
        order: 1,
        view: hp.view,
        layer: hp.layer,
        actions: hp.actions,
        noun: "host",
        enters: true,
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
      },
      { extends: "nodes" },
    ),
  )
  const services = servicesStore(ctx)
  if (api.has("rookery.services"))
    ui.place(
      extending(
        {
          id: ids.services,
          label: "Services",
          icon: "box",
          group: GROUP,
          order: 2,
          view: servicesPlace(ctx, services),
          noun: "service",
          enters: true,
          count: () => services.list()?.length,
          records: () =>
            (services.list() ?? []).map((v) => ({
              id: v.id,
              label: v.name,
              icon: "box",
              meta: v.state,
              ref: { kind: k.service, id: v.id, label: v.name },
            })),
        },
        { extends: "nodes" },
      ),
    )
  const infra: [string, string, string, string, () => JSX.Element][] = [
    [ids.provisioners, "Provisioners", "server", "rookery.provisioners", provisionersPlace(ctx)],
    [ids.mesh, "Mesh", "nodes", "rookery.mesh", meshPlace(ctx)],
  ]
  infra.forEach(([id, label, icon, facet, view], i) => {
    if (api.has(facet)) ui.place(extending({ id, label, icon, group: GROUP, order: 3 + i, view }, { extends: "nodes" }))
  })
  const mp = machinesPlace(ctx)
  ui.place({
    id: ids.machines,
    label: "Machines",
    icon: "overview",
    group: GROUP,
    order: 2,
    noun: "machine",
    enters: true,
    ...mp,
  })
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
    noun: "project",
    enters: true,
  })
  // People and Activity are each several screens, which the shell draws as the place's lenses (spec/ui.md 5.9).
  const users = () => api.has("rookery.users")
  ui.place({
    id: ids.people,
    label: "People",
    icon: "users",
    group: GROUP,
    order: 5,
    views: [
      { id: `${ids.people}.people`, label: "People", icon: "users", render: accessPlace(ctx, "people") },
      { id: `${ids.people}.groups`, label: "Groups", icon: "users", when: users, render: accessPlace(ctx, "groups") },
      { id: `${ids.people}.grants`, label: "Grants", icon: "key", when: users, render: accessPlace(ctx, "grants") },
      { id: `${ids.people}.you`, label: "You", icon: "user", when: users, render: () => MeView({ ctx }) },
    ],
  })
  // What happened is listed with the hub's own screens.
  ui.place(
    extending(
      {
        id: ids.activity,
        label: "Activity",
        icon: "activity",
        group: GROUP,
        order: 6,
        views: [
          { id: `${ids.activity}.jobs`, label: "Jobs", icon: "zap", render: jobsPlace(ctx) },
          {
            id: `${ids.activity}.audit`,
            label: "Audit",
            icon: "shield",
            when: () => api.has("rookery.audit"),
            render: auditPlace(ctx),
          },
        ],
      },
      { section: "manage" },
    ),
  )
  // The hub's settings and plugins come first in Settings, before the client's own page.
  ui.place(
    extending(
      { id: ids.settings, label: "Settings", icon: "sliders", group: GROUP, order: -2, view: () => SettingsPage({ ctx }) },
      { extends: "settings" },
    ),
  )
  ui.place(
    extending(
      { id: ids.plugins, label: "Plugins", icon: "box", group: GROUP, order: -1, view: pluginsPlace(ctx) },
      { extends: "settings" },
    ),
  )

  // The client's own settings page points here, where they show as the app's level (spec/ui.md 5.5). Only the
  // hub's own Rookery offers it, as only it names the hub.
  const appView =
    nameHub && caps && api.has("rookery.settings")
      ? caps.provide("sparrow.app.settings.view", () => {
          showAppLevel()
          ui.nav.go(ids.settings)
        })
      : undefined

  // The shell shows the person by name (spec/ui.md 5.7). Only the hub's own Rookery describes them: one linked in
  // through a peer serves people of its own.
  let described: (() => void) | undefined
  let asked = 0
  const describeMe =
    nameHub && caps && api.has("rookery.users")
      ? () => {
          const n = ++asked
          api.users
            .me()
            .then(async ({ user: u }) => {
              const avatar = u.avatar ? await avatarUrl(api, u.avatar) : undefined
              if (n !== asked) return
              described?.()
              described = caps.provide("sparrow.hub.user", {
                principal: u.principal,
                name: u.name || undefined,
                handle: u.handle || undefined,
                avatar,
              })
            })
            .catch(() => {})
        }
      : undefined
  ctx.describeMe = describeMe
  describeMe?.()
  // The console can start before the hub answers, so it asks again when the connection comes back.
  const unwatchMe = describeMe ? api.rpc.onChange(describeMe) : undefined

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
    ["settings", "Settings", "sliders", hv.HostSettings],
  ] as const
  // The desktop is one big thing; the other views keep the immersive renderer's reading column.
  const fills = new Set(["desktop"])
  host.forEach(([id, label, icon, render], order) => {
    ui.view({ id: `${ns}.host.${id}`, for: k.host, label, icon, order, fill: fills.has(id), render })
  })
  // A host's twelve views under three lenses: using it, running what is on it, and setting it up.
  const hostLens = (id: string, label: string, icon: string, hue: string, order: number, views: string[]) =>
    ui.lens({ id: `${ns}.host.lens.${id}`, for: k.host, label, icon, hue, order, views: views.map((v) => `${ns}.host.${v}`) })
  hostLens("use", "Use", "monitor", "sky", 0, ["overview", "sessions", "files", "desktop"])
  hostLens("run", "Run", "zap", "teal", 1, ["services", "volumes", "units", "logs", "actions"])
  hostLens("setup", "Set up", "sliders", "amber", 2, ["profile", "access", "settings"])
  // Folders drill in under a host's Files; a file is a segment of its own, and a unit opens in a panel beside the list.
  ui.view({ id: `${ns}.folder.files`, for: k.folder, label: "Files", icon: "folder", render: hv.FolderFiles })
  ui.view({ id: `${ns}.file.edit`, for: k.file, label: "File", icon: "file-text", fill: true, render: hv.FileView })
  ui.panel({ id: `${ns}.file`, label: "File", icon: "file-text", render: hv.FilePanel })
  ui.panel({ id: `${ns}.unit`, label: "Unit", icon: "list", render: hv.UnitPanel })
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

  // The hosts list feeds the place's count and records even before the place is opened.
  if (api.has("rookery.hosts")) void hosts.reload()
  if (api.has("rookery.spaces")) pp.reload()
  if (api.has("rookery.services")) void services.reload()
  return () => {
    hosts.stop()
    pp.stop()
    appView?.()
    unwatchMe?.()
    asked++
    described?.()
  }
}
