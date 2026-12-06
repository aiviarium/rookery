// A third-party plugin's server half: one Bun process per plugin. The host
// sends its data first, then the same messages a built-in worker receives.
import { decodeMessage, encodeMessage, type FromWorker, type ToWorker, type WorkerData } from "./protocol"
import { runServer } from "./runner"

const send = (m: FromWorker) => process.stdout.write(`${encodeMessage(m)}\n`)
let started: ((m: ToWorker) => void) | undefined
const receive = (fn: (m: ToWorker) => void) => {
  started = fn
}
const reader = Bun.stdin.stream().getReader()
const decoder = new TextDecoder()
let buffer = ""
let data: WorkerData | undefined

void (async () => {
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    for (;;) {
      const at = buffer.indexOf("\n")
      if (at < 0) break
      const line = buffer.slice(0, at)
      buffer = buffer.slice(at + 1)
      if (!line) continue
      const m = decodeMessage(line) as ToWorker
      if (m.type === "start") {
        data = m.data
        runServer(data, send, receive)
        continue
      }
      started?.(m)
    }
  }
})()
