// What the host assets share: the theme as CSS values, bytes, and what a failed call means.
import type { CodeBridge, CodeCall, CodeTheme } from 'sparrow-code'

/** What the assets call with: a frame's bridge and a module's alike. */
export type Calls = Pick<CodeBridge, 'call' | 'stream'>

const encoder = new TextEncoder()
const decoder = new TextDecoder()

export const utf8 = (text: string): Uint8Array => encoder.encode(text)
export const text = (bytes: Uint8Array): string => decoder.decode(bytes)

export function concat(parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of parts) {
    out.set(p, at)
    at += p.length
  }
  return out
}

/** The bytes of a call's output byte stream at `path`, once the call has ended. */
export async function readAll(call: CodeCall, path: string): Promise<Uint8Array> {
  const parts: Uint8Array[] = []
  call.ondata = (at, bytes) => {
    if (at === path) parts.push(bytes.slice())
  }
  await call.done
  return concat(parts)
}

/** The theme's tokens as CSS custom properties: `--background`, `--foreground`, `--mono` and the rest the client has. */
export function cssVars(theme: CodeTheme): Record<string, string> {
  return Object.fromEntries(Object.entries(theme.tokens).map(([name, value]) => [`--${name}`, value]))
}

export type Kind = 'not_found' | 'permission_denied' | 'already_exists' | 'other'

const byStatus: Record<number, Kind> = { 404: 'not_found', 403: 'permission_denied', 409: 'already_exists' }

const byTitle: [RegExp, Kind][] = [
  [/not found/i, 'not_found'],
  [/forbidden|permission/i, 'permission_denied'],
  [/conflict|already exists/i, 'already_exists'],
]

/**
 * What a call's error says: the bridge answers a failed call with the JSON-RPC code of the problem's HTTP status,
 * -32000 less the status's distance from 400 (sparrow.views.code.bridge_errors), and the problem's title. A call
 * that streams reports its problem's title alone.
 */
export function kindOf(e: unknown): Kind {
  const code = (e as { code?: unknown } | null)?.code
  if (typeof code === 'number' && code <= -32000 && code > -32100) return byStatus[400 - (code + 32000)] ?? 'other'
  const title = e instanceof Error ? e.message : ''
  return byTitle.find(([re]) => re.test(title))?.[1] ?? 'other'
}

export const messageOf = (e: unknown): string => (e instanceof Error ? e.message : String(e))
