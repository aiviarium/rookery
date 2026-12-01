// The console's flows (sparrow.flow@1) against the fake: adding a host over SSH and with an invite, invites.

import { afterEach, expect, describe as group, test } from "bun:test"
import { flush } from "solid-js"
import { accessPlace } from "../src/views/access"
import { hostsPlace, hostsStore } from "../src/views/hosts"
import { meshPlace } from "../src/views/mesh"
import { InstallFlow } from "../src/views/plugins"
import { FakeRpc } from "./fake"
import { button, type Drawn, draw, fill as fillNow, isOn, namedSwitch, placed, text, until } from "./render"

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

// As a person types, then clicks: Solid has flushed in between.
const fill = (scope: ParentNode, label: string, value: string) => {
  fillNow(scope, label, value)
  flush()
}
const flow = () => document.body.querySelector(".sp-flow") as HTMLElement
const choose = (label: string) => {
  const c = [...flow().querySelectorAll(".sp-flow__choice")].find((b) => text(b).includes(label)) as HTMLButtonElement
  if (!c) throw new Error(`no choice ${label} in ${text(flow()).slice(0, 300)}`)
  c.click()
  flush()
}
const radio = (label: string) => {
  ;([...flow().querySelectorAll("[role=radio]")].find((b) => text(b) === label) as HTMLElement).click()
  flush()
}

async function openAddHost(fake = new FakeRpc()) {
  const d = keep(draw((c) => placed(hostsPlace(c, hostsStore(c))), {}, fake))
  await until(() => text(d.el).includes("web-1"), "the host list")
  button(d.el, "Add host").click()
  await until(() => !!flow() && text(flow()).includes("How does the server reach it?"), "the flow")
  return d
}

async function nameIt(name: string, type = "Managed") {
  await until(() => text(flow()).includes("Name it"), "the name step")
  fill(flow(), "Name", name)
  choose(type)
  button(flow(), "Next").click()
}

const switchOn = (label: string) => {
  const x = namedSwitch(flow(), `Use ${label}`)
  return x ? isOn(x) : undefined
}

