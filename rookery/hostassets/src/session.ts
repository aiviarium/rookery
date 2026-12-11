// A terminal of a host as a viewer holds it: Sessions.open makes one, Sessions.attach joins it
// (rookery.host: the viewer's typing and its control frames go in, the program's output comes out).
import type { Calls } from './common'

export interface Size {
  cols: number
  rows: number
}

/** The terminal sessions of a host, as Sessions.list gives them. */
export interface TerminalInfo {
  id: string
  kind: string
  title?: string
  state: string
  startedAt?: string
}

/** A joined session. */
export interface Joined {
  /** Types into the session, in order. */
  write(bytes: Uint8Array): void
  /** Tells the session the viewer's size. */
  resize(size: Size): void
  /** Leaves the session. It goes on running on the host. */
  leave(): void
  /** Settles when the session's output ends, with the problem where the call failed. */
  ended: Promise<void>
}

/** Frames of an attach's control stream: the kind, the payload's length as 16 bits and the payload, little endian (Sessions.attach). */
export function resizeFrame(size: Size): Uint8Array {
  const u16 = (n: number) => [n & 0xff, (n >> 8) & 0xff]
  return Uint8Array.from([1, 4, 0, ...u16(size.cols), ...u16(size.rows)])
}

/** The running terminals of a host, newest first. */
export async function terminals(bridge: Calls, facet?: string): Promise<TerminalInfo[]> {
  const all = (await bridge.call('Sessions.list', undefined, facet)) as TerminalInfo[]
  return all.filter((s) => s.kind === 'terminal' && s.state === 'running').sort((a, b) => (b.startedAt ?? '').localeCompare(a.startedAt ?? ''))
}

/** Starts a terminal on the host as the agent, in its login shell; answers its session id. */
export async function open(bridge: Calls, size: Size, facet?: string): Promise<string> {
  const s = (await bridge.call('Sessions.open', { kind: 'terminal', command: [], env: {}, size, title: 'Terminal' }, facet)) as { id: string }
  return s.id
}

/** Joins a session: what it writes goes to `output`; the host draws its screen first, so a session joined again looks as it was left. */
export function attach(bridge: Calls, id: string, size: Size, output: (bytes: Uint8Array) => void, facet?: string): Joined {
  const call = bridge.stream('attach', { session: id, readOnly: false, size }, facet)
  call.ondata = (path, bytes) => {
    if (path === '/output') output(bytes)
  }
  // A write waits for the call's credit and a failed one means the call is over, which `ended` reports.
  const put = (path: string, bytes: Uint8Array) => void call.write(path, bytes).catch(() => {})
  return {
    write: (bytes) => put('/input', bytes),
    resize: (s) => put('/control', resizeFrame(s)),
    leave: () => call.cancel(),
    ended: call.done.then(() => {}),
  }
}

/** The bytes of a binary string, which a terminal's emulator hands over for the mouse. */
export const binary = (data: string): Uint8Array => Uint8Array.from(data, (c) => c.charCodeAt(0))
