// Services (rookery.services@1) against a fake services facet: the list, the new-service flow, saving and deploying
// a revision, rolling back, and a host's volumes.

import { afterEach, expect, describe as group, test } from "bun:test"
import { flush } from "solid-js"
import type { Revision, Service, ServiceSpec, Volume } from "../src/api"
import { placeIds } from "../src/app"
import { servicesPlace, serviceViews } from "../src/views/services"
import { formatArgs, generatedName, parseArgs, specChanges } from "../src/views/servicespec"
import { hostVolumesView } from "../src/views/volumes"
import { FakeRpc, HOST_ID } from "./fake"
import { button, type Drawn, draw, fill as fillNow, NS, text, until } from "./render"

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

const t0 = new Date("2026-11-01T10:00:00Z")
const SVC_ID = "5b0a6c1e-2f3d-4e5f-8a90-abcdefabcdef"

const fill = (scope: ParentNode, label: string, value: string) => {
  fillNow(scope, label, value)
  flush()
}
const flow = () => document.body.querySelector(".sp-flow") as HTMLElement
const dialog = () => document.body.querySelector(".sp-dialog") as HTMLElement
const radio = (scope: ParentNode, label: string) => {
  const r = [...scope.querySelectorAll("[role=radio]")].find((b) => text(b) === label) as HTMLElement
  if (!r) throw new Error(`no choice ${label}`)
  r.click()
  flush()
}
const tick = () => new Promise((r) => setTimeout(r, 0))

const spec = (over: Partial<ServiceSpec> = {}): ServiceSpec => ({
  image: "nginx:1.27",
  command: [],
  entrypoint: [],
  env: [],
  ports: [],
  mounts: [],
  files: [],
  ...over,
})

/** A fake rookery.services and rookery.secrets beside the platform's fakes. */
function servicesFake() {
  const fake = new FakeRpc()
  fake.facetNames.push("rookery.services", "rookery.secrets")
  const st = {
    services: [] as Service[],
    revisions: [] as Revision[],
    volumes: [] as Volume[],
    secrets: ["api-token"],
    jobs: 0,
  }
  const get = (id: string) => {
    const s = st.services.find((x) => x.id === id)
    if (!s) throw new Error("no such service")
    return s
  }
  const job = (kind: string) => {
    const id = `j-svc-${++st.jobs}`
    fake.w.jobs.push({
      id,
      kind,
      state: "succeeded",
      params: {},
      attempt: 1,
      maxAttempts: 1,
      cancelRequested: false,
      createdAt: t0,
      createdBy: "user:ada",
      logSize: 0,
    })
    return { id, kind }
  }
  const deployed = (id: string, revision: number) => {
    const s = get(id)
    s.deployed = { revision, at: t0, ok: true }
    s.state = "running"
  }
  fake
    .on("rookery.services", "Services.list", (q) => ({ services: st.services.filter((s) => !q.host || s.host === q.host) }))
    .on("rookery.services", "Services.get", (id) => get(id))
    .on("rookery.services", "Services.create", (r) => {
      const s: Service = {
        id: SVC_ID,
        name: r.name,
        host: r.host,
        revision: 1,
        state: "draft",
        image: r.spec.image,
        createdAt: t0,
        updatedAt: t0,
        level: "manage",
      }
      st.services.push(s)
      st.revisions.push({ service: s.id, revision: 1, spec: r.spec, at: t0, by: "user:ada" })
      return s
    })
    .on("rookery.services", "Services.update", (u) => {
      const s = get(u.id)
      if (u.name) s.name = u.name
      return s
    })
    .on("rookery.services", "Services.put", (r) => {
      const s = get(r.id)
      if (r.base !== s.revision) throw new Error("aborted")
      s.revision++
      s.image = r.spec.image
      const rev = { service: s.id, revision: s.revision, spec: r.spec, at: t0, by: "user:ada" }
      st.revisions.push(rev)
      return rev
    })
    .on(
      "rookery.services",
      "Services.revision",
      (r) => st.revisions.find((x) => x.service === r.id && x.revision === r.revision)!,
    )
    .on("rookery.services", "Services.revisions", (q) =>
      st.revisions.filter((x) => x.service === q.id).sort((a, b) => b.revision - a.revision),
    )
    .on("rookery.services", "Deploys.deploy", (r) => {
      deployed(r.id, r.revision ?? get(r.id).revision)
      return job("services.deploy")
    })
    .on("rookery.services", "Deploys.rollback", (r) => {
      deployed(r.id, r.revision ?? 1)
      return job("services.rollback")
    })
    .on("rookery.services", "Deploys.status", (id) => ({
      id,
      state: get(id).state,
      at: t0,
      containers: [
        {
          name: "rookery-web-1",
          id: "c1",
          state: "running" as const,
          health: "healthy" as const,
          status: "Up 2 minutes",
          image: "nginx:1.27",
          ports: [{ container: 80, host: 8080, protocol: "tcp" as const, address: "100.64.0.7" }],
        },
      ],
    }))
    .on("rookery.services", "Volumes.list", (q) => st.volumes.filter((v) => v.host === q.host))
    .on("rookery.services", "Volumes.create", (r) => {
      const v: Volume = {
        host: r.host,
        name: r.name,
        driver: "local",
        labels: {},
        managed: true,
        owner: r.owner,
        services: [],
        containers: [],
        keep: r.keep ?? true,
      }
      st.volumes.push(v)
      return v
    })
    .on("rookery.services", "Volumes.remove", (r) => {
      st.volumes = st.volumes.filter((v) => v.name !== r.name)
      return null
    })
    .on("rookery.services", "Volumes.prune", (r) => {
      const going = st.volumes.filter((v) => !v.services.length && !v.containers.length).map((v) => v.name)
      if (!r.dryRun) st.volumes = st.volumes.filter((v) => !going.includes(v.name))
      return going
    })
    .on("rookery.secrets", "Secrets.list", () =>
      st.secrets.map((name) => ({
        key: { namespace: "rookery.services", name, scope: "global" as const },
        updatedAt: t0,
        updatedBy: "user:ada",
      })),
    )
    .on("rookery.secrets", "Secrets.set", (r) => {
      st.secrets.push(r.key.name)
      return null
    })
  return { fake, st }
}

