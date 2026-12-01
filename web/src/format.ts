// How the console shows things: sizes, times, states and their tones, and the commands it hands people.

import type { ConsoleHostState, HostInfo, HostState, Invite, JobState, Level, SystemUnit, Tone } from "./api"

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
  "people:view": "see the installation's people and groups",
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
  // A guest from another hub: peer:<hub>/user:<sub>.
  const guest = /^peer:([^/]+)\/user:([^/]+)$/.exec(p)
  if (guest) return `${guest[2]} · ${guest[1]}`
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

/** Why an action cannot run now for this caller, or undefined when it can. */
export function actionBlocked(
  a: { level: Level; unavailable?: { message: string } },
  level: Level | undefined,
): string | undefined {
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

/** An absolute path as typed, cleaned: no empty, . or .. steps and no trailing /; undefined when it is not absolute. */
export function cleanPath(s: string): string | undefined {
  const t = s.trim()
  if (!t.startsWith("/")) return undefined
  const out: string[] = []
  for (const step of t.split("/")) {
    if (step === "" || step === ".") continue
    if (step === "..") out.pop()
    else out.push(step)
  }
  return `/${out.join("/")}`
}

/** The folders on the way to a path, from /, each with its name. */
export function pathSteps(p: string): { name: string; path: string }[] {
  const out = [{ name: "/", path: "/" }]
  let at = ""
  for (const step of p.split("/").filter(Boolean)) {
    at += `/${step}`
    out.push({ name: step, path: at })
  }
  return out
}

/** The innermost of the roots a path is in, as the host picks it. */
export function rootOf<R extends { path: string }>(roots: readonly R[], p: string): R | undefined {
  let best: R | undefined
  for (const r of roots) {
    const dir = r.path.replace(/\/+$/, "")
    const inside = r.path === "/" || p === dir || p.startsWith(`${dir}/`)
    if (inside && (!best || r.path.length > best.path.length)) best = r
  }
  return best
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

/** A journal priority as a log level: err and worse are errors, warning is a warning, debug is debug. */
export function priorityLevel(p: number): "debug" | "info" | "warn" | "error" {
  return p <= 3 ? "error" : p === 4 ? "warn" : p >= 7 ? "debug" : "info"
}
