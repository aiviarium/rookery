import { afterEach, expect, describe as group, test } from "bun:test"
import { root } from "@aiviarium/sparrow-client/ui"
import { flush } from "solid-js"
import { Api } from "../src/api"
import { registerConsole } from "../src/app"
import { accessPlace, GrantsEditor } from "../src/views/access"
import { Definition, Permissions } from "../src/views/definition"
import { hostViews } from "../src/views/host"
import { hostsPlace, hostsStore } from "../src/views/hosts"
import { auditPlace, jobsPlace } from "../src/views/jobs"
import { machinesPlace, provisionersPlace } from "../src/views/machines"
import { meshPlace } from "../src/views/mesh"
import { FacetMethods } from "../src/views/methods"
import { overviewPlace } from "../src/views/overview"
import { pluginsPlace, pluginView } from "../src/views/plugins"
import { profileView } from "../src/views/profile"
import { HostTerminals, ProcessOutput } from "../src/views/session"
import { FakeRpc, HOST_HEX, HOST_ID, hostFilesAsSchema, PROV_FACET } from "./fake"
import {
  button,
  type Drawn,
  draw,
  fakeHost,
  fill,
  isOn,
  menuItem,
  NS,
  namedSwitch,
  placed,
  testUi,
  text,
  toggle,
  until,
} from "./render"

let drawn: Drawn[] = []
const keep = (d: Drawn) => {
  drawn.push(d)
  return d
}
afterEach(() => {
  for (const d of drawn) d.dispose()
  drawn = []
  document.body.innerHTML = ""
})

const places = { hosts: `${NS}.hosts`, jobs: `${NS}.jobs` }

function submit(scope: ParentNode, label?: string) {
  const forms = [...scope.querySelectorAll("form")]
  const form = label ? forms.find((f) => text(f).includes(label)) : forms.at(-1)
  if (!form) throw new Error(`no form${label ? ` with ${label}` : ""}`)
  form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }))
}

group("registration", () => {
  test("places, views and commands under the module's namespace", () => {
    const h = fakeHost()
    const { ui, dispose } = testUi()
    registerConsole(ui, new Api(new FakeRpc()), NS)
    const placeIds = root.contributions.places.list().map((p) => p.id)
    expect(placeIds).toEqual(
      expect.arrayContaining(
        ["overview", "hosts", "machines", "projects", "people", "activity", "settings", "plugins"].map((x) => `${NS}.${x}`),
      ),
    )
    const viewIds = root.contributions.views.list().map((v) => v.id)
    expect(viewIds).toContain(`${NS}.host.sessions`)
    expect(viewIds).toContain(`${NS}.session.terminal`)
    expect(viewIds).toContain(`${NS}.space.settings`)
    // Services, provisioners and the mesh come with their facets.
    expect(placeIds.filter((p) => ![`${NS}.services`, `${NS}.provisioners`, `${NS}.mesh`].includes(p))).toHaveLength(8)
    for (const v of root.contributions.views.list()) expect(v.for.startsWith(`${NS}.`)).toBe(true)
    h.dispose()
    dispose()
  })
  test("the nav model: root lenses, scopes, a host's lenses, panels, and no commands to go to places", () => {
    const { ui, dispose: h } = testUi()
    registerConsole(ui, new Api(new FakeRpc()), NS)
    const place = (id: string) => root.contributions.places.list().find((p) => p.id === `${NS}.${id}`)!
    // People and Activity are several screens, which the shell draws as the root's lenses.
    expect(place("people").view).toBeUndefined()
    expect(place("people").views!.map((v) => v.label)).toEqual(["People", "Groups", "Grants", "You"])
    expect(place("activity").views!.map((v) => v.label)).toEqual(["Jobs", "Audit"])
    // A host, a machine and a project are places to be in.
    for (const id of ["hosts", "machines", "projects"]) expect(place(id).enters).toBe(true)
    // Every host view is in one of its three lenses.
    const lenses = root.contributions.lenses.list().filter((l) => l.for === `${NS}.host`)
    expect(lenses.map((l) => l.label)).toEqual(["Use", "Run", "Set up"])
    const hostViews = root.contributions.views
      .list()
      .filter((v) => v.for === `${NS}.host`)
      .map((v) => v.id)
    expect(lenses.flatMap((l) => l.views).sort()).toEqual([...hostViews].sort())
    expect(root.contributions.views.list().some((v) => v.for === `${NS}.folder`)).toBe(true)
    expect(root.contributions.panels.list().map((p) => p.id)).toEqual(expect.arrayContaining([`${NS}.file`, `${NS}.unit`]))
    // The palette lists places already.
    expect(root.contributions.commands.list().filter((c) => c.id.startsWith(`${NS}.go.`))).toEqual([])
    h()
  })
  test("a module may not register outside its namespace", () => {
    const { ui } = testUi()
    expect(() => registerConsole(ui, new Api(new FakeRpc()), "rookery.other")).toThrow()
  })
})

