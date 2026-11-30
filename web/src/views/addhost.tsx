// Adding a host, as a flow (sparrow.flow@1): how it is reached (over SSH from the server, or a command run on it
// with an invite), its name, type and labels, its features, then for SSH the address and how to log in and the
// host key to confirm; a review; then live progress until the host is online and, when its profile applies,
// applied. The SSH route is Hosts.add: the server logs in with its own key or a password given once, which goes
// to the server in that one call and nowhere else.

import { Badge, Button, Callout, Control, createSteps, Field, Flow, Props, State } from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, Match, Show, Switch } from "solid-js"
import type { Catalogue, HostAdded, HostInfo, HostInvited, HostType, PluginInfo, Problem, SshHostKey } from "../api"
import { hostTone, jobDone, joinCommands, labelsText, parseLabels, validHostName, when } from "../format"
import { load } from "../load"
import { describe } from "../rpc"
import { CopyBlock, type Ctx, kinds } from "./common"
import { type FeatureDraft, FeaturePicker, featureDraft } from "./features"
import { Choice, followJob, JobProgress, waitOnline } from "./flows"

type Step = "how" | "host" | "features" | "connect" | "hostkey" | "review" | "progress"
type Route = "ssh" | "invite"
type Auth = "key" | "password"

const LABELS: Record<Step, string> = {
  how: "How",
  host: "Host",
  features: "Features",
  connect: "Connection",
  hostkey: "Host key",
  review: "Review",
  progress: "Adding it",
}

const TYPES: { value: HostType; label: string }[] = [
  { value: "managed", label: "Managed" },
  { value: "nest", label: "Nest" },
  { value: "workstation", label: "Workstation" },
]

const TYPE_HELP: Record<HostType, string> = {
  managed: "Sessions, files, units and logs; not applied",
  nest: "Also applies a profile and hosts machines",
  workstation: "The whole profile: accounts, the desktop and what plugins install",
}

/** A text field of a flow's step. */
function Text(p: {
  id: string
  label: string
  value: string
  onChange: (v: string) => void
  help?: string
  error?: string
  required?: boolean
  mono?: boolean
  secret?: boolean
  placeholder?: string
}) {
  return (
    <Field label={p.label} required={p.required} error={p.error} help={p.help} for={p.id}>
      <Control
        id={p.id}
        spec={{
          key: p.id,
          kind: p.secret ? "secret" : "text",
          title: p.label,
          required: p.required,
          mono: p.mono,
          placeholder: p.placeholder,
        }}
        value={p.value}
        invalid={!!p.error}
        onChange={(v) => p.onChange(String(v ?? ""))}
      />
    </Field>
  )
}

/** The commands that join a host with an invite. */
export function InviteCommands(p: { ctx: Ctx; invited: HostInvited }) {
  const cmds = () => joinCommands(p.invited.invite)
  return (
    <div style={{ display: "flex", "flex-direction": "column", gap: "12px" }}>
      <div class="sp-small">On a machine with nothing installed yet, as root or with sudo:</div>
      <CopyBlock ctx={p.ctx} text={cmds().curl} label="install command" />
      <div class="sp-small">Or, with the rookery binary installed:</div>
      <CopyBlock ctx={p.ctx} text={cmds().shell} label="join command" />
      <div class="sp-small">The invite works once, until {when(p.invited.invite.expiresAt)}. It is shown only now.</div>
    </div>
  )
}