/** A deployed service with three revisions, the second deployed. */
function withService(st: ReturnType<typeof servicesFake>["st"], deployedRev = 2) {
  st.services.push({
    id: SVC_ID,
    name: "web",
    host: HOST_ID,
    revision: 3,
    state: "running",
    image: "nginx:1.27",
    deployed: { revision: deployedRev, at: t0, ok: true },
    createdAt: t0,
    updatedAt: t0,
    level: "manage",
  })
  for (const [r, img] of [
    [1, "nginx:1.25"],
    [2, "nginx:1.26"],
    [3, "nginx:1.27"],
  ] as const)
    st.revisions.push({ service: SVC_ID, revision: r, spec: spec({ image: img }), at: t0, by: "user:ada" })
}

const target = { kind: `${NS}.service`, id: SVC_ID, label: "web" }

group("services", () => {
  test("the list shows each service with its host, image, state and revisions", async () => {
    const { fake, st } = servicesFake()
    withService(st)
    const d = keep(draw((c) => servicesPlace(c), {}, fake))
    await until(() => text(d.el).includes("web"), "the list")
    const t = text(d.el)
    expect(t).toContain("web-1")
    expect(t).toContain("nginx:1.27")
    expect(t).toContain("running")
    expect(t).toContain("r2")
    expect(t).toContain("r3 saved")
  })

  test("a new service: secret env, a mesh port and a new named volume, created and deployed", async () => {
    const { fake, st } = servicesFake()
    const d = keep(draw((c) => servicesPlace(c), {}, fake))
    // The new secret's name, then its value.
    Object.assign(d.ctx.ui, {
      prompt: async (o: { field: { key: string } }) => (o.field.key === "name" ? "db-pass" : "s3cret"),
    })
    await until(() => text(d.el).includes("No services"), "the empty list")
    button(d.el, "New service").click()
    await until(() => !!flow() && text(flow()).includes("pick its host"), "the flow")
    const name = (flow().querySelector("input") as HTMLInputElement).value
    expect(name).toMatch(/^[a-z]+-[a-z]+$/)
    fill(flow(), "Name", "shop")
    await until(() => text(flow()).includes("web-1"), "the docker host")
    const choice = [...flow().querySelectorAll(".sp-flow__choice")].find((b) => text(b).includes("web-1")) as HTMLElement
    choice.click()
    flush()
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("What does it run?"), "the image step")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Required."), "the missing image")
    fill(flow(), "Image", "nginx:1.27")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Add port"), "the ports step")
    button(flow(), "Add port").click()
    flush()
    fill(flow(), "Container port", "80")
    radio(flow(), "Public")
    expect(text(flow())).toContain("bypasses the host's firewall")
    radio(flow(), "Mesh")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Add volume"), "the volumes step")
    button(flow(), "Add volume").click()
    flush()
    fill(flow(), "Volume name", "shop-data")
    fill(flow(), "Owner", "1000:1000")
    fill(flow(), "Target path", "/data")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Add variable"), "the environment step")
    button(flow(), "Add variable").click()
    flush()
    fill(flow(), "Name", "DB_PASSWORD")
    radio(flow(), "Secret")
    button(flow(), "New secret").click()
    await until(() => fake.called("Secrets.set").length === 1, "the secret set")
    await until(() => text(flow()).includes("shop-db-password"), "the secret picked")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Make shop?"), "the review")
    expect(text(flow())).toContain("DB_PASSWORD = secret shop-db-password")
    button(flow(), "Create and deploy").click()
    await until(() => text(flow()).includes("shop is deployed"), "the deploy")

    expect(fake.called("Secrets.set")[0]!.input).toMatchObject({
      key: { namespace: "rookery.services", name: "shop-db-password", scope: "global" },
    })
    expect(fake.called("Volumes.create")[0]!.input).toMatchObject({ host: HOST_ID, name: "shop-data", owner: "1000:1000" })
    const made = fake.called("Services.create")[0]!.input as { name: string; host: string; spec: ServiceSpec }
    expect(made.name).toBe("shop")
    expect(made.host).toBe(HOST_ID)
    expect(made.spec.image).toBe("nginx:1.27")
    expect(made.spec.ports).toEqual([{ container: 80, host: undefined, protocol: "tcp", bind: "mesh" }])
    expect(made.spec.mounts).toEqual([
      { kind: "named", volume: "shop-data", target: "/data", readOnly: false, source: undefined, sizeBytes: undefined },
    ])
    expect(made.spec.env).toEqual([{ name: "DB_PASSWORD", value: { variant: "secret", value: { name: "shop-db-password" } } }])
    expect(fake.called("Deploys.deploy")[0]!.input).toMatchObject({ id: SVC_ID })
    expect(st.services[0]!.deployed?.revision).toBe(1)
  })

  test("Save makes a revision and offers to deploy it", async () => {
    const { fake, st } = servicesFake()
    withService(st)
    const sv = (c: Parameters<typeof serviceViews>[0]) => serviceViews(c, placeIds(NS)).ServiceSettings
    const d = keep(draw(sv, { target }, fake))
    await until(() => text(d.el).includes("Revision 3"), "the settings")
    fill(d.el, "Image", "nginx:1.28")
    await until(() => text(d.el).includes("Unsaved changes"), "the save bar")
    button(d.el, "Save").click()
    await until(() => !!dialog() && text(dialog()).includes("Saved revision 4. Deploy it now?"), "the offer")
    expect(fake.called("Services.put")[0]!.input).toMatchObject({ id: SVC_ID, base: 3, spec: { image: "nginx:1.28" } })
    expect(fake.called("Deploys.deploy")).toHaveLength(0)
    button(dialog(), "Deploy now").click()
    await until(() => text(dialog()).includes("Revision 4 is deployed"), "the deploy")
    expect(fake.called("Deploys.deploy")[0]!.input).toMatchObject({ id: SVC_ID, revision: 4 })
  })

  test("Later keeps the revision saved and deploys nothing", async () => {
    const { fake, st } = servicesFake()
    withService(st)
    const sv = (c: Parameters<typeof serviceViews>[0]) => serviceViews(c, placeIds(NS)).ServiceSettings
    const d = keep(draw(sv, { target }, fake))
    await until(() => text(d.el).includes("Revision 3"), "the settings")
    fill(d.el, "Image", "nginx:1.28")
    button(d.el, "Save").click()
    await until(() => !!dialog(), "the offer")
    button(dialog(), "Later").click()
    flush()
    await tick()
    expect(fake.called("Deploys.deploy")).toHaveLength(0)
    expect(st.revisions).toHaveLength(4)
  })

  test("revisions: an earlier one rolls back, a newer one deploys", async () => {
    const { fake, st } = servicesFake()
    withService(st)
    const sv = (c: Parameters<typeof serviceViews>[0]) => serviceViews(c, placeIds(NS)).ServiceRevisions
    const d = keep(draw(sv, { target }, fake))
    await until(() => text(d.el).includes("r3"), "the revisions")
    expect(text(d.el)).toContain("deployed")
    expect(text(d.el)).toContain("image nginx:1.27")
    button(d.el, "Deploy").click()
    await until(() => !!dialog() && text(dialog()).includes("Deploy revision 3?"), "the deploy offer")
    button(dialog(), "Cancel").click()
    flush()
    await until(() => !dialog(), "the dialog gone")
    button(d.el, "Roll back").click()
    await until(() => !!dialog() && text(dialog()).includes("Roll back to revision 1?"), "the rollback offer")
    button(dialog(), "Roll back").click()
    await until(() => text(dialog()).includes("Revision 1 is deployed"), "the rollback")
    expect(fake.called("Deploys.rollback")[0]!.input).toEqual({ id: SVC_ID, revision: 1 })
    expect(fake.called("Deploys.deploy")).toHaveLength(0)
  })

  test("the overview shows containers with health and copyable ports", async () => {
    const { fake, st } = servicesFake()
    withService(st)
    const sv = (c: Parameters<typeof serviceViews>[0]) => serviceViews(c, placeIds(NS)).ServiceOverview
    const d = keep(draw(sv, { target }, fake))
    await until(() => text(d.el).includes("rookery-web-1"), "the containers")
    expect(text(d.el)).toContain("running, healthy")
    expect(text(d.el)).toContain("100.64.0.7:8080/tcp")
    expect(text(d.el)).toContain("Revision 3 is not deployed.")
    button(d.el, "Copy 100.64.0.7:8080")
  })
})

