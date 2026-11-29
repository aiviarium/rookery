// How the console shows things: sizes, times, states and their tones, and the commands it hands people.

import type { FieldSpec } from "@aiviarium/sparrow-client/ui"
import type {
  ActionInfo,
  Argument,
  ConsoleHostState,
  HostInfo,
  HostState,
  Invite,
  JobState,
  Level,
  SystemUnit,
  Tone,
} from "./api"
import { fromValue, type Value } from "./value"

/** What each permission a plugin's manifest asks for lets it do, as platform/api/plugindef.Permissions says. */
export const PERMISSIONS: Record<string, string> = {
  "machines:apply": "run its features as root on the hosts whose profiles list them",
  data: "keep rows in its own collections",
  sql: "run SQL in its own database schema",
  "sql:direct": "hand out database credentials for its own schema",
  storage: "keep values in its own storage",
  jobs: "run jobs of its own kinds",
  webhooks: "take webhook deliveries from outside",
  "secrets:read": "read the secrets it is given",
  "hosts:view": "see the hosts and their state",
}

/** A permission in plain words. */
export function permissionText(p: string): string {
  return PERMISSIONS[p] ?? "a permission this console does not know"
}

/** 1536 → "1.5 KiB". */
export function bytes(n: number | undefined): string {
  if (n === undefined || n === null || Number.isNaN(n)) return ""
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"]
  let v = Number(n)
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return i === 0 ? `${v} B` : `${v < 10 ? v.toFixed(1) : Math.round(v)} ${units[i]}`
}

/** 93_000 → "1m 33s". */
export function duration(ms: number): string {
  if (ms < 1000) return `${Math.max(0, Math.round(ms))} ms`
  const s = Math.floor(ms / 1000)
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = s % 60
  if (d > 0) return `${d}d ${h}h`
  if (h > 0) return `${h}h ${m}m`
  if (m > 0) return `${m}m ${sec}s`
  return `${sec}s`
}

/** How long ago, in words: "just now", "5 minutes ago", "3 days ago". */
export function ago(at: Date | undefined, now: Date = new Date()): string {
  if (!at) return "never"
  const s = Math.round((now.getTime() - at.getTime()) / 1000)
  if (s < 0) return "in the future"
  if (s < 45) return "just now"
  const steps: [number, string][] = [
    [60, "minute"],
    [3600, "hour"],
    [86400, "day"],
    [86400 * 30, "month"],
    [86400 * 365, "year"],
  ]
  let unit = "minute"
  let size = 60
  for (const [n, name] of steps) {
    if (s >= n) {
      unit = name
      size = n
    }
  }
  const k = Math.max(1, Math.round(s / size))
  return `${k} ${unit}${k === 1 ? "" : "s"} ago`
}

/** A date and time for a table cell, in the viewer's zone, to the minute. */
export function when(at: Date | undefined): string {
  if (!at) return ""
  const p = (n: number) => String(n).padStart(2, "0")
  return `${at.getFullYear()}-${p(at.getMonth() + 1)}-${p(at.getDate())} ${p(at.getHours())}:${p(at.getMinutes())}`
}

export function hostTone(s: HostState | ConsoleHostState): Tone {
  switch (s) {
    case "online":
      return "ok"
    case "degraded":
      return "warn"
    case "offline":
      return "danger"
    default:
      return "neutral"
  }
}

export function jobTone(s: JobState): Tone {
  switch (s) {
    case "succeeded":
      return "ok"
    case "failed":
      return "danger"
    case "cancelled":
      return "warn"
    case "running":
      return "info"
    default:
      return "neutral"
  }
}

export function jobDone(s: JobState): boolean {
  return s === "succeeded" || s === "failed" || s === "cancelled"
}

export function unitTone(u: SystemUnit): Tone {
  if (u.active === "failed") return "danger"
  if (u.active === "active") return "ok"
  if (u.active === "activating" || u.active === "deactivating" || u.active === "reloading") return "info"
  return "neutral"
}

const LEVELS: Level[] = ["view", "use", "manage"]

/** Whether a level includes another. */
export function atLeast(have: Level | undefined, need: Level): boolean {
  return have !== undefined && LEVELS.indexOf(have) >= LEVELS.indexOf(need)
}

/** Hosts with problems first, then by name. */
export function byProblems(hosts: readonly HostInfo[]): HostInfo[] {
  const rank: Record<string, number> = { offline: 0, pending: 1, online: 2 }
  return [...hosts].sort((a, b) => (rank[a.state] ?? 0) - (rank[b.state] ?? 0) || a.name.localeCompare(b.name))
}

