// Loading data into a view, on Solid 2's async computations: reading a Loaded suspends the nearest Loading boundary
// until the value is there and throws to the nearest Errored one when it failed, so a view draws it inside both
// (common.tsx's Loading does). value() reads it without waiting, for counts and records outside the views.

import { createSignal, flush, isPending, latest, NotReadyError, refresh, untrack } from "solid-js"
import { describe } from "./rpc"

export interface Loaded<T> {
  /** The value. Until it is there the read suspends; after a failed load it throws the failure. */
  (): T
  /** The value when it is there, without waiting: undefined while it first loads or after a failed load. */
  value: () => T | undefined
  /** Whether the first load is on its way. */
  loading: () => boolean
  /** Why the last load failed. */
  error: () => string | undefined
  /** Loads again; done once the new value or failure is in. */
  reload: () => Promise<void>
  /** Sets the value without loading, after a change the view made itself. */
  set: (v: T) => void
}

/** What a failed async read throws: Solid wraps the fetch's error. */
const failure = (e: unknown) => describe((e as { cause?: unknown }).cause ?? e)

/** Starts loading at once. A newer load wins over an older one still on its way. */
export function load<T>(fetch: () => Promise<T>): Loaded<T> {
  let landed: Promise<void> = Promise.resolve()
  const [data, setData] = createSignal<T>(async () => {
    const p = fetch()
    landed = p.then(
      () => undefined,
      () => undefined,
    )
    return p
  })
  return loaded(data, setData, () => {
    // A quiet refresh: what is shown stays, and nothing waits for the new value, until it is in.
    refresh(data)
    flush()
    // Asked for here, so the load starts even while nothing draws the value.
    untrack(() => peek(data))
    return landed
  })
}

function peek<T>(data: () => T): { v?: T; error?: string; waiting?: boolean } {
  try {
    return { v: latest(data) }
  } catch (e) {
    return e instanceof NotReadyError ? { waiting: true } : { error: failure(e) }
  }
}

/** A Loaded over an async signal of Solid's (one made with a function that returns a promise) and how to reload it. */
export function loaded<T>(data: () => T, setData: (f: () => T) => unknown, reload: () => Promise<void>): Loaded<T> {
  const read = (() => data()) as Loaded<T>
  read.value = () => peek(data).v
  read.error = () => peek(data).error
  read.loading = () => {
    const s = peek(data)
    if (s.waiting) return true
    if (s.error !== undefined) return false
    try {
      return isPending(() => data())
    } catch {
      return false
    }
  }
  read.reload = reload
  read.set = (v) => setData(() => v)
  return read
}

/** Runs an action and says how it went, for buttons: the error as text, or undefined. */
export async function attempt(f: () => Promise<unknown>): Promise<string | undefined> {
  try {
    await f()
    return undefined
  } catch (e) {
    return describe(e)
  }
}