group("add a host", () => {
  test("over SSH with a password: the host key is confirmed, the password goes once and is not kept", async () => {
    const d = await openAddHost()
    choose("Over SSH")
    await until(() => text(flow()).includes("Name it"), "the name step")
    fill(flow(), "Name", "-bad")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("not starting with -"), "the name's problem")
    await new Promise((r) => setTimeout(r, 0))
    await nameIt("db-2")
    await until(() => text(flow()).includes("Log in over SSH"), "the connection step")
    // The server's key, to put on the host, is shown for the key route.
    await until(() => text(flow()).includes("ssh-ed25519 AAAAC3NzaFAKE rookery"), "the server's key")
    radio("A password, once")
    button(flow(), "Read its host key").click()
    await until(() => text(flow()).includes("without a user"), "the missing address")
    expect(text(flow())).toContain("The password to log in with once.")
    fill(flow(), "Address", "203.0.113.7")
    fill(flow(), "User", "ops")
    fill(flow(), "Password", "right")
    // The check that failed has ended by the time a person clicks again.
    await new Promise((r) => setTimeout(r, 0))
    button(flow(), "Read its host key").click()
    await until(() => text(flow()).includes("Is this the host's key?"), "the host key step")
    expect(text(flow())).toContain("SHA256:hostkeyfingerprint")
    expect(text(flow())).toContain("has not seen this host before")
    expect(button(flow(), "Next").disabled).toBe(true)
    ;(flow().querySelector("[role=switch]") as HTMLElement).click()
    flush()
    expect(button(flow(), "Next").disabled).toBe(false)
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Add it?"), "the review")
    expect(text(flow())).toContain("ops@203.0.113.7")
    expect(text(flow())).toContain("a password, once")
    expect(text(flow())).not.toContain("right")
    button(flow(), "Add it").click()
    await until(() => text(flow()).includes("db-2 is ready"), "the host enrolled")
    const call = d.fake.called("Hosts.add")[0]?.input as Record<string, unknown>
    expect(call).toMatchObject({
      name: "db-2",
      type: "managed",
      target: { address: "203.0.113.7" },
      user: "ops",
      hostKey: "SHA256:hostkeyfingerprint",
    })
    // The bytes sent are wiped once the call returns, and the flow forgot the password.
    expect([...(call.password as Uint8Array)].every((b) => b === 0)).toBe(true)
    expect(d.fake.called("Hosts.probe")[0]?.input).toMatchObject({ address: "203.0.113.7" })
    expect(() => button(flow(), "Open the host")).not.toThrow()
    button(flow(), "Close").click()
    flush()
    expect(document.body.querySelector(".sp-flow")).toBeNull()
  })

  test("a failed login says so, the host goes, and the connection can be changed", async () => {
    await openAddHost()
    choose("Over SSH")
    await nameIt("db-3")
    await until(() => text(flow()).includes("Log in over SSH"), "the connection step")
    radio("A password, once")
    fill(flow(), "Address", "known.example")
    fill(flow(), "Password", "wrong")
    button(flow(), "Read its host key").click()
    await until(() => text(flow()).includes("logged in to this host before"), "a known host key")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Add it?"), "the review")
    button(flow(), "Add it").click()
    await until(() => text(flow()).includes("db-3 was not added"), "the failure")
    expect(text(flow())).toContain("unable to authenticate")
    button(flow(), "Change the connection").click()
    await until(() => text(flow()).includes("Log in over SSH"), "back at the connection")
  })

  test("a changed host key is refused", async () => {
    await openAddHost()
    choose("Over SSH")
    await nameIt("db-4")
    await until(() => text(flow()).includes("Log in over SSH"), "the connection step")
    fill(flow(), "Address", "changed.example")
    button(flow(), "Read its host key").click()
    await until(() => text(flow()).includes("another key than the one recorded"), "the changed key")
    expect(text(flow())).toContain("/var/lib/rookery/serve/ssh/known_hosts")
    expect(button(flow(), "Next").disabled).toBe(true)
  })

  test("with an invite: the command, then waiting until it joins, then its apply", async () => {
    const fake = new FakeRpc()
    await openAddHost(fake)
    choose("Run a command on it")
    await until(() => text(flow()).includes("Name it"), "the name step")
    expect(text(flow())).not.toContain("Connection")
    fill(flow(), "Name", "lap-1")
    // Each type says what it means.
    for (const line of ["Applies its whole profile", "changes nothing on it", "Rookery makes machines on it"])
      expect(text(flow())).toContain(line)
    choose("Workstation")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("What should the workstation run?"), "the features")
    // The workstation's recommended features start on, and the nest's are off again.
    expect(switchOn("Shared desktop")).toBe(true)
    expect(text(flow())).not.toContain("Incus server")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Make the invite?"), "the review")
    button(flow(), "Make the invite").click()
    await until(() => text(flow()).includes("Waiting for lap-1 to join"), "waiting for the host")
    expect(text(flow())).toContain("install.sh | sudo sh -s -- host JOIN-TOKEN-FOR-TEST")
    expect(fake.called("Hosts.invite")[0]?.input).toMatchObject({
      name: "lap-1",
      type: "workstation",
      featureUses: [{ feature: "workstation/desktop" }],
    })
    // The host joins.
    fake.w.hosts.find((h) => h.name === "lap-1")!.state = "online"
    await until(() => text(flow()).includes("lap-1 is ready"), "the host online and applied", 5000)
    expect(fake.called("Actions.apply").length).toBe(1)
    expect(text(flow())).not.toContain("JOIN-TOKEN-FOR-TEST")
  })
})

