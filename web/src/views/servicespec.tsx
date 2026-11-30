// A service's spec as the console edits it (rookery.services@1 ServiceSpec): a draft of plain strings that the
// new-service flow and the Settings tab share, its checks, and the editors of its parts. The draft turns into a
// ServiceSpec only when it is saved, so a half-typed port or path never reaches the server.

import type { FieldOption, FieldSpec } from "@aiviarium/sparrow-client/ui"
import { Button, Callout, Control, Field, IconButton } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createUniqueId, For, Show } from "solid-js"
import type { MountKind, PortBind, RestartPolicy, ServiceSpec, Volume } from "../api"
import type { Protocol } from "../generated"

export interface PortRow {
  key: number
  container: string
  host: string
  protocol: Protocol
  bind: PortBind
}

export interface MountRow {
  key: number
  kind: MountKind
  /** For named: the volume, existing or new. */
  volume: string
  /** For named: make the volume, with owner, before the service. */
  create: boolean
  owner: string
  /** For bind: the host path. */
  source: string
  target: string
  readOnly: boolean
  /** For tmpfs: MiB. */
  sizeMiB: string
}

export interface EnvRow {
  key: number
  name: string
  /** The value is a secret's name, not the value. */
  secret: boolean
  value: string
}

export interface FileRow {
  key: number
  path: string
  content: string
  mode: string
}

export interface Draft {
  image: string
  digest: string
  command: string
  entrypoint: string
  ports: PortRow[]
  mounts: MountRow[]
  env: EnvRow[]
  files: FileRow[]
  restart: RestartPolicy
  health: string
  healthIntervalS: string
  healthTimeoutS: string
  healthRetries: string
  healthStartS: string
  cpus: string
  memoryMiB: string
  user: string
  workdir: string
  useCompose: boolean
  compose: string
}

let nextKey = 1
/** A key for a new row, unique in the page. */
export const rowKey = () => nextKey++

export function emptyDraft(): Draft {
  return {
    image: "",
    digest: "",
    command: "",
    entrypoint: "",
    ports: [],
    mounts: [],
    env: [],
    files: [],
    restart: "unlessStopped",
    health: "",
    healthIntervalS: "",
    healthTimeoutS: "",
    healthRetries: "",
    healthStartS: "",
    cpus: "",
    memoryMiB: "",
    user: "",
    workdir: "",
    useCompose: false,
    compose: "",
  }
}

export const newPort = (): PortRow => ({ key: rowKey(), container: "", host: "", protocol: "tcp", bind: "mesh" })
export const newMount = (): MountRow => ({
  key: rowKey(),
  kind: "named",
  volume: "",
  create: false,
  owner: "",
  source: "",
  target: "",
  readOnly: false,
  sizeMiB: "",
})
export const newEnv = (): EnvRow => ({ key: rowKey(), name: "", secret: false, value: "" })
export const newFile = (): FileRow => ({ key: rowKey(), path: "", content: "", mode: "" })

// ---- Names

const ADJECTIVES = [
  "amber",
  "brave",
  "calm",
  "deft",
  "eager",
  "fair",
  "gentle",
  "hardy",
  "keen",
  "lively",
  "merry",
  "noble",
  "quick",
  "quiet",
  "rapid",
  "sly",
  "steady",
  "swift",
  "tidy",
  "vivid",
  "warm",
  "wise",
  "bold",
  "bright",
]
const NOUNS = [
  "otter",
  "heron",
  "finch",
  "badger",
  "lynx",
  "marten",
  "osprey",
  "plover",
  "raven",
  "robin",
  "stoat",
  "swift",
  "tern",
  "vole",
  "wren",
  "kestrel",
  "egret",
  "ibis",
  "magpie",
  "lark",
  "puffin",
  "crane",
  "dove",
  "hare",
]

/** An adjective-noun name, such as calm-heron. */
export function generatedName(random: () => number = Math.random): string {
  const pick = (l: readonly string[]) => l[Math.floor(random() * l.length) % l.length]!
  return `${pick(ADJECTIVES)}-${pick(NOUNS)}`
}

// ---- Commands as text