group("overview", () => {
  test("counts and failed jobs", async () => {
    const d = keep(draw((c) => overviewPlace(c, places)))
    await until(() => text(d.el).includes("web-1"), "the host")
    expect(text(d.el)).toContain("host.apply")
    expect(text(d.el)).toContain("Failed today")
  })
  test("says so without rookery.console", async () => {
    const d = keep(draw((c) => overviewPlace(c, places), {}, new FakeRpc(undefined, ["rookery.hosts"])))
    expect(text(d.el)).toContain("not available")
  })
})

group("hosts", () => {
  test("lists hosts", async () => {
    const d = keep(draw((c) => placed(hostsPlace(c, hostsStore(c)))))
    await until(() => text(d.el).includes("web-1"), "the host list")
    expect(text(d.el)).toContain("online")
    expect(() => button(d.el, "Add host")).not.toThrow()
  })

  test("shows rookeryd out of date, updates all, and turns updating as hosts link off", async () => {
    const fake = new FakeRpc()
    Object.assign(fake.w.hosts[0]!, { version: "1.0.0", behind: true })
    const d = keep(draw((c) => placed(hostsPlace(c, hostsStore(c))), {}, fake))
    await until(() => text(d.el).includes("out of date"), "rookeryd out of date")
    expect(text(d.el)).toContain("1.0.0")
    await until(() => text(d.el).includes("Auto-update: on"), "the auto-update switch")
    button(d.el, "Update all").click()
    await until(() => fake.called("Actions.updateRookeryd").length === 1, "the update")
    expect(fake.called("Actions.updateRookeryd")[0]?.input).toMatchObject({ hosts: [], force: false })
    button(d.el, "Auto-update: on").click()
    await until(() => text(d.el).includes("Auto-update: off"), "auto-update off")
    expect(fake.called("Release.setAutoUpdate")[0]?.input).toBe(false)
  })
})

group("access", () => {
  test("people and groups", async () => {
    const d = keep(draw((c) => accessPlace(c)))
    await until(() => text(d.el).includes("Ada") && text(d.el).includes("ops"), "people and groups")
    expect(text(d.el)).toContain("built in")
  })
  test("people from the identity provider", async () => {
    const d = keep(draw((c) => accessPlace(c)))
    await until(() => text(d.el).includes("eve@example.com"), "the accounts")
    expect(text(d.el)).toContain("Zitadel")
    expect(text(d.el)).toContain("invited")
    expect(text(d.el)).toContain("ada@example.com")
    expect(() => button(d.el, "Add person")).not.toThrow()
  })
  test("people with another OIDC provider", async () => {
    const fake = new FakeRpc()
    fake.w.accounts = null
    const d = keep(draw((c) => accessPlace(c), {}, fake))
    await until(() => text(d.el).includes("Ada"), "the people")
    expect(text(d.el)).toContain("managed at your OIDC provider")
    expect(text(d.el)).not.toContain("Add person")
  })
  test("grants on a host", async () => {
    const fake = new FakeRpc()
    const resource = `host://${HOST_HEX}`
    const d = keep(draw((c) => () => <GrantsEditor ctx={c} resource={resource} />, {}, fake))
    await until(() => text(d.el).includes("No grants"), "the empty grants")
    button(d.el, "Grant").click()
    await until(() => !!document.body.querySelector(".sp-dialog form"), "the grant dialog")
    fill(document.body.querySelector(".sp-dialog") as Element, "Who", "mo")
    submit(document.body.querySelector(".sp-dialog") as Element)
    await until(() => fake.w.grants.length === 1, "the grant")
    expect(fake.w.grants[0]).toMatchObject({ resource, principal: "user:mo", level: "use" })
    await until(() => text(d.el).includes("Mo"), "the grant listed")
  })
})