group("add a host, defaults", () => {
  test("a nest, recommended and chosen, with a generated name and its recommended features on", async () => {
    await openAddHost()
    choose("Run a command on it")
    await until(() => text(flow()).includes("Name it"), "the name step")
    const name = (flow().querySelector("#add-host-name") as HTMLInputElement).value
    expect(name).toMatch(/^[a-z]+-[a-z]+$/)
    expect(name).not.toBe("web-1")
    const nest = [...flow().querySelectorAll(".sp-flow__choice")].find((b) => text(b).startsWith("Nest")) as HTMLElement
    expect(nest.getAttribute("aria-pressed")).toBe("true")
    expect(text(nest)).toContain("Recommended")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("What should the nest run?"), "the features")
    expect(switchOn("Incus server")).toBe(true)
    expect(switchOn("Incus backups")).toBe(false)
    expect(text(flow())).toContain("recommended")
  })

  test("with cloud-init: user data to paste at the provider", async () => {
    const fake = new FakeRpc()
    await openAddHost(fake)
    choose("Cloud-init")
    await nameIt("cloud-7")
    await until(() => text(flow()).includes("Make the invite?"), "the review")
    expect(text(flow())).toContain("cloud-init user data")
    button(flow(), "Make the invite").click()
    await until(() => text(flow()).includes("#cloud-config"), "the user data")
    expect(text(flow())).toContain("sh -s -- host JOIN-TOKEN-FOR-TEST")
    expect(text(flow())).toContain("user data field")
    expect(text(flow())).not.toContain("sudo rookery host join")
    expect(fake.called("Hosts.invite")[0]?.input).toMatchObject({ name: "cloud-7", type: "managed" })
  })
})

group("invites", () => {
  test("a person's machine: the command, then waiting until it joins", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => meshPlace(c), {}, fake))
    await until(() => text(d.el).includes("10.42.0.2"), "the mesh")
    button(d.el, "Invite a machine").click()
    await until(() => !!flow() && text(flow()).includes("Who it is for"), "the flow")
    fill(flow(), "Who it is for", "Mo's laptop")
    fill(flow(), "Works for (hours)", "48")
    button(flow(), "Make the invite").click()
    await until(() => text(flow()).includes("1 to 24 hours."), "the hours refused")
    await new Promise((r) => setTimeout(r, 0))
    fill(flow(), "Works for (hours)", "2")
    button(flow(), "Make the invite").click()
    await until(() => text(flow()).includes("rookery mesh join MESH-TOKEN-FOR-TEST"), "the join command")
    expect(fake.called("Invites.invite")[0]?.input).toMatchObject({ name: "Mo's laptop", expiresInMs: 7_200_000, uses: 1 })
    expect(text(flow())).toContain("waiting")
    // The machine joins: the invite is used up.
    fake.w.invites = []
    await until(() => text(flow()).includes("It joined"), "the machine joined", 5000)
    expect(text(flow())).not.toContain("MESH-TOKEN-FOR-TEST")
  })

  test("a person: who, their groups, then the link and their machine's invite", async () => {
    const fake = new FakeRpc()
    const d = keep(draw((c) => accessPlace(c), {}, fake))
    await until(() => text(d.el).includes("eve@example.com"), "the accounts")
    button(d.el, "Add person").click()
    await until(() => !!flow() && text(flow()).includes("Who are they?"), "the flow")
    fill(flow(), "Name", "Mo Example")
    fill(flow(), "Email", "not an address")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("An email address."), "the email refused")
    await new Promise((r) => setTimeout(r, 0))
    fill(flow(), "Email", "mo@example.com")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("What may they do?"), "the access step")
    ;(flow().querySelector("[role=switch]") as HTMLElement).click()
    flush()
    button(flow(), "Add them").click()
    await until(() => text(flow()).includes("INVITE-LINK"), "the set-up link")
    const groups = fake.w.groups.map((g) => g.id)
    expect(fake.called("Directory.invite")[0]?.input).toMatchObject({
      email: "mo@example.com",
      name: "Mo Example",
      groups: [groups[0]],
      mail: false,
    })
    button(flow(), "Invite their machine").click()
    await until(() => !!flow() && text(flow()).includes("Who it is for"), "the machine's invite")
    expect((flow().querySelector("#mesh-invite-who") as HTMLInputElement).value).toBe("Mo Example's machine")
    button(flow(), "Cancel").click()
    // Closing reloads the accounts; Solid holds the frame until they are in.
    await until(() => !document.body.querySelector(".sp-flow"), "the flow closed")
    await until(() => text(d.el).includes("mo@example.com"), "the new account listed")
  })
})