/** Words of a command line: spaces split them, quotes and backslashes keep them together. */
export function parseArgs(s: string): string[] {
  const out: string[] = []
  let cur = ""
  let has = false
  let quote: '"' | "'" | undefined
  for (let i = 0; i < s.length; i++) {
    const c = s[i]!
    if (quote) {
      if (c === quote) quote = undefined
      else if (c === "\\" && quote === '"' && i + 1 < s.length) cur += s[++i]
      else cur += c
    } else if (c === '"' || c === "'") {
      quote = c
      has = true
    } else if (c === "\\" && i + 1 < s.length) {
      cur += s[++i]
      has = true
    } else if (/\s/.test(c)) {
      if (has || cur) out.push(cur)
      cur = ""
      has = false
    } else {
      cur += c
      has = true
    }
  }
  if (has || cur) out.push(cur)
  return out
}

/** A command as text that parseArgs gives back. */
export function formatArgs(args: readonly string[]): string {
  return args.map((a) => (a === "" ? "''" : /[\s"'\\]/.test(a) ? `'${a.replace(/'/g, `'"'"'`)}'` : a)).join(" ")
}

// ---- Checks

export const SERVICE_NAME = /^[a-z0-9][a-z0-9-]{0,62}$/
const VOLUME_NAME = /^[A-Za-z0-9][A-Za-z0-9_.-]*$/
const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/
const DIGEST = /^sha256:[0-9a-f]{64}$/
const OWNER = /^\d+(:\d+)?$/

export function nameProblem(name: string): string | undefined {
  return SERVICE_NAME.test(name) ? undefined : "1 to 63 lowercase letters, digits and -, not starting with -."
}

const port = (s: string) => {
  const n = Number(s)
  return /^\d+$/.test(s.trim()) && n >= 1 && n <= 65535 ? n : undefined
}
const absolute = (s: string) => s.startsWith("/")
const positive = (s: string) => {
  const n = Number(s)
  return s.trim() !== "" && Number.isFinite(n) && n > 0 ? n : undefined
}
const MIB = 1024 * 1024

/** What a step of the draft has wrong, by field path such as ports.3.container (3 is the row's key). */
export type Problems = Record<string, string>

export function imageProblems(d: Draft): Problems {
  const out: Problems = {}
  if (!d.useCompose && !d.image.trim()) out.image = "Required."
  if (d.digest.trim() && !DIGEST.test(d.digest.trim())) out.digest = "sha256: and 64 hex digits."
  return out
}

export function portProblems(d: Draft): Problems {
  const out: Problems = {}
  const seen = new Set<string>()
  for (const r of d.ports) {
    if (!port(r.container)) out[`ports.${r.key}.container`] = "1 to 65535."
    if (r.host.trim() && !port(r.host)) out[`ports.${r.key}.host`] = "1 to 65535."
    const at = `${r.bind}/${r.protocol}/${(r.host.trim() || r.container).trim()}`
    if (seen.has(at)) out[`ports.${r.key}.host`] = "Published twice."
    seen.add(at)
  }
  return out
}

export function mountProblems(d: Draft): Problems {
  const out: Problems = {}
  for (const r of d.mounts) {
    if (!absolute(r.target)) out[`mounts.${r.key}.target`] = "An absolute path."
    if (r.kind === "named") {
      if (!r.volume) out[`mounts.${r.key}.volume`] = r.create ? "Required." : "Pick a volume."
      else if (!VOLUME_NAME.test(r.volume)) out[`mounts.${r.key}.volume`] = "Letters, digits, _, . and -."
      if (r.create && r.owner.trim() && !OWNER.test(r.owner.trim())) out[`mounts.${r.key}.owner`] = "uid or uid:gid."
    }
    if (r.kind === "bind" && !absolute(r.source)) out[`mounts.${r.key}.source`] = "An absolute path."
    if (r.kind === "tmpfs" && r.sizeMiB.trim() && !positive(r.sizeMiB)) out[`mounts.${r.key}.size`] = "A size in MiB."
  }
  return out
}

export function envProblems(d: Draft): Problems {
  const out: Problems = {}
  const seen = new Set<string>()
  for (const r of d.env) {
    if (!ENV_NAME.test(r.name)) out[`env.${r.key}.name`] = "Letters, digits and _, not starting with a digit."
    else if (seen.has(r.name)) out[`env.${r.key}.name`] = "Set twice."
    seen.add(r.name)
    if (r.secret && !r.value) out[`env.${r.key}.value`] = "Pick a secret."
  }
  return out
}

export function fileProblems(d: Draft): Problems {
  const out: Problems = {}
  for (const r of d.files) {
    if (!absolute(r.path)) out[`files.${r.key}.path`] = "An absolute path."
    if (r.mode.trim() && !/^0?[0-7]{3}$/.test(r.mode.trim())) out[`files.${r.key}.mode`] = "Octal, such as 0644."
  }
  return out
}

export function runtimeProblems(d: Draft): Problems {
  const out: Problems = {}
  const opt = (key: string, v: string, what = "A positive number.") => {
    if (v.trim() && !positive(v)) out[key] = what
  }
  opt("cpus", d.cpus)
  opt("memory", d.memoryMiB, "A size in MiB.")
  opt("healthInterval", d.healthIntervalS, "Seconds.")
  opt("healthTimeout", d.healthTimeoutS, "Seconds.")
  opt("healthStart", d.healthStartS, "Seconds.")
  if (d.healthRetries.trim() && !/^\d+$/.test(d.healthRetries.trim())) out.healthRetries = "A whole number."
  if (d.workdir.trim() && !absolute(d.workdir.trim())) out.workdir = "An absolute path."
  if (d.useCompose && !d.compose.trim()) out.compose = "Required."
  return out
}

export function draftProblems(d: Draft): Problems {
  return {
    ...imageProblems(d),
    ...portProblems(d),
    ...mountProblems(d),
    ...envProblems(d),
    ...fileProblems(d),
    ...runtimeProblems(d),
  }
}

// ---- Draft and spec

const opt = (s: string) => (s.trim() ? s.trim() : undefined)
const secs = (s: string) => (positive(s) ? Math.round(positive(s)! * 1000) : undefined)
const ofMs = (ms?: number) => (ms === undefined ? "" : String(ms / 1000))

/** The spec a draft makes. Check it with draftProblems first. */
export function toSpec(d: Draft): ServiceSpec {
  const health = d.health.trim()
  return {
    image: d.image.trim(),
    digest: opt(d.digest),
    command: parseArgs(d.command),
    entrypoint: parseArgs(d.entrypoint),
    env: d.env.map((r) => ({
      name: r.name,
      value: r.secret ? { variant: "secret", value: { name: r.value } } : { variant: "literal", value: r.value },
    })),
    ports: d.ports.map((r) => ({
      container: port(r.container) ?? 0,
      host: port(r.host),
      protocol: r.protocol,
      bind: r.bind,
    })),
    mounts: d.mounts.map((r) => ({
      kind: r.kind,
      target: r.target.trim(),
      volume: r.kind === "named" ? r.volume : undefined,
      source: r.kind === "bind" ? r.source.trim() : undefined,
      readOnly: r.kind === "tmpfs" ? false : r.readOnly,
      sizeBytes: r.kind === "tmpfs" && positive(r.sizeMiB) ? Math.round(positive(r.sizeMiB)! * MIB) : undefined,
    })),
    files: d.files.map((r) => ({
      path: r.path.trim(),
      content: r.content,
      mode: r.mode.trim() ? Number.parseInt(r.mode.trim(), 8) : undefined,
    })),
    restart: d.restart,
    health: health
      ? {
          command: [health],
          intervalMs: secs(d.healthIntervalS),
          timeoutMs: secs(d.healthTimeoutS),
          retries: d.healthRetries.trim() ? Number(d.healthRetries) : undefined,
          startPeriodMs: secs(d.healthStartS),
        }
      : undefined,
    cpus: positive(d.cpus),
    memoryBytes: positive(d.memoryMiB) ? Math.round(positive(d.memoryMiB)! * MIB) : undefined,
    user: opt(d.user),
    workdir: opt(d.workdir),
    compose: d.useCompose ? d.compose : undefined,
  }
}

/** A draft of a saved spec. */
export function fromSpec(s: ServiceSpec): Draft {
  const h = s.health
  return {
    image: s.image,
    digest: s.digest ?? "",
    command: formatArgs(s.command),
    entrypoint: formatArgs(s.entrypoint),
    ports: s.ports.map((p) => ({
      key: rowKey(),
      container: String(p.container),
      host: p.host === undefined ? "" : String(p.host),
      protocol: p.protocol ?? "tcp",
      bind: p.bind ?? "mesh",
    })),
    mounts: s.mounts.map((m) => ({
      key: rowKey(),
      kind: m.kind,
      volume: m.volume ?? "",
      create: false,
      owner: "",
      source: m.source ?? "",
      target: m.target,
      readOnly: m.readOnly,
      sizeMiB: m.sizeBytes === undefined ? "" : String(m.sizeBytes / MIB),
    })),
    env: s.env.map((e) => ({
      key: rowKey(),
      name: e.name,
      secret: e.value.variant === "secret",
      value: e.value.variant === "secret" ? e.value.value.name : e.value.value,
    })),
    files: s.files.map((f) => ({
      key: rowKey(),
      path: f.path,
      content: f.content,
      mode: f.mode === undefined ? "" : `0${f.mode.toString(8)}`,
    })),
    restart: s.restart ?? "unlessStopped",
    health: h ? (h.command.length === 1 ? h.command[0]! : formatArgs(h.command)) : "",
    healthIntervalS: ofMs(h?.intervalMs),
    healthTimeoutS: ofMs(h?.timeoutMs),
    healthRetries: h?.retries === undefined ? "" : String(h.retries),
    healthStartS: ofMs(h?.startPeriodMs),
    cpus: s.cpus === undefined ? "" : String(s.cpus),
    memoryMiB: s.memoryBytes === undefined ? "" : String(s.memoryBytes / MIB),
    user: s.user ?? "",
    workdir: s.workdir ?? "",
    useCompose: s.compose !== undefined,
    compose: s.compose ?? "",
  }
}

/** The new volumes a draft makes before its service, with their owners. */
export function newVolumes(d: Draft): { name: string; owner?: string }[] {
  const seen = new Set<string>()
  return d.mounts
    .filter((m) => m.kind === "named" && m.create && !seen.has(m.volume) && seen.add(m.volume))
    .map((m) => ({ name: m.volume, owner: opt(m.owner) }))
}

// ---- Words for people

const BIND_WORD: Record<PortBind, string> = { mesh: "mesh", local: "local", public: "public" }

/** 8080 → mesh 80/tcp. */
export function portText(p: ServiceSpec["ports"][number]): string {
  return `${p.container}/${p.protocol ?? "tcp"} on ${BIND_WORD[p.bind ?? "mesh"]} ${p.host ?? p.container}`
}

export function mountText(m: ServiceSpec["mounts"][number]): string {
  const src = m.kind === "named" ? m.volume : m.kind === "bind" ? m.source : "tmpfs"
  return `${src} → ${m.target}${m.readOnly ? " (read-only)" : ""}`
}

export function envText(e: ServiceSpec["env"][number]): string {
  return e.value.variant === "secret" ? `${e.name} = secret ${e.value.value.name}` : `${e.name} = ${e.value.value}`
}

/** What changed from one spec to the next, in a few words; empty when nothing a person sees did. */
export function specChanges(prev: ServiceSpec | undefined, next: ServiceSpec): string {
  if (!prev) return "first"
  const out: string[] = []
  const img = (s: ServiceSpec) => `${s.image}${s.digest ? `@${s.digest}` : ""}`
  if (img(prev) !== img(next)) out.push(`image ${img(next)}`)
  const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
  if (!same(prev.command, next.command) || !same(prev.entrypoint, next.entrypoint)) out.push("command")
  if (!same(prev.ports, next.ports)) out.push("ports")
  if (!same(prev.mounts, next.mounts)) out.push("volumes")
  if (!same(prev.env, next.env)) out.push("environment")
  if (!same(prev.files, next.files)) out.push("files")
  if (!same(prev.health, next.health) || prev.restart !== next.restart) out.push("health")
  if (prev.cpus !== next.cpus || prev.memoryBytes !== next.memoryBytes) out.push("limits")
  if (prev.user !== next.user || prev.workdir !== next.workdir) out.push("user")
  if (prev.compose !== next.compose) out.push("compose")
  return out.join(", ")
}

// ---- Editors

/** A draft being edited: read it, and change it with a function of the old one. */
export interface DraftEdit {
  draft: () => Draft
  update: (f: (d: Draft) => Draft) => void
  problems: () => Problems
}

type ListKey = "ports" | "mounts" | "env" | "files"
type RowOf<K extends ListKey> = Draft[K][number]

function setRow<K extends ListKey>(e: DraftEdit, list: K, key: number, patch: Partial<RowOf<K>>) {
  e.update((d) => ({ ...d, [list]: (d[list] as RowOf<K>[]).map((r) => (r.key === key ? { ...r, ...patch } : r)) }))
}
function addRow<K extends ListKey>(e: DraftEdit, list: K, row: RowOf<K>) {
  e.update((d) => ({ ...d, [list]: [...(d[list] as RowOf<K>[]), row] }))
}
function removeRow(e: DraftEdit, list: ListKey, key: number) {
  e.update((d) => ({ ...d, [list]: (d[list] as { key: number }[]).filter((r) => r.key !== key) }))
}

/** A text, number or choice field with its label and its problem. */
export function TextField(p: {
  label: string
  value: string
  onChange: (v: string) => void
  error?: string
  help?: string
  placeholder?: string
  mono?: boolean
  required?: boolean
  long?: boolean
}) {
  const id = createUniqueId()
  const spec = (): FieldSpec => ({
    key: id,
    kind: p.long ? "longtext" : "text",
    title: p.label,
    placeholder: p.placeholder,
    mono: p.mono,
    required: p.required,
  })
  return (
    <Field label={p.label} for={id} error={p.error} help={p.help} required={p.required}>
      <Control id={id} spec={spec()} value={p.value} invalid={!!p.error} onChange={(v) => p.onChange(String(v ?? ""))} />
    </Field>
  )
}

export function ChoiceField<V extends string>(p: {
  label: string
  value: V
  options: FieldOption[]
  onChange: (v: V) => void
  segmented?: boolean
  error?: string
  help?: string
}) {
  const id = createUniqueId()
  return (
    <Field label={p.label} for={id} error={p.error} help={p.help}>
      <Control
        id={id}
        spec={{ key: id, kind: "enum", title: p.label, required: true, segmented: p.segmented, options: p.options }}
        value={p.value}
        invalid={!!p.error}
        onChange={(v) => p.onChange(String(v ?? "") as V)}
      />
    </Field>
  )
}

export function SwitchField(p: { label: string; value: boolean; onChange: (v: boolean) => void }) {
  const id = createUniqueId()
  return (
    <Field label={p.label} for={id} inline>
      <Control id={id} spec={{ key: id, kind: "boolean", title: p.label }} value={p.value} onChange={(v) => p.onChange(!!v)} />
    </Field>
  )
}

/** A row of a list: its title, a remove button and its fields. */
function RowCard(p: { title: string; onRemove: () => void; children: JSX.Element }) {
  return (
    <li class="sp-option sp-option--on" aria-label={p.title}>
      <div class="sp-option__head">
        <div class="sp-option__text">
          <div class="sp-option__title">{p.title}</div>
        </div>
        <IconButton icon="trash" size="sm" label={`Remove ${p.title}`} onClick={() => p.onRemove()} />
      </div>
      <div class="sp-option__body">{p.children}</div>
    </li>
  )
}

function RowList(p: { add: string; onAdd: () => void; children: JSX.Element }) {
  return (
    <div class="sp-options">
      <ul class="sp-options__list">{p.children}</ul>
      <div>
        <Button size="sm" icon="plus" onClick={() => p.onAdd()}>
          {p.add}
        </Button>
      </div>
    </div>
  )
}

const PROTOCOLS: FieldOption[] = [
  { value: "tcp", label: "TCP" },
  { value: "udp", label: "UDP" },
]
const BINDS: FieldOption[] = [
  { value: "mesh", label: "Mesh" },
  { value: "local", label: "Local" },
  { value: "public", label: "Public" },
]

export function ImageEditor(p: { edit: DraftEdit; entrypoint?: boolean }) {
  const d = () => p.edit.draft()
  const set = (patch: Partial<Draft>) => p.edit.update((x) => ({ ...x, ...patch }))
  return (
    <>
      <TextField
        label="Image"
        required
        mono
        placeholder="nginx:1.27"
        value={d().image}
        error={p.edit.problems().image}
        onChange={(v) => set({ image: v })}
      />
      <TextField
        label="Digest"
        mono
        placeholder="sha256:…"
        help="Pins the image"
        value={d().digest}
        error={p.edit.problems().digest}
        onChange={(v) => set({ digest: v })}
      />
      <TextField label="Command" mono placeholder="From the image" value={d().command} onChange={(v) => set({ command: v })} />
      <Show when={p.entrypoint}>
        <TextField
          label="Entrypoint"
          mono
          placeholder="From the image"
          value={d().entrypoint}
          onChange={(v) => set({ entrypoint: v })}
        />
      </Show>
    </>
  )
}

export function PortsEditor(p: { edit: DraftEdit }) {
  const err = (key: number, f: string) => p.edit.problems()[`ports.${key}.${f}`]
  return (
    <RowList add="Add port" onAdd={() => addRow(p.edit, "ports", newPort())}>
      <For each={p.edit.draft().ports} keyed={(r: PortRow) => r.key}>
        {(r, i) => (
          <RowCard title={`Port ${i() + 1}`} onRemove={() => removeRow(p.edit, "ports", r().key)}>
            <div class="sp-form__pair">
              <TextField
                label="Container port"
                mono
                value={r().container}
                error={err(r().key, "container")}
                onChange={(v) => setRow(p.edit, "ports", r().key, { container: v })}
              />
              <TextField
                label="Host port"
                mono
                placeholder={r().container || "The container's"}
                value={r().host}
                error={err(r().key, "host")}
                onChange={(v) => setRow(p.edit, "ports", r().key, { host: v })}
              />
            </div>
            <div class="sp-form__pair">
              <ChoiceField
                label="Protocol"
                segmented
                options={PROTOCOLS}
                value={r().protocol}
                onChange={(v) => setRow(p.edit, "ports", r().key, { protocol: v as Protocol })}
              />
              <ChoiceField
                label="Bind"
                segmented
                options={BINDS}
                value={r().bind}
                onChange={(v) => setRow(p.edit, "ports", r().key, { bind: v as PortBind })}
              />
            </div>
            <Show when={r().bind === "public"}>
              <Callout tone="warn">Docker bypasses the host's firewall for public ports.</Callout>
            </Show>
          </RowCard>
        )}
      </For>
    </RowList>
  )
}

const KINDS: FieldOption[] = [
  { value: "named", label: "Named" },
  { value: "bind", label: "Bind" },
  { value: "tmpfs", label: "Tmpfs" },
]
/** The volume picker's value for a volume made with the service. */
const NEW_VOLUME = "\u0000new"

export function VolumesEditor(p: { edit: DraftEdit; volumes: readonly Volume[] }) {
  const err = (key: number, f: string) => p.edit.problems()[`mounts.${key}.${f}`]
  const options = (r: MountRow): FieldOption[] => {
    const names = p.volumes.map((v) => v.name)
    if (r.volume && !r.create && !names.includes(r.volume)) names.push(r.volume)
    return [...names.sort().map((n) => ({ value: n })), { value: NEW_VOLUME, label: "New volume" }]
  }
  return (
    <RowList add="Add volume" onAdd={() => addRow(p.edit, "mounts", { ...newMount(), create: p.volumes.length === 0 })}>
      <For each={p.edit.draft().mounts} keyed={(r: MountRow) => r.key}>
        {(r, i) => (
          <RowCard title={`Volume ${i() + 1}`} onRemove={() => removeRow(p.edit, "mounts", r().key)}>
            <ChoiceField
              label="Kind"
              segmented
              options={KINDS}
              value={r().kind}
              onChange={(v) => setRow(p.edit, "mounts", r().key, { kind: v as MountKind })}
            />
            <Show when={r().kind === "named"}>
              <ChoiceField
                label="Volume"
                options={options(r())}
                value={r().create ? NEW_VOLUME : r().volume}
                error={r().create ? undefined : err(r().key, "volume")}
                onChange={(v) =>
                  setRow(
                    p.edit,
                    "mounts",
                    r().key,
                    v === NEW_VOLUME ? { create: true, volume: "" } : { create: false, volume: v },
                  )
                }
              />
              <Show when={r().create}>
                <div class="sp-form__pair">
                  <TextField
                    label="Volume name"
                    mono
                    value={r().volume}
                    error={err(r().key, "volume")}
                    onChange={(v) => setRow(p.edit, "mounts", r().key, { volume: v })}
                  />
                  <TextField
                    label="Owner"
                    mono
                    placeholder="uid:gid"
                    value={r().owner}
                    error={err(r().key, "owner")}
                    onChange={(v) => setRow(p.edit, "mounts", r().key, { owner: v })}
                  />
                </div>
              </Show>
            </Show>
            <Show when={r().kind === "bind"}>
              <TextField
                label="Host path"
                mono
                placeholder="/srv/data"
                value={r().source}
                error={err(r().key, "source")}
                onChange={(v) => setRow(p.edit, "mounts", r().key, { source: v })}
              />
            </Show>
            <TextField
              label="Target path"
              mono
              placeholder="/data"
              value={r().target}
              error={err(r().key, "target")}
              onChange={(v) => setRow(p.edit, "mounts", r().key, { target: v })}
            />
            <Show
              when={r().kind !== "tmpfs"}
              fallback={
                <TextField
                  label="Size"
                  mono
                  placeholder="MiB, no limit"
                  value={r().sizeMiB}
                  error={err(r().key, "size")}
                  onChange={(v) => setRow(p.edit, "mounts", r().key, { sizeMiB: v })}
                />
              }
            >
              <SwitchField
                label="Read-only"
                value={r().readOnly}
                onChange={(v) => setRow(p.edit, "mounts", r().key, { readOnly: v })}
              />
            </Show>
          </RowCard>
        )}
      </For>
    </RowList>
  )
}

export function EnvEditor(p: { edit: DraftEdit; secrets?: readonly string[]; onNewSecret?: (row: number) => void }) {
  const err = (key: number, f: string) => p.edit.problems()[`env.${key}.${f}`]
  const options = (r: EnvRow): FieldOption[] => {
    const names = [...(p.secrets ?? [])]
    if (r.value && !names.includes(r.value)) names.push(r.value)
    return names.sort().map((n) => ({ value: n }))
  }
  return (
    <RowList add="Add variable" onAdd={() => addRow(p.edit, "env", newEnv())}>
      <For each={p.edit.draft().env} keyed={(r: EnvRow) => r.key}>
        {(r, i) => (
          <RowCard title={r().name || `Variable ${i() + 1}`} onRemove={() => removeRow(p.edit, "env", r().key)}>
            <TextField
              label="Name"
              mono
              value={r().name}
              error={err(r().key, "name")}
              onChange={(v) => setRow(p.edit, "env", r().key, { name: v })}
            />
            <Show when={p.secrets}>
              <ChoiceField
                label="From"
                segmented
                options={[
                  { value: "literal", label: "Value" },
                  { value: "secret", label: "Secret" },
                ]}
                value={r().secret ? "secret" : "literal"}
                onChange={(v) => setRow(p.edit, "env", r().key, { secret: v === "secret", value: "" })}
              />
            </Show>
            <Show
              when={r().secret}
              fallback={
                <TextField label="Value" mono value={r().value} onChange={(v) => setRow(p.edit, "env", r().key, { value: v })} />
              }
            >
              <div class="sp-form__row">
                <div style={{ flex: "1", "min-width": "0" }}>
                  <ChoiceField
                    label="Secret"
                    options={options(r())}
                    value={r().value}
                    error={err(r().key, "value")}
                    onChange={(v) => setRow(p.edit, "env", r().key, { value: v })}
                  />
                </div>
                <Show when={p.onNewSecret}>
                  <Button size="sm" icon="plus" onClick={() => p.onNewSecret?.(r().key)}>
                    New secret
                  </Button>
                </Show>
              </div>
            </Show>
          </RowCard>
        )}
      </For>
    </RowList>
  )
}

/** Sets a row's secret, once a new one is made. */
export function setEnvSecret(e: DraftEdit, row: number, name: string) {
  setRow(e, "env", row, { secret: true, value: name })
}

export function FilesEditor(p: { edit: DraftEdit }) {
  const err = (key: number, f: string) => p.edit.problems()[`files.${key}.${f}`]
  return (
    <RowList add="Add file" onAdd={() => addRow(p.edit, "files", newFile())}>
      <For each={p.edit.draft().files} keyed={(r: FileRow) => r.key}>
        {(r, i) => (
          <RowCard title={r().path || `File ${i() + 1}`} onRemove={() => removeRow(p.edit, "files", r().key)}>
            <div class="sp-form__pair">
              <TextField
                label="Path"
                mono
                placeholder="/etc/app.conf"
                value={r().path}
                error={err(r().key, "path")}
                onChange={(v) => setRow(p.edit, "files", r().key, { path: v })}
              />
              <TextField
                label="Mode"
                mono
                placeholder="0644"
                value={r().mode}
                error={err(r().key, "mode")}
                onChange={(v) => setRow(p.edit, "files", r().key, { mode: v })}
              />
            </div>
            <TextField
              label="Content"
              mono
              long
              value={r().content}
              onChange={(v) => setRow(p.edit, "files", r().key, { content: v })}
            />
          </RowCard>
        )}
      </For>
    </RowList>
  )
}

const RESTARTS: FieldOption[] = [
  { value: "unlessStopped", label: "Unless stopped" },
  { value: "always", label: "Always" },
  { value: "onFailure", label: "On failure" },
  { value: "no", label: "Never" },
]

export function RuntimeEditor(p: { edit: DraftEdit }) {
  const d = () => p.edit.draft()
  const e = () => p.edit.problems()
  const set = (patch: Partial<Draft>) => p.edit.update((x) => ({ ...x, ...patch }))
  return (
    <>
      <ChoiceField
        label="Restart"
        options={RESTARTS}
        value={d().restart}
        onChange={(v) => set({ restart: v as RestartPolicy })}
      />
      <TextField
        label="Health check"
        mono
        placeholder="From the image"
        help="Runs in a shell in the container"
        value={d().health}
        onChange={(v) => set({ health: v })}
      />
      <Show when={d().health.trim()}>
        <div class="sp-form__pair">
          <TextField
            label="Interval"
            mono
            placeholder="30 s"
            value={d().healthIntervalS}
            error={e().healthInterval}
            onChange={(v) => set({ healthIntervalS: v })}
          />
          <TextField
            label="Timeout"
            mono
            placeholder="30 s"
            value={d().healthTimeoutS}
            error={e().healthTimeout}
            onChange={(v) => set({ healthTimeoutS: v })}
          />
          <TextField
            label="Retries"
            mono
            placeholder="3"
            value={d().healthRetries}
            error={e().healthRetries}
            onChange={(v) => set({ healthRetries: v })}
          />
          <TextField
            label="Start period"
            mono
            placeholder="0 s"
            value={d().healthStartS}
            error={e().healthStart}
            onChange={(v) => set({ healthStartS: v })}
          />
        </div>
      </Show>
      <div class="sp-form__pair">
        <TextField
          label="CPUs"
          mono
          placeholder="No limit"
          value={d().cpus}
          error={e().cpus}
          onChange={(v) => set({ cpus: v })}
        />
        <TextField
          label="Memory"
          mono
          placeholder="MiB, no limit"
          value={d().memoryMiB}
          error={e().memory}
          onChange={(v) => set({ memoryMiB: v })}
        />
        <TextField label="User" mono placeholder="From the image" value={d().user} onChange={(v) => set({ user: v })} />
        <TextField
          label="Working folder"
          mono
          placeholder="From the image"
          value={d().workdir}
          error={e().workdir}
          onChange={(v) => set({ workdir: v })}
        />
      </div>
    </>
  )
}

/** A tall monospace text area for a file such as Compose YAML. */
function CodeField(p: { label: string; value: string; error?: string; onChange: (v: string) => void }) {
  const id = createUniqueId()
  return (
    <Field label={p.label} for={id} error={p.error}>
      <textarea
        id={id}
        class={["sp-input sp-input--area sp-mono", { "sp-input--error": !!p.error }]}
        rows={18}
        spellcheck={false}
        value={p.value}
        aria-invalid={p.error ? "true" : undefined}
        onInput={(ev) => p.onChange(ev.currentTarget.value)}
      />
    </Field>
  )
}

export function ComposeEditor(p: { edit: DraftEdit }) {
  const d = () => p.edit.draft()
  const set = (patch: Partial<Draft>) => p.edit.update((x) => ({ ...x, ...patch }))
  return (
    <>
      <SwitchField label="Use my own Compose file" value={d().useCompose} onChange={(v) => set({ useCompose: v })} />
      <Show when={d().useCompose}>
        <Callout tone="warn">It replaces what the fields above render. Secrets reach it as ${"{NAME}"}.</Callout>
        <CodeField label="Compose" value={d().compose} error={p.edit.problems().compose} onChange={(v) => set({ compose: v })} />
      </Show>
    </>
  )
}