group("mesh", () => {
  test("members", async () => {
    const d = keep(draw((c) => meshPlace(c)))
    await until(() => text(d.el).includes("10.42.0.2"), "the member")
    expect(text(d.el)).toContain("10.42.0.0/16")
    expect(() => button(d.el, "Invite a machine")).not.toThrow()
  })
})

group("jobs and audit", () => {
  test("jobs with their state", async () => {
    const d = keep(draw((c) => jobsPlace(c)))
    await until(() => text(d.el).includes("host.apply"), "the job")
    expect(text(d.el)).toContain("failed")
  })
  test("the audit record", async () => {
    const d = keep(draw((c) => auditPlace(c)))
    await until(() => text(d.el).includes("rookery.hosts.invite"), "the entry")
  })
})

group("machines", () => {
  test("making a machine asks where it runs when more than one host offers provisioners, then how", async () => {
    const fake = new FakeRpc()
    const other = "1a2b3c4d-0000-4000-8000-00000000d001"
    fake.w.hosts.push({ ...fake.w.hosts[0]!, id: other, name: "db-1", facet: `host.${other.replace(/-/g, "")}` })
    const facet = `host.${other.replace(/-/g, "")}.prov.docker.container`
    fake.w.provisioners.push({
      ...fake.w.provisioners[0]!,
      facet,
      node: other,
      type: "docker/container",
      label: "Docker containers",
    })
    fake.w.schemas[facet] = fake.w.schemas[PROV_FACET]!
    fake.facetNames.push(facet)
    const d = keep(draw((c) => placed(machinesPlace(c)), {}, fake))
    await until(() => text(d.el).includes("ct-1"), "the machines")
    button(d.el, "Make a machine").click()
    const flow = () => document.body.querySelector(".sp-flow") as HTMLElement
    await until(() => !!flow() && text(flow()).includes("db-1") && text(flow()).includes("web-1"), "the hosts")
    expect(text(flow())).toContain("Where should it run?")
    ;([...flow().querySelectorAll(".sp-flow__choice")].find((b) => text(b).includes("db-1")) as HTMLElement).click()
    await until(() => text(flow()).includes("How should it run on db-1?"), "the provisioner step")
    expect(text(flow())).toContain("Docker containers")
    expect(text(flow())).not.toContain("Incus containers")
  })

  test("making a machine reads the provisioners again, for a place made before the hub said what it offers", async () => {
    const fake = new FakeRpc()
    const all = [...fake.facetNames]
    fake.facetNames = all.filter((n) => n !== "rookery.provisioners")
    const d = keep(draw((c) => placed(machinesPlace(c)), {}, fake))
    // The place's first reads are done before the hub's facets arrive.
    await new Promise((r) => setTimeout(r, 20))
    fake.facetNames = all
    await until(() => text(d.el).includes("ct-1"), "the machines")
    button(d.el, "Make a machine").click()
    const flow = () => document.body.querySelector(".sp-flow") as HTMLElement
    await until(() => !!flow() && text(flow()).includes("Incus containers"), "the provisioners")
    expect(text(flow())).not.toContain("No provisioners")
  })

  test("the machines, and making one in its flow: provisioner, arguments, name, features, review", async () => {
    const fake = new FakeRpc()
    // A VM can host machines of its own, so it is the provisioner that offers a nest.
    const vm = `host.${HOST_HEX}.prov.incus.vm`
    fake.w.provisioners.push({ ...fake.w.provisioners[0]!, facet: vm, type: "incus/vm", label: "Incus VMs", machines: 0 })
    fake.w.schemas[vm] = fake.w.schemas[PROV_FACET]!
    fake.facetNames.push(vm)
    const d = keep(draw((c) => placed(machinesPlace(c)), {}, fake))
    await until(
      () => text(d.el).includes("ct-1") && text(d.el).includes("Incus containers (incus/container)"),
      "the machine and its provisioner",
    )
    expect(text(d.el)).toContain("10.77.0.5")
    button(d.el, "Make a machine").click()
    const flow = () => document.body.querySelector(".sp-flow") as HTMLElement
    await until(() => !!flow() && text(flow()).includes("Incus VMs"), "the provisioners")
    ;([...flow().querySelectorAll(".sp-flow__choice")].find((b) => text(b).includes("Incus VMs")) as HTMLElement).click()
    await until(() => text(flow()).includes("Image"), "the provisioner's arguments")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Name it"), "the name step")
    // A bad name is caught here, not by the server.
    expect((flow().querySelector("#make-machine-name") as HTMLInputElement).value).toMatch(/^[a-z]+-[a-z]+$/)
    fill(flow(), "Name", "-bad")
    flush()
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("not starting with -"), "the name's problem")
    fill(flow(), "Name", "ct-2")
    ;([...flow().querySelectorAll(".sp-flow__choice")].find((b) => text(b).startsWith("Nest")) as HTMLElement).click()
    flush()
    button(flow(), "Next").click()
    await until(() => !!namedSwitch(flow(), "Use Incus backups"), "the feature picker")
    // A feature brings what it needs before it.
    toggle(flow(), "Use Incus backups")
    await until(() => text(flow()).includes("Storage driver"), "incus/server's settings, added for the backups")
    expect(isOn(namedSwitch(flow(), "Use Incus server"))).toBe(true)
    fill(flow(), "Pool size", "5")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("at least 10 GB"), "the check's problem")
    fill(flow(), "Pool size", "40")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Make it?"), "the review")
    expect(text(flow())).toContain("Incus server, Incus backups")
    button(flow(), "Make it").click()
    await until(() => fake.w.machines.length === 2, "the machine made")
    expect(fake.called("Machines.create")[0]?.input).toMatchObject({
      name: "ct-2",
      provisioner: vm,
      arguments: { image: { variant: "text", value: "rookery-machine" } },
      host: {
        name: "ct-2",
        type: "nest",
        featureUses: [
          { feature: "incus/server", config: { pool_size: { variant: "int", value: 40 } } },
          { feature: "incus/backup", config: {} },
        ],
      },
    })
    await until(() => text(flow()).includes("ct-2 is ready"), "the machine online")
    expect(() => button(flow(), "Open its host")).not.toThrow()
    button(flow(), "Close").click()
    flush()
    expect(document.body.querySelector(".sp-flow")).toBeNull()
  })
  test("a container's host is a workstation, managed or none, never a nest", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => placed(machinesPlace(c)), {}, fake))
    await until(() => text(d.el).includes("ct-1"), "the machines")
    button(d.el, "Make a machine").click()
    const flow = () => document.body.querySelector(".sp-flow") as HTMLElement
    await until(() => !!flow() && text(flow()).includes("Incus containers"), "the provisioners")
    ;(flow().querySelector(".sp-flow__choice") as HTMLButtonElement).click()
    await until(() => text(flow()).includes("Image"), "the arguments")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Name it"), "the name step")
    const choices = () => [...flow().querySelectorAll(".sp-flow__choice")] as HTMLElement[]
    expect(choices().map((c) => c.querySelector(".sp-flow__choice-title")?.textContent)).toEqual([
      "Workstation",
      "Managed",
      "None",
    ])
    // A workstation is the default.
    expect(choices()[0]!.getAttribute("aria-pressed")).toBe("true")
    fill(flow(), "Name", "ct-3")
    choices()[1]!.click()
    flush()
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Make it?"), "the review, with no features for a managed host")
    button(flow(), "Make it").click()
    await until(() => fake.called("Machines.create").length === 1, "the machine made")
    expect(fake.called("Machines.create")[0]?.input).toMatchObject({ host: { name: "ct-3", type: "managed", featureUses: [] } })
  })
  test("Esc leaves the flow", async () => {
    const d = keep(draw((c) => placed(machinesPlace(c))))
    await until(() => text(d.el).includes("ct-1"), "the machines")
    button(d.el, "Make a machine").click()
    await until(() => !!document.body.querySelector(".sp-flow"), "the flow")
    document.body
      .querySelector(".sp-flow")!
      .dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }))
    flush()
    expect(document.body.querySelector(".sp-flow")).toBeNull()
  })
  test("the provisioners nodes offer", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => provisionersPlace(c), {}, fake))
    await until(() => text(d.el).includes(PROV_FACET) && text(d.el).includes("Incus containers"), "the provisioner")
  })
  test("without rookery.machines it says so", () => {
    const d = keep(draw((c) => placed(machinesPlace(c)), {}, new FakeRpc(undefined, ["rookery.hosts"])))
    expect(text(d.el)).toContain("Machines are not available")
  })
})