group("volumes", () => {
  const vol = (name: string, over: Partial<Volume> = {}): Volume => ({
    host: HOST_ID,
    name,
    driver: "local",
    labels: {},
    managed: true,
    services: [],
    containers: [],
    keep: true,
    ...over,
  })

  async function openRowMenu(el: HTMLElement, row: number) {
    const trigger = [...el.querySelectorAll("button")].filter((x) => x.getAttribute("aria-label") === "Row actions")[row]!
    trigger.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "mouse" }))
    trigger.click()
    await until(() => document.body.querySelectorAll("[role=menuitem]").length > 0, "the menu")
    return [...document.body.querySelectorAll("[role=menuitem]")].find((x) => text(x).trim() === "Remove") as HTMLElement
  }

  test("remove is disabled while a volume is mounted, and asks first otherwise", async () => {
    const { fake, st } = servicesFake()
    withService(st)
    st.volumes.push(vol("data", { services: [SVC_ID], owner: "1000:1000", sizeBytes: 2048 }), vol("old"))
    const d = keep(draw((c) => hostVolumesView(c), { target: { kind: `${NS}.host`, id: HOST_ID } }, fake))
    await until(() => text(d.el).includes("old"), "the volumes")
    expect(text(d.el)).toContain("web")
    expect(text(d.el)).toContain("1000:1000")
    const mountedRemove = await openRowMenu(d.el, 0)
    expect(mountedRemove.getAttribute("aria-disabled") ?? mountedRemove.getAttribute("data-disabled")).toBeTruthy()
    mountedRemove.click()
    await tick()
    flush()
    expect(fake.called("Volumes.remove")).toHaveLength(0)
    document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }))
    flush()
    await tick()
    const free = await openRowMenu(d.el, 1)
    free.click()
    await until(() => fake.called("Volumes.remove").length === 1, "the remove")
    expect(fake.called("Volumes.remove")[0]!.input).toEqual({ host: HOST_ID, name: "old" })
  })

  test("prune lists what goes before it removes", async () => {
    const { fake, st } = servicesFake()
    st.volumes.push(vol("data", { containers: ["c1"] }), vol("stale"))
    const d = keep(draw((c) => hostVolumesView(c), { target: { kind: `${NS}.host`, id: HOST_ID } }, fake))
    let asked: { title: string; body?: string } | undefined
    Object.assign(d.ctx.ui, {
      confirm: async (o: { title: string; body?: string }) => {
        asked = o
        return true
      },
    })
    await until(() => text(d.el).includes("stale"), "the volumes")
    const trigger = [...d.el.querySelectorAll("button")].find((x) => x.getAttribute("aria-label") === "Volume actions")!
    trigger.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "mouse" }))
    trigger.click()
    await until(() => !!document.body.querySelector("[role=menuitem]"), "the menu")
    ;(
      [...document.body.querySelectorAll("[role=menuitem]")].find((x) => text(x).trim() === "Prune orphaned") as HTMLElement
    ).click()
    await until(() => fake.called("Volumes.prune").length === 2, "the prune")
    expect(asked?.title).toBe("Remove 1 orphaned volume?")
    expect(asked?.body).toBe("stale")
    expect(fake.called("Volumes.prune").map((c) => (c.input as { dryRun: boolean }).dryRun)).toEqual([true, false])
  })
})

group("service specs", () => {
  test("commands keep quoted words together", () => {
    expect(parseArgs(`sh -c 'echo "hi there"'`)).toEqual(["sh", "-c", 'echo "hi there"'])
    expect(parseArgs(formatArgs(["a b", "", "c'd"]))).toEqual(["a b", "", "c'd"])
  })

  test("names are adjective-noun", () => {
    expect(generatedName(() => 0)).toBe("amber-otter")
  })

  test("changes name what differs", () => {
    expect(specChanges(spec(), spec({ image: "nginx:1.28", ports: [{ container: 80 }] }))).toBe("image nginx:1.28, ports")
    expect(specChanges(undefined, spec())).toBe("first")
  })
})