/** What a person runs on a machine to enrol it with a host invite. */
export function joinCommands(inv: Invite): { shell: string; curl: string } {
  return {
    shell: `sudo rookery host join ${inv.token}`,
    curl: `curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sudo sh -s -- host ${inv.token}`,
  }
}

/** What a person runs to join the mesh with a person invite. */
export function meshJoinCommand(inv: Invite): string {
  return `rookery mesh join ${inv.token}`
}

/** The first bytes of a fingerprint, as hex, for a table. */
export function shortHex(b: Uint8Array | undefined, n = 8): string {
  if (!b) return ""
  return Array.from(b.subarray(0, n), (x) => x.toString(16).padStart(2, "0")).join("")
}

/** "user:ada" → "ada", "group:ops" → "ops (group)". */
export function principalLabel(p: string): string {
  if (p === "*") return "everyone signed in"
  const i = p.indexOf(":")
  if (i < 0) return p
  const kind = p.slice(0, i)
  const rest = p.slice(i + 1)
  return kind === "user" ? rest : `${rest} (${kind})`
}

/** A principal from what a person typed: "ada" is a user, "group:ops" stays. */
export function parsePrincipal(s: string): string {
  const t = s.trim()
  if (t === "*" || t.includes(":")) return t
  return `user:${t}`
}

/**
 * The fields of a form for a provisioner's Argument list. Only machine create and provisioner registration use it
 * still, until provisioners are typed as facets; every other form is a SchemaForm over a struct type.
 */
export function argumentFields(args: readonly Argument[]): FieldSpec[] {
  return args.map((a) => {
    const f: FieldSpec = { key: a.name, kind: "text", title: a.label || a.name, help: a.description, required: a.required }
    switch (a.kind) {
      case "longText":
        f.kind = "longtext"
        break
      case "secret":
        f.kind = "secret"
        break
      case "number":
        f.kind = "number"
        break
      case "boolean":
        f.kind = "boolean"
        f.required = false
        break
      case "list":
        f.kind = "tags"
        break
      case "path":
      case "size":
        f.mono = true
        break
    }
    if (a.choices?.length) {
      f.kind = "enum"
      f.options = a.choices.map((c) => ({ value: String(fromValue(c)) }))
    }
    return f
  })
}

/** The starting values of an action's form: each argument's default. */
export function argumentDefaults(args: readonly Argument[]): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const a of args) if (a.default) out[a.name] = fromValue(a.default as Value)
  return out
}

/** The arguments to send from a form's values: empty optional ones left out, numbers as numbers. */
export function argumentValues(args: readonly Argument[], v: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const a of args) {
    const x = v[a.name]
    if (x === undefined || x === "" || (Array.isArray(x) && x.length === 0 && !a.required)) continue
    out[a.name] = a.kind === "number" && typeof x === "string" ? Number(x) : x
  }
  return out
}

/** Why an action cannot run now for this caller, or undefined when it can. */
export function actionBlocked(a: Pick<ActionInfo, "level" | "unavailable">, level: Level | undefined): string | undefined {
  if (a.unavailable) return a.unavailable.message
  if (!atLeast(level, a.level)) return `needs ${a.level} on this host`
  return undefined
}

/** Labels as "k=v, k=v", and back. */
export function labelsText(l: Record<string, string>): string {
  return Object.entries(l)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join(", ")
}

export function parseLabels(s: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of s.split(/[,\n]/)) {
    const t = part.trim()
    if (!t) continue
    const i = t.indexOf("=")
    if (i <= 0) throw new Error(`a label is key=value: ${JSON.stringify(t)}`)
    out[t.slice(0, i).trim()] = t.slice(i + 1).trim()
  }
  return out
}

/** A host name Rookery takes: 1 to 63 letters, digits and -, not starting with -. */
export function validHostName(s: string): boolean {
  return /^[A-Za-z0-9][A-Za-z0-9-]{0,62}$/.test(s)
}

/** The parent of a path, staying at "/". */
export function parentPath(p: string): string {
  const t = p.replace(/\/+$/, "")
  const i = t.lastIndexOf("/")
  return i <= 0 ? "/" : t.slice(0, i)
}

export function joinPath(dir: string, name: string): string {
  return `${dir.replace(/\/+$/, "")}/${name}`
}

/** Whether bytes look like text worth showing. */
export function looksLikeText(b: Uint8Array): boolean {
  const n = Math.min(b.length, 4096)
  for (let i = 0; i < n; i++) {
    const c = b[i]!
    if (c === 0) return false
  }
  return true
}

/** A journal priority's name. */
export function priorityName(p: number): string {
  return ["emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"][p] ?? String(p)
}
