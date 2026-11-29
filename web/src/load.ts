// Loading data into a view: the value, whether it is loading, the error, and a reload. Plain signals, so a
// view stays readable and tests control when it settles.

import { createSignal } from "solid-js"
import { describe } from "./rpc"

export interface Loaded<T> {
  value: () => T | undefined
  loading: () => boolean
  error: () => string | undefined
  reload: () => Promise<void>
  /** Sets the value without loading, after a change the view made itself. */
  set: (v: T) => void
}

/** Starts loading at once. A newer load wins over an older one still on its way. */
export function load<T>(fetch: () => Promise<T>): Loaded<T> {
  const [value, setValue] = createSignal<T | undefined>(undefined)
  const [loading, setLoading] = createSignal(true)
  const [error, setError] = createSignal<string | undefined>(undefined)
  let seq = 0
  const reload = async () => {
    const mine = ++seq
    setLoading(true)
    try {
      // Solid 2 applies writes when it flushes, in a microtask: a signal the fetch reads, set just before
      // this reload, has its new value only after that.
      await Promise.resolve()
      if (mine !== seq) return
      const v = await fetch()
      if (mine !== seq) return
      setValue(() => v)
      setError(undefined)
    } catch (e) {
      if (mine !== seq) return
      setError(describe(e))
    } finally {
      if (mine === seq) setLoading(false)
    }
  }
  void reload()
  return { value, loading, error, reload, set: (v) => setValue(() => v) }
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