group("plugins", () => {
  const source = (fake: FakeRpc) => fake.w.sources.find((x) => x.id === "s-2")!
  test("installing: which plugins, the review, then the job", async () => {
    const fake = new FakeRpc()
    let done = 0
    keep(
      draw(
        (c) => () => <InstallFlow ctx={c} target={{ source: source(fake) }} onClose={() => {}} onDone={() => done++} />,
        {},
        fake,
      ),
    )
    await until(() => !!flow() && text(flow()).includes("Which plugins?"), "the flow")
    ;(flow().querySelector("[role=switch]") as HTMLElement).click()
    flush()
    button(flow(), "Review").click()
    await until(() => text(flow()).includes("Choose a plugin."), "nothing chosen")
    await new Promise((r) => setTimeout(r, 0))
    ;(flow().querySelector("[role=switch]") as HTMLElement).click()
    flush()
    button(flow(), "Review").click()
    await until(() => text(flow()).includes("Install them?") && text(flow()).includes("What it may do"), "the review")
    expect(fake.called("Plugins.review")[0]?.input).toMatchObject({ plugins: ["caddy"] })
    button(flow(), "Install").click()
    await until(() => text(flow()).includes("Installed"), "the job done")
    expect(fake.called("Plugins.install")[0]?.input).toMatchObject({ source: "s-2", plugins: [{ plugin: "caddy" }] })
    button(flow(), "Close").click()
    expect(done).toBe(1)
  })
  test("accepting a newer commit starts at its review", async () => {
    const fake = new FakeRpc()
    keep(
      draw(
        (c) => () => (
          <InstallFlow
            ctx={c}
            target={{ source: source(fake), commit: "bbbbbbbbbbbbbbbb", plugins: ["caddy"] }}
            onClose={() => {}}
            onDone={() => {}}
          />
        ),
        {},
        fake,
      ),
    )
    await until(
      () => !!flow() && text(flow()).includes("Accept bbbbbbbbbbbb?") && text(flow()).includes("What it may do"),
      "the review",
    )
    expect(text(flow())).not.toContain("Which plugins?")
    button(flow(), "Accept").click()
    await until(() => text(flow()).includes("Updated"), "the job done")
    expect(fake.called("Sources.accept")[0]?.input).toMatchObject({ source: "s-2", commit: "bbbbbbbbbbbbbbbb" })
  })
})

group("roll-out", () => {
  test("by type or chosen hosts, a review, then the job", async () => {
    const fake = new FakeRpc()
    const base = fake.w.hosts[0]!
    fake.w.hosts.push(
      { ...base, id: "00000000-0000-4000-8000-0000000000a1", name: "forge", type: "nest" },
      { ...base, id: "00000000-0000-4000-8000-0000000000a2", name: "desk", type: "workstation", state: "offline" },
    )
    const d = keep(draw((c) => placed(hostsPlace(c, hostsStore(c))), {}, fake))
    await until(() => text(d.el).includes("forge"), "the hosts")
    button(d.el, "Roll out").click()
    await until(() => !!flow() && text(flow()).includes("Which hosts?"), "the flow")
    expect(text(flow())).not.toContain("web-1")
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Apply 2 hosts?"), "the review of both")
    expect(text(flow())).toContain("Offline now: desk")
    button(flow(), "Back").click()
    await until(() => text(flow()).includes("Which hosts?"), "back")
    ;(flow().querySelector("#rollout-host-00000000-0000-4000-8000-0000000000a1") as HTMLInputElement).click()
    flush()
    button(flow(), "Next").click()
    await until(() => text(flow()).includes("Apply 1 host?"), "the review of one")
    button(flow(), "Roll out").click()
    await until(() => text(flow()).includes("Rolled out"), "the job done")
    expect(fake.called("Actions.rollout")[0]?.input).toMatchObject({
      hosts: ["00000000-0000-4000-8000-0000000000a1"],
      types: [],
      batch: 1,
      stopOnFailure: true,
    })
  })
})