export function AddHostFlow(p: { ctx: Ctx; open: boolean; onClose: () => void; onAdded: () => void }) {
  const k = kinds(p.ctx.ns)
  const api = p.ctx.api
  const hasProfiles = api.has("rookery.profiles")
  const [route, setRoute] = createSignal<Route>()
  const [name, setName] = createSignal("")
  const [type, setType] = createSignal<HostType>("managed")
  const [labels, setLabels] = createSignal("")
  const [hostErrors, setHostErrors] = createSignal<{ name?: string; labels?: string }>({})
  const [features, setFeatures] = createSignal<FeatureDraft>()
  const [problems, setProblems] = createSignal<Problem[]>()
  const [address, setAddress] = createSignal("")
  const [port, setPort] = createSignal("")
  const [user, setUser] = createSignal("root")
  const [auth, setAuth] = createSignal<Auth>("key")
  const [password, setPassword] = createSignal("")
  const [connErrors, setConnErrors] = createSignal<{ address?: string; port?: string; user?: string; password?: string }>({})
  const [hostKey, setHostKey] = createSignal<SshHostKey>()
  const [trusted, setTrusted] = createSignal(false)
  const [added, setAdded] = createSignal<HostAdded>()
  const [invited, setInvited] = createSignal<HostInvited>()
  const [applyJob, setApplyJob] = createSignal<string>()
  const job = followJob(p.ctx)
  const applying = followJob(p.ctx)
  const online = waitOnline(p.ctx)

  const catalogue = load(async () => {
    if (!hasProfiles) return undefined
    const [c, plugins] = await Promise.all([
      api.profiles.catalogue(),
      api.has("rookery.plugins") ? api.plugins.list() : Promise.resolve([] as PluginInfo[]),
    ])
    setFeatures(featureDraft(c, [], () => setProblems(undefined)))
    return { catalogue: c, plugins }
  })
  const takesFeatures = () => hasProfiles && type() !== "managed"
  const steps = createMemo<Step[]>(() => [
    "how",
    "host",
    ...(takesFeatures() ? (["features"] as const) : []),
    ...(route() !== "invite" ? (["connect", "hostkey"] as const) : []),
    "review",
    "progress",
  ])
  const s = createSteps<Step>({ steps, label: (x) => LABELS[x], final: ["progress"], describe })

  const reset = () => {
    job.stop()
    applying.stop()
    online.stop()
    const c = catalogue.value()
    setFeatures(c ? featureDraft(c.catalogue, [], () => setProblems(undefined)) : undefined)
    setRoute(undefined)
    setName("")
    setType("managed")
    setLabels("")
    setHostErrors({})
    setProblems(undefined)
    setAddress("")
    setPort("")
    setUser("root")
    setAuth("key")
    setPassword("")
    setConnErrors({})
    setHostKey(undefined)
    setTrusted(false)
    setAdded(undefined)
    setInvited(undefined)
    setApplyJob(undefined)
    s.reset()
  }
  const hostId = () => added()?.host.id ?? invited()?.host.id
  const finished = () => {
    if (route() === "ssh") {
      const j = job.state()?.job
      return !!j && jobDone(j.state)
    }
    const h = online.host()
    if (!h || h.state !== "online") return false
    if (!applyJob()) return type() === "managed"
    const j = applying.state()?.job
    return !!j && jobDone(j.state)
  }
  const close = () => {
    const id = added()?.job.id ?? applyJob()
    if (id && !finished())
      p.ctx.ui.toast({
        title: `Adding ${name()}`,
        description: "It goes on as a job.",
        tone: "info",
        action: { label: "Follow", run: () => p.ctx.ui.nav.open({ kind: k.job, id, label: "hosts.add" }) },
      })
    reset()
    p.onClose()
  }

  const pick = (r: Route) => {
    setRoute(r)
    void s.next()
  }
  const checkHost = () => {
    const n = name().trim()
    const errs: { name?: string; labels?: string } = {}
    if (!validHostName(n)) errs.name = "1 to 63 letters, digits and -, not starting with -."
    try {
      parseLabels(labels())
    } catch (e) {
      errs.labels = describe(e)
    }
    setHostErrors(errs)
    setName(n)
    return Object.keys(errs).length === 0
  }
  const checkFeatures = async () => {
    const d = features()
    if (!d) return true
    const found = await api.profiles.check({ type: type(), features: d.uses(), settings: {} })
    setProblems(found)
    return found.length === 0
  }
  const checkConnection = async () => {
    const errs: { address?: string; port?: string; user?: string; password?: string } = {}
    const a = address().trim()
    if (!a || /[@\s/]/.test(a)) errs.address = "A name or an IP address, with :port or not, and no user."
    const pt = port().trim()
    if (pt && !(/^\d+$/.test(pt) && Number(pt) >= 1 && Number(pt) <= 65535)) errs.port = "1 to 65535."
    const u = user().trim() || "root"
    if (/[@:\s/'"]/.test(u)) errs.user = "An account name."
    if (auth() === "password" && !password()) errs.password = "The password to log in with once."
    setConnErrors(errs)
    if (Object.keys(errs).length) return false
    setAddress(a)
    setUser(u)
    setTrusted(false)
    setHostKey(await api.hosts.probe(a, pt ? Number(pt) : undefined))
    return true
  }
  const featureUses = () => (takesFeatures() ? (features()?.uses() ?? []) : [])

  const afterOnline = (h: HostInfo) => {
    if (h.type === "managed" || type() === "managed") return
    void s.run(async () => {
      const j = await api.hosts.apply(h.id)
      setApplyJob(j.id)
      applying.start(j.id)
    })
  }
  const submit = () =>
    s.run(async () => {
      const common = { name: name(), type: type(), labels: parseLabels(labels()) }
      if (route() === "invite") {
        const inv = await api.hosts.invite({ ...common, featureUses: featureUses() })
        setInvited(inv)
        p.onAdded()
        s.go("progress")
        const left = new Date(inv.invite.expiresAt).getTime() - Date.now()
        online.start(inv.host.id, afterOnline, Math.max(left, 60_000))
        return
      }
      const pw = auth() === "password" ? new TextEncoder().encode(password()) : undefined
      try {
        const r = await api.hosts.add({
          ...common,
          features: [],
          featureUses: featureUses().length ? featureUses() : undefined,
          target: { address: address(), port: port() ? Number(port()) : undefined },
          user: user() === "root" ? undefined : user(),
          password: pw,
          hostKey: hostKey()!.fingerprint,
        })
        setAdded(r)
        // The password went with that one call; it is not kept here either.
        setPassword("")
        p.onAdded()
        s.go("progress")
        job.start(r.job.id, (j) => {
          if (j.state === "succeeded") online.start(r.host.id, undefined, 10_000)
        })
      } finally {
        pw?.fill(0)
      }
    })
  const retry = () => {
    job.stop()
    online.stop()
    setAdded(undefined)
    s.go("connect")
  }

  const heading = () => {
    switch (s.step()) {
      case "how":
        return "How does the server reach it?"
      case "host":
        return "Name it"
      case "features":
        return `What should the ${type()} run?`
      case "connect":
        return "Log in over SSH"
      case "hostkey":
        return "Is this the host's key?"
      case "review":
        return route() === "invite" ? "Make the invite?" : "Add it?"
      case "progress": {
        if (route() === "invite") {
          const h = online.host()
          if (h?.state === "online") return finished() ? `${name()} is ready` : `Applying ${name()}`
          return `Waiting for ${name()} to join`
        }
        const j = job.state()?.job
        if (!j || !jobDone(j.state)) return `Adding ${name()}`
        return j.state === "succeeded" ? `${name()} is ready` : `${name()} was not added`
      }
    }
  }
  const description = () => {
    switch (s.step()) {
      case "how":
        return "Either way the host ends up running rookeryd, dialing in to the hub. SSH is needed only for this."
      case "host":
        return "Its name in Rookery, what Rookery does with it, and its labels."
      case "features":
        return "Plugin features for its profile, applied once it is online. You can change them later in its profile."
      case "connect":
        return "The server logs in, copies rookery over and runs rookery host join there with a one-time invite."
      case "hostkey":
        return "The server records the key, and refuses the host if it ever answers with another."
      case "review":
        return "Check what will happen."
      case "progress":
        return route() === "invite"
          ? "Run the command on the host. This page follows it until the host is online."
          : "It runs as a job on the server; you can close this and follow it from Jobs."
    }
  }
  const footer = () => {
    switch (s.step()) {
      case "how":
        return undefined
      case "host":
        return (
          <Button variant="primary" onClick={() => void s.next(checkHost)}>
            Next
          </Button>
        )
      case "features":
        return (
          <Button variant="primary" busy={s.busy()} onClick={() => void s.next(checkFeatures)}>
            Next
          </Button>
        )
      case "connect":
        return (
          <Button variant="primary" busy={s.busy()} onClick={() => void s.next(checkConnection)}>
            Read its host key
          </Button>
        )
      case "hostkey":
        return (
          <Button
            variant="primary"
            disabled={!hostKey() || hostKey()!.changed || (!hostKey()!.known && !trusted())}
            onClick={() => void s.next()}
          >
            Next
          </Button>
        )
      case "review":
        return (
          <Button variant="primary" busy={s.busy()} onClick={() => void submit()}>
            {route() === "invite" ? "Make the invite" : "Add it"}
          </Button>
        )
      case "progress": {
        const id = hostId()
        const failed = route() === "ssh" && job.state()?.job?.state === "failed"
        return (
          <>
            <Show when={failed}>
              <Button onClick={retry}>Change the connection</Button>
            </Show>
            <Show when={added()}>
              {(a) => (
                <Button
                  onClick={() => {
                    const jid = a().job.id
                    close()
                    p.ctx.ui.nav.open({ kind: k.job, id: jid, label: a().job.kind })
                  }}
                >
                  Open the job
                </Button>
              )}
            </Show>
            <Show when={finished() && !failed && id}>
              <Button
                variant="primary"
                onClick={() => {
                  const n = name()
                  close()
                  p.ctx.ui.nav.open({ kind: k.host, id: id!, label: n })
                }}
              >
                Open the host
              </Button>
            </Show>
          </>
        )
      }
    }
  }

  return (
    <Flow
      open={p.open}
      onClose={close}
      title="Add a host"
      steps={s.flowSteps()}
      step={s.step()}
      heading={heading()}
      description={description()}
      onBack={s.onBack()}
      closeLabel={s.closeLabel()}
      footer={footer()}
      size={s.is("features") ? "lg" : "md"}
    >
      <Show when={s.error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Switch>
        <Match when={s.is("how")}>
          <Choice
            title="Over SSH, from the server"
            text="The server logs in with its own SSH key, or a password you give once, and installs Rookery. For a server it can reach."
            pressed={route() === "ssh"}
            onPick={() => pick("ssh")}
          />
          <Choice
            title="Run a command on it"
            text="Rookery makes a one-time invite; you run one command on the host. For a laptop, or a machine behind NAT."
            pressed={route() === "invite"}
            onPick={() => pick("invite")}
          />
        </Match>
        <Match when={s.is("host")}>
          <Text
            id="add-host-name"
            label="Name"
            required
            value={name()}
            onChange={setName}
            error={hostErrors().name}
            help="Letters, digits and -, unique among your hosts"
          />
          <Field label="Type" for="add-host-type" help={TYPE_HELP[type()]}>
            <Control
              id="add-host-type"
              spec={{ key: "type", kind: "enum", title: "Type", required: true, segmented: true, options: TYPES }}
              value={type()}
              onChange={(v) => setType(v as HostType)}
            />
          </Field>
          <Text
            id="add-host-labels"
            label="Labels"
            mono
            value={labels()}
            onChange={setLabels}
            error={hostErrors().labels}
            help="key=value, separated by commas"
          />
        </Match>
        <Match when={s.is("features")}>
          <Show when={catalogue.value() && features()} fallback={<div class="sp-muted">Loading the features…</div>}>
            <FeaturePicker
              draft={features()!}
              catalogue={catalogue.value()!.catalogue as Catalogue}
              plugins={catalogue.value()!.plugins}
              type={type()}
              problems={problems()}
            />
          </Show>
          <Show when={problems()?.filter((x) => x.path[0] !== "features" || x.path.length < 2)}>
            {(general) => (
              <Show when={general().length}>
                <Callout tone="danger">
                  <For each={general()}>{(x) => <div>{x.message}</div>}</For>
                </Callout>
              </Show>
            )}
          </Show>
        </Match>
        <Match when={s.is("connect")}>
          <Text
            id="add-host-address"
            label="Address"
            required
            mono
            value={address()}
            onChange={setAddress}
            error={connErrors().address}
            placeholder="203.0.113.7 or web-1.example.net"
            help="As the server reaches it"
          />
          <Text
            id="add-host-port"
            label="Port"
            mono
            value={port()}
            onChange={setPort}
            error={connErrors().port}
            placeholder="22"
          />
          <Text
            id="add-host-user"
            label="User"
            mono
            value={user()}
            onChange={setUser}
            error={connErrors().user}
            help="root, or an account with sudo without a password, which sessions then act as"
          />
          <Field label="Log in with" for="add-host-auth">
            <Control
              id="add-host-auth"
              spec={{
                key: "auth",
                kind: "enum",
                title: "Log in with",
                required: true,
                segmented: true,
                options: [
                  { value: "key", label: "The server's key" },
                  { value: "password", label: "A password, once" },
                ],
              }}
              value={auth()}
              onChange={(v) => setAuth(v as Auth)}
            />
          </Field>
          <Show when={auth() === "password"} fallback={<ServerKey ctx={p.ctx} user={user().trim() || "root"} />}>
            <Text
              id="add-host-password"
              label="Password"
              required
              secret
              value={password()}
              onChange={setPassword}
              error={connErrors().password}
              help="Used once to install the server's key, then forgotten. It is not stored or logged."
            />
          </Show>
        </Match>
        <Match when={s.is("hostkey")}>
          <Show when={hostKey()}>
            {(hk) => (
              <>
                <Props
                  items={[
                    { label: "Host", value: hk().address, mono: true },
                    { label: "Key", value: hk().algorithm, mono: true },
                    { label: "Fingerprint", value: hk().fingerprint, mono: true },
                  ]}
                />
                <Switch>
                  <Match when={hk().changed}>
                    <Callout tone="danger" title="The host answers with another key than the one recorded">
                      Someone may be in the way, or the host was reinstalled. If it was, remove its line from{" "}
                      {hk().knownHostsFile} on the server, then try again.
                    </Callout>
                  </Match>
                  <Match when={hk().known}>
                    <Callout tone="ok">The server has logged in to this host before, with this key.</Callout>
                  </Match>
                  <Match when>
                    <Callout tone="warn" title="The server has not seen this host before">
                      Compare the fingerprint with the host's own, on its console: ssh-keygen -lf /etc/ssh/ssh_host_
                      {hk().algorithm.replace(/^ssh-/, "")}_key.pub
                    </Callout>
                    <Field label="It matches" for="add-host-trust" inline>
                      <Control
                        id="add-host-trust"
                        spec={{ key: "trust", kind: "boolean", title: "It matches" }}
                        value={trusted()}
                        onChange={(v) => setTrusted(v === true)}
                      />
                    </Field>
                  </Match>
                </Switch>
              </>
            )}
          </Show>
        </Match>
        <Match when={s.is("review")}>
          <Props
            items={[
              { label: "Name", value: name() },
              { label: "Type", value: type() },
              { label: "Labels", value: labelsText(parseLabelsSafe(labels())) || "none" },
              ...(takesFeatures()
                ? [
                    {
                      label: "Features",
                      value:
                        (features()?.entries() ?? [])
                          .map(
                            (e) => catalogue.value()?.catalogue.features.find((f) => f.feature === e.feature)?.label ?? e.feature,
                          )
                          .join(", ") || "none",
                    },
                  ]
                : []),
              ...(route() === "ssh"
                ? [
                    { label: "SSH", value: `${user()}@${address()}${port() ? `:${port()}` : ""}`, mono: true },
                    { label: "Logs in with", value: auth() === "password" ? "a password, once" : "the server's key" },
                    { label: "Host key", value: hostKey()?.fingerprint ?? "", mono: true },
                  ]
                : [{ label: "Joins with", value: "a one-time invite, for an hour" }]),
            ]}
          />
        </Match>
        <Match when={s.is("progress")}>
          <Show when={invited()}>
            {(inv) => (
              <>
                <Show when={online.host()?.state !== "online"}>
                  <InviteCommands ctx={p.ctx} invited={inv()} />
                </Show>
                <div style={{ display: "flex", gap: "8px", "align-items": "center" }}>
                  <State tone={hostTone(online.host()?.state ?? "pending")}>{online.host()?.state ?? "pending"}</State>
                  <Show when={online.gaveUp()}>
                    <span class="sp-muted">The invite has expired. Close this and add the host again.</span>
                  </Show>
                </div>
                <Show when={applyJob()}>
                  <JobProgress job={applying.state()} extra={<Badge>apply</Badge>} />
                </Show>
              </>
            )}
          </Show>
          <Show when={added()}>
            <JobProgress
              job={job.state()}
              waiting="Waiting for the job…"
              extra={<Show when={online.host()}>{(h) => <State tone={hostTone(h().state)}>host {h().state}</State>}</Show>}
            />
          </Show>
        </Match>
      </Switch>
    </Flow>
  )
}

const parseLabelsSafe = (s: string) => {
  try {
    return parseLabels(s)
  } catch {
    return {}
  }
}

/** The server's SSH key, to put in the host's authorized_keys before it logs in with it. */
function ServerKey(p: { ctx: Ctx; user: string }) {
  const key = load(() => p.ctx.api.hosts.sshKey())
  const home = () => (p.user === "root" ? "/root" : `~${p.user}`)
  return (
    <Show
      when={key.value()}
      fallback={
        <Show when={key.error()} fallback={<div class="sp-muted">Loading the server's key…</div>}>
          {(e) => (
            <Callout tone="warn" title="The server's key is not available">
              {e()}
            </Callout>
          )}
        </Show>
      }
    >
      {(k) => (
        <div style={{ display: "flex", "flex-direction": "column", gap: "8px" }}>
          <div class="sp-small">
            Put the server's public key in {home()}/.ssh/authorized_keys on the host. Its fingerprint is {k().fingerprint}.
          </div>
          <CopyBlock ctx={p.ctx} text={k().publicKey} label="the server's public key" />
          <div class="sp-small">Or in one go, on the host as {p.user}:</div>
          <CopyBlock
            ctx={p.ctx}
            text={`mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${k().publicKey}' >> ~/.ssh/authorized_keys`}
            label="the command that adds it"
          />
        </div>
      )}
    </Show>
  )
}
