// Types shared by the host and client halves of the SDK.

export interface Disposable {
  dispose(): void
}

/** A Disposable that runs fn once. */
export function disposable(fn: () => void): Disposable {
  let done = false
  return {
    dispose() {
      if (done) return
      done = true
      fn()
    },
  }
}