group("plugins", () => {
  test("sources and plugins, from the fake rookery.plugins", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => pluginsPlace(c), {}, fake))
    await until(
      () => text(d.el).includes("https://git.example/plugins.git") && text(d.el).includes("Incus"),
      "sources and plugins",
    )
    expect(text(d.el)).toContain("bbbbbbbbbbbb")
    button(d.el, "Add a source").click()
    await until(() => !!document.body.querySelector(".sp-dialog form"), "the source dialog")
    fill(document.body.querySelector(".sp-dialog") as Element, "Where", "/srv/plugins")
    submit(document.body.querySelector(".sp-dialog") as Element)
    await until(() => fake.w.sources.length === 3, "the source added")
    expect(fake.called("Sources.add")[0]?.input).toMatchObject({ kind: "git", location: "/srv/plugins" })
  })
  test("without rookery.plugins it says so", () => {
    const d = keep(draw((c) => pluginsPlace(c), {}, new FakeRpc(undefined, ["rookery.hosts"])))
    expect(text(d.el)).toContain("Plugins are not available")
  })
  test("a plugin's settings and webhook", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => pluginView(c), { target: { kind: `${NS}.plugin`, id: "incus", label: "Incus" } }, fake))
    await until(() => text(d.el).includes("Storage pool") && text(d.el).includes("needs a secret"), "settings and webhooks")
    fill(d.el, "Storage pool", "fast")
    submit(d.el, "Storage pool")
    await until(() => fake.called("Settings.set").length === 1, "the setting saved")
    expect(fake.called("Settings.set")[0]?.input).toMatchObject({
      namespace: "incus",
      key: "incus.pool",
      value: { variant: "text", value: "fast" },
    })
  })
})

