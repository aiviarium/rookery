import { afterEach, expect, describe as group, test } from "bun:test"
import { root } from "@aiviarium/sparrow-client/ui"
import { flush } from "solid-js"
import { Api } from "../src/api"
import { registerConsole } from "../src/app"
import { accessPlace, GrantsEditor } from "../src/views/access"
import { hostViews } from "../src/views/host"
import { hostsPlace, hostsStore } from "../src/views/hosts"
import { auditPlace, jobsPlace } from "../src/views/jobs"
import { machinesPlace, provisionersPlace } from "../src/views/machines"
import { meshPlace } from "../src/views/mesh"
import { overviewPlace } from "../src/views/overview"
import { pluginsPlace, pluginView } from "../src/views/plugins"
import { Terminal } from "../src/views/session"
import { FakeRpc, HOST_HEX, HOST_ID } from "./fake"
import { button, type Drawn, draw, fakeHost, fill, NS, testUi, text, until } from "./render"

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
    const { ui } = testUi()
    registerConsole(ui, new Api(new FakeRpc()), NS)
    const placeIds = root.contributions.places.list().map((p) => p.id)
    expect(placeIds).toEqual(
      expect.arrayContaining(
        ["overview", "hosts", "machines", "provisioners", "plugins", "access", "mesh", "jobs", "audit"].map((x) => `${NS}.${x}`),
      ),
    )
    const viewIds = root.contributions.views.list().map((v) => v.id)
    expect(viewIds).toContain(`${NS}.host.sessions`)
    expect(viewIds).toContain(`${NS}.session.terminal`)
    for (const v of root.contributions.views.list()) expect(v.for.startsWith(`${NS}.`)).toBe(true)
    h.dispose()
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
  test("lists hosts and adds one with an invite", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => hostsPlace(c, hostsStore(c)), {}, fake))
    await until(() => text(d.el).includes("web-1"), "the host list")
    expect(text(d.el)).toContain("online")
    button(d.el, "Add host").click()
    await until(() => text(document.body).includes("Name"), "the add host dialog")
    fill(document.body, "Name", "db-2")
    submit(document.body)
    await until(() => text(document.body).includes("JOIN-TOKEN-FOR-TEST"), "the join command")
    expect(text(document.body)).toContain("rookery host join JOIN-TOKEN-FOR-TEST")
    expect(fake.called("Hosts.invite")[0]?.input).toMatchObject({ name: "db-2" })
  })
})

group("access", () => {
  test("people and groups", async () => {
    const d = keep(draw((c) => accessPlace(c)))
    await until(() => text(d.el).includes("Ada") && text(d.el).includes("ops"), "people and groups")
    expect(text(d.el)).toContain("built in")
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
    await until(() => text(d.el).includes("mo"), "the grant listed")
  })
})

group("mesh", () => {
  test("members and a person's invite", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => meshPlace(c), {}, fake))
    await until(() => text(d.el).includes("10.42.0.2"), "the member")
    expect(text(d.el)).toContain("10.42.0.0/16")
    button(d.el, "Invite a machine").click()
    await until(() => !!document.body.querySelector(".sp-dialog form"), "the invite dialog")
    fill(document.body.querySelector(".sp-dialog") as Element, "Who it is for", "Mo's laptop")
    submit(document.body.querySelector(".sp-dialog") as Element)
    await until(() => text(document.body).includes("MESH-TOKEN-FOR-TEST"), "the mesh join command")
    expect(fake.w.invites[0]?.label).toBe("Mo's laptop")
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
  test("the machines, and making one with a provisioner's arguments", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => machinesPlace(c), {}, fake))
    await until(
      () => text(d.el).includes("ct-1") && text(d.el).includes("forge-1-incus-container"),
      "the machine and its provisioner",
    )
    expect(text(d.el)).toContain("10.77.0.5")
    button(d.el, "Make a machine").click()
    await until(() => text(document.body).includes("Image"), "the kind's arguments")
    const dlg = document.body.querySelector(".sp-dialog") as Element
    fill(dlg, "Name", "ct-2")
    submit(dlg, "Image")
    await until(() => fake.w.resources.length === 2, "the machine made")
    expect(fake.called("Resources.create")[0]?.input).toMatchObject({
      name: "ct-2",
      kind: "machine",
      provisioner: "p-1",
      arguments: { image: { variant: "text", value: "rookery-machine" } },
      host: { name: "ct-2", type: "managed" },
    })
  })
  test("provisioners and the engines to add one from", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => provisionersPlace(c), {}, fake))
    await until(() => text(d.el).includes("forge-1-incus-container") && text(d.el).includes("Incus containers"), "both lists")
    expect(text(d.el)).toContain("ready")
  })
  test("without rookery.resources it says so", () => {
    const d = keep(draw((c) => machinesPlace(c), {}, new FakeRpc(undefined, ["rookery.hosts"])))
    expect(text(d.el)).toContain("rookery.resources")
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
    expect(text(d.el)).toContain("rookery.plugins")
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
      key: "pool",
      value: { variant: "text", value: "fast" },
    })
  })
})

group("host", () => {
  test("files open the first root", async () => {
    const d = keep(draw((c) => hostViews(c, places).HostFiles, { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }))
    await until(() => text(d.el).includes("README.txt"), "the root's files")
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
    await until(() => text(d.el).includes("docker/engine") && text(d.el).includes("Actions.status"), "the feature's methods")
  })
})

group("terminal", () => {
  test("draws the screen and types into the session", async () => {
    const fake = new FakeRpc()
    fake.w.sessions.push({
      id: "sess-1",
      kind: "terminal",
      command: ["bash"],
      account: "ada",
      owner: "user:ada",
      state: "running",
      startedAt: new Date(),
      outputBytes: 0,
    })
    const d = keep(draw((c) => () => <Terminal ctx={c} host={HOST_ID} session="sess-1" />, {}, fake))
    await until(() => text(d.el).includes("$"), "the prompt")
    const term = d.el.querySelector("[data-terminal]") as HTMLElement
    for (const key of ["l", "s", "Enter"])
      term.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }))
    await until(() => fake.w.typed.length > 0, "the keys sent")
    expect(new TextDecoder().decode(fake.w.typed[0])).toBe("ls\r")
    await until(() => text(d.el).includes("ls"), "the screen read again", 3000)
    flush()
  })
})