group("host", () => {
  /** Opens the Location popover as a person does. */
  const openLocation = async (el: Element) => {
    const trigger = button(el, "Location")
    trigger.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "mouse" }))
    trigger.click()
    let where: HTMLElement | null = null
    await until(() => {
      where = document.body.querySelector<HTMLElement>(".rk-files__where")
      return !!where
    }, "the location popover")
    return where as unknown as HTMLElement
  }
  /** Types a path in the path bar: a click on the bar makes it a field, Enter goes. */
  const typePath = (el: Element, path: string) => {
    el.querySelector<HTMLElement>(".rk-path__segs")!.click()
    flush()
    const input = el.querySelector<HTMLInputElement>("input[aria-label=Path]")!
    input.value = path
    input.dispatchEvent(new Event("input", { bubbles: true }))
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }))
    flush()
  }
  test("files open the first root, and go to any path or root", async () => {
    const d = keep(draw((c) => hostViews(c, places).HostFiles, { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }))
    await until(() => text(d.el).includes("README.txt"), "the root's files")
    expect(text(button(d.el, "Location"))).toContain("The agent's home")
    expect(() => button(d.el, "Upload")).not.toThrow()
    const where = await openLocation(d.el)
    ;[...where.querySelectorAll<HTMLElement>(".rk-files__root")].find((x) => text(x).includes("The whole system"))!.click()
    await until(() => (d.fake.called("Files.list").at(-1)?.input as { path?: string })?.path === "/", "the root /")
    expect(document.body.querySelector("[role=radiogroup]")).toBeNull()
    typePath(d.el, "/etc/../etc/")
    await until(() => text(d.el).includes("hostname"), "a folder outside the first root")
    expect(d.fake.called("Files.list").at(-1)?.input).toMatchObject({ path: "/etc" })
    // Read only there: no upload.
    expect(() => button(d.el, "Upload")).toThrow()
    // A path that is not absolute is not gone to: the bar says so.
    typePath(d.el, "etc")
    expect(d.el.querySelector("[data-bad]")).not.toBeNull()
    // A rookeryd without the methods ending in As offers no other account.
    expect(d.fake.called("Files.accounts")).toHaveLength(0)
  })
  test("files act as root for a manager, and remember it per host", async () => {
    localStorage.clear()
    const fake = new FakeRpc()
    fake.w.schemas[`host.${HOST_HEX}`] = hostFilesAsSchema()
    const target = { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }
    const d = keep(draw((c) => hostViews(c, places).HostFiles, target, fake))
    await until(() => text(d.el).includes("README.txt"), "the agent's home")
    const asRoot = () =>
      [...document.body.querySelectorAll<HTMLElement>("[role=radio]")].find((x) =>
        (x.closest("label")?.textContent ?? "").includes("root"),
      )
    await openLocation(d.el)
    await until(() => !!asRoot(), "the account choice")
    asRoot()!.click()
    await until(() => fake.called("Files.listAs").length === 1, "a listing as root")
    expect(fake.called("Files.listAs")[0]?.input).toMatchObject({ account: "root", path: "/" })
    await until(() => text(button(d.el, "Location")).includes("The whole system"), "the root listing")
    expect(() => button(d.el, "Upload")).not.toThrow()
    d.dispose()
    drawn = drawn.filter((x) => x !== d)

    // Drawn again, the host's Files act as root from the start.
    keep(draw((c) => hostViews(c, places).HostFiles, target, fake))
    await until(() => fake.called("Files.listAs").length === 2, "a listing as root again")
    expect(fake.called("Files.list")).toHaveLength(1)
    localStorage.clear()
  })
  test("files offer no account to a caller with use", async () => {
    const fake = new FakeRpc()
    fake.w.schemas[`host.${HOST_HEX}`] = hostFilesAsSchema()
    fake.w.hosts[0]!.level = "use"
    const d = keep(
      draw((c) => hostViews(c, places).HostFiles, { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }, fake),
    )
    await until(() => text(d.el).includes("README.txt"), "the agent's home")
    await openLocation(d.el)
    expect(document.body.querySelector("[role=radiogroup]")).toBeNull()
    expect(fake.called("Files.accounts")).toHaveLength(0)
  })
  test("actions are the host's own: update runs as a session", async () => {
    const d = keep(draw((c) => hostViews(c, places).HostActions, { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }))
    await until(() => text(d.el).includes("Update the system") && text(d.el).includes("Reboot"), "the built-in actions")
    await until(() => ![...d.el.querySelectorAll("button")].some((b) => b.disabled), "the actions enabled for a manager")
    ;[...d.el.querySelectorAll("button")].find((b) => text(b) === "Run")?.click()
    flush()
    submit(document.body)
    await until(() => d.fake.called("Host.update").length === 1, "Host.update called")
  })
  test("actions list the host's features and their methods", async () => {
    const d = keep(draw((c) => hostViews(c, places).HostActions, { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }))
    await until(() => text(d.el).includes("docker/engine"), "the methods")
    const runs = [...d.el.querySelectorAll("button")].filter((b) => text(b) === "Run")
    runs.at(-1)?.click()
    await until(() => !!document.body.querySelector(".sp-dialog form"), "its run dialog")
    submit(document.body.querySelector(".sp-dialog") as Element)
    await until(() => text(document.body).includes("ran Actions.status"), "its output")
    expect(d.fake.calls.at(-1)).toMatchObject({ facet: `host.${HOST_HEX}.f.docker.engine`, input: null })
  })
})

group("terminals", () => {
  test("lists a host's terminals live, with an agent's state, and starts an agent with a task", async () => {
    const fake = new FakeRpc()
    fake.w.sessions.push({
      id: "sess-1",
      kind: "terminal",
      title: "review",
      command: ["claude"],
      account: "agent",
      owner: "user:ada",
      participants: ["user:ada"],
      state: "running",
      startedAt: new Date(),
      outputBytes: 0,
      lasting: true,
      labels: { team: "blue" },
      agent: { state: "working" },
    })
    const opened: string[] = []
    const d = keep(
      draw((c) => () => <HostTerminals ctx={c} host={HOST_ID} manage={false} open={(s) => opened.push(s.id)} />, {}, fake),
    )
    await until(() => text(d.el).includes("review") && text(d.el).includes("working"), "the terminal and its state")
    expect(text(d.el)).toContain("team=blue")
    expect(fake.called("Sessions.watch")).toHaveLength(1)
    const start = [...d.el.querySelectorAll("button")].find((b) => text(b) === "Start an agent") as HTMLElement
    start.click()
    flush()
    await until(() => !!document.body.querySelector(".sp-dialog form"), "the agent dialog")
    fill(document.body, "Task", "fix the test")
    submit(document.body.querySelector(".sp-dialog") as Element)
    await until(() => opened.length === 1, "the new terminal opened")
    expect(fake.called("Terminals.run")[0]?.input).toMatchObject({ command: ["claude"], task: "fix the test" })
  })
})

group("profile", () => {
  const target = { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }
  test("adds a feature, draws its config from the stored definition, checks and saves", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => profileView(c), target, fake))
    await until(() => text(d.el).includes("Revision 1"), "the profile")
    // A managed host takes no features: make it a nest first.
    const nest = [...d.el.querySelectorAll("[role=radio]")].find((b) => text(b) === "Nest") as HTMLElement
    nest.click()
    flush()
    await until(() => !!d.el.querySelector("[aria-label='Find a feature']"), "the feature picker")
    fill(d.el, "Find a feature", "backups")
    await until(() => !namedSwitch(d.el, "Use Incus server"), "the search")
    fill(d.el, "Find a feature", "server")
    await until(() => !!namedSwitch(d.el, "Use Incus server"), "the search")
    // A nest's recommended feature comes on with the type.
    expect(isOn(namedSwitch(d.el, "Use Incus server"))).toBe(true)
    await until(() => text(d.el).includes("Storage driver") && text(d.el).includes("Cluster"), "the feature's config")
    fill(d.el, "Pool size", "5")
    // Check is in the section's menu, beside Save.
    await menuItem(d.el, "Profile actions", "Check")
    await until(() => text(d.el).includes("at least 10 GB"), "the check's problem at its field")
    expect(fake.called("Profiles.check")[0]?.input).toMatchObject({
      host: HOST_ID,
      profile: { type: "nest", features: [{ feature: "incus/server", config: { pool_size: { variant: "int", value: 5 } } }] },
    })
    // Save checks first, and saves nothing while the draft is invalid.
    button(d.el, "Save").click()
    await until(() => fake.called("Profiles.check").length === 2, "the check before saving")
    await until(() => text(d.el).includes("at least 10 GB") && !button(d.el, "Save").disabled, "the problem again")
    expect(fake.called("Profiles.put")).toHaveLength(0)
    fill(d.el, "Pool size", "40")
    button(d.el, "Save").click()
    await until(() => text(d.el).includes("Revision 2"), "the new revision")
    expect(fake.w.profiles.at(-1)?.features[0]?.config).toEqual({
      driver: { variant: "text", value: "dir" },
      pool_size: { variant: "int", value: 40 },
    })
    // Saved: Save goes, and applying it is offered.
    expect(() => button(d.el, "Save")).toThrow()
    await until(() => text(document.body).includes("Saved revision 2. Apply it now?"), "the offer to apply")
    button(document.body, "Apply now").click()
    await until(() => fake.called("Actions.apply").length === 1, "the apply job")
    expect(fake.called("Actions.apply")[0]?.input).toMatchObject({ host: HOST_ID })
    await until(() => text(document.body).includes("Revision 2 is applied"), "the job followed to its end")
    button(document.body, "Close").click()
    flush()
    expect(text(document.body)).not.toContain("Revision 2 is applied")
  })
  test("Later leaves the saved revision unapplied; Apply again in the menu offers it again", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => profileView(c), target, fake))
    await until(() => text(d.el).includes("Revision 1"), "the profile")
    expect(() => button(d.el, "Save")).toThrow()
    ;([...d.el.querySelectorAll("[role=radio]")].find((b) => text(b) === "Workstation") as HTMLElement).click()
    flush()
    button(d.el, "Save").click()
    await until(() => text(document.body).includes("Apply it now?"), "the offer")
    button(document.body, "Later").click()
    flush()
    expect(fake.called("Actions.apply")).toHaveLength(0)
    await menuItem(d.el, "Profile actions", "Apply again")
    await until(() => text(document.body).includes("Apply revision 2 again?"), "the offer again")
    button(document.body, "Apply now").click()
    await until(() => fake.called("Actions.apply").length === 1, "the apply job")
  })
  test("edits a stored feature from its values", async () => {
    const fake = new FakeRpc()
    fake.w.profiles[0] = {
      ...fake.w.profiles[0]!,
      type: "nest",
      features: [{ feature: "incus/server", config: { pool_size: { variant: "int", value: 64 } } }],
    }
    const d = keep(draw((c) => profileView(c), target, fake))
    await until(() => text(d.el).includes("Storage driver"), "the config")
    const input = [...d.el.querySelectorAll("input")].find((i) => i.value === "64")
    expect(input).toBeDefined()
    toggle(d.el, "Use Incus server")
    flush()
    expect(text(d.el)).not.toContain("Storage driver")
  })
})

group("plugin definition", () => {
  test("the plugin view shows its permissions in plain words and what it brings", async () => {
    const d = keep(draw((c) => pluginView(c), { target: { kind: `${NS}.plugin`, id: "incus", label: "Incus" } }))
    await until(() => text(d.el).includes("What it brings"), "the definition")
    const t = text(d.el)
    expect(t).toContain("run its features as root on the hosts whose profiles list them")
    expect(t).toContain("incus/server")
    expect(t).toContain("Storage driver, Pool size, Cluster token")
    expect(t).toContain("Restore a snapshot")
    expect(t).toContain("prune (cron 0 3 * * *, job incus.prune)")
    expect(t).toContain("events (job incus.events, checked by hmac)")
  })
  test("the install review draws the same parts", () => {
    const def = new FakeRpc().w.plugins[0]!.definition
    const r = keep(draw(() => () => <Definition plugin="caddy" definition={def} />))
    expect(text(r.el)).toContain("caddy/server")
    const p = keep(draw(() => () => <Permissions permissions={["machines:apply", "webhooks"]} />))
    expect(text(p.el)).toContain("take webhook deliveries from outside")
  })
})

group("streams", () => {
  test("hosts come from Hosts.watch, not a re-read", async () => {
    const fake = new FakeRpc()
    let store: ReturnType<typeof hostsStore> | undefined
    const d = keep(
      draw(
        (c) => {
          store = hostsStore(c)
          return placed(hostsPlace(c, store))
        },
        {},
        fake,
      ),
    )
    await until(() => text(d.el).includes("web-1"), "the hosts")
    expect(fake.called("Hosts.watch").length).toBe(1)
    expect(fake.called("Hosts.list").length).toBe(0)
    store?.stop()
    expect(fake.watches.every((w) => w.cancelled())).toBe(true)
  })
  test("a process's output streams from Sessions.attach", async () => {
    const fake = new FakeRpc()
    const s = {
      id: "sess-9",
      kind: "process" as const,
      command: ["apt"],
      account: "root",
      owner: "user:ada",
      participants: ["user:ada"],
      state: "exited" as const,
      startedAt: new Date(),
      outputBytes: 12,
    }
    fake.w.sessions.push(s)
    fake.w.output["sess-9"] = "line 1\nline 2\n"
    const d = keep(draw((c) => () => <ProcessOutput ctx={c} host={HOST_ID} session={s} />, {}, fake))
    await until(() => text(d.el).includes("line 2"), "the output")
    expect(fake.called("Sessions.attach")[0]?.input).toMatchObject({ session: "sess-9", readOnly: true })
    expect(fake.called("Sessions.output")[0]?.input).toMatchObject({ from: 14 })
  })
  test("a facet's methods: a form for the input, the output as it streams", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => () => <FacetMethods ctx={c} facet="incus.server" level="manage" />, {}, fake))
    expect(text(d.el)).toContain("Restore a snapshot")
    ;[...d.el.querySelectorAll("button")].find((b) => text(b) === "Run")?.click()
    await until(() => text(document.body).includes("Snapshot"), "the method's form")
    // The snapshot's choices come from the facet's ids method.
    await until(() => fake.calls.some((c) => c.method === "Actions.ids"), "the choices asked for")
    submit(document.body.querySelector(".sp-dialog") as Element)
    await until(() => text(document.body).includes("ran Actions.restore"), "the output")
    expect(fake.calls.at(-1)).toMatchObject({ facet: "incus.server", method: "Actions.restore", input: { snapshot: "latest" } })
  })
})
