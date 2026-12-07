// The host's message channel to a plugin's server half: its own Bun process,
// whose standard input and output carry newline-delimited protocol messages.
import { fileURLToPath } from "node:url"
import { decodeMessage, encodeMessage, type FromWorker, type ToWorker, type WorkerData } from "./protocol"

export interface Channel {
  readonly id: string
  post(m: ToWorker): void
  terminate(): Promise<void>
  onMessage(fn: (m: FromWorker) => void): void
  onExit(fn: (code: number) => void): void
}

function sibling(name: string): string {
  return fileURLToPath(
    new URL(import.meta.url.endsWith(".ts") ? `./${name}.ts` : `./${name}.js`, import.meta.url),
  )
}

/** The address space cap for a plugin process, when the OS offers one. */
export const PROCESS_ADDRESS_LIMIT = 1 << 30

/**
 * A third-party server half: one Bun process, with an emptied environment and
 * no rights beyond its own data folder. Standard input and output are its
 * messages to and from this host.
 */
export class ProcessChannel implements Channel {
  private readonly proc: ReturnType<typeof Bun.spawn>
  private readonly reader: ReadableStreamDefaultReader<Uint8Array>
  private readonly decoder = new TextDecoder()
  private buffer = ""
  private message: (m: FromWorker) => void = () => {}

  constructor(
    readonly id: string,
    data: WorkerData,
    warn: (line: string) => void,
  ) {
    const env: Record<string, string> = {
      PATH: process.env.PATH ?? "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
      HOME: data.dir,
      ROOKERY_PLUGIN: data.plugin,
    }
    this.proc = Bun.spawn([process.execPath, sibling("child")], {
      cwd: data.dir,
      env,
      stdin: "pipe",
      stdout: "pipe",
      stderr: "inherit",
    })
    this.reader = (this.proc.stdout as ReadableStream<Uint8Array>).getReader()
    void this.read()
    this.proc.exited.then((code) => this.onExitFn?.(code)).catch(() => this.onExitFn?.(1))
    this.post({ type: "start", data })
    // A warning, never a failure: a host without prlimit still runs the plugin.
    if (this.proc.pid !== undefined) {
      const r = Bun.spawnSync(
        ["prlimit", "--pid", String(this.proc.pid), "--as", String(PROCESS_ADDRESS_LIMIT)],
        {
          stdout: "ignore",
          stderr: "pipe",
        },
      )
      if (r.exitCode !== 0)
        warn(
          `no address-space limit for ${data.plugin}: ${new TextDecoder().decode(r.stderr).trim() || "prlimit unavailable"}`,
        )
    }
  }

  private onExitFn: ((code: number) => void) | undefined

  private async read() {
    try {
      for (;;) {
        const { done, value } = await this.reader.read()
        if (done) break
        this.buffer += this.decoder.decode(value, { stream: true })
        for (;;) {
          const at = this.buffer.indexOf("\n")
          if (at < 0) break
          const line = this.buffer.slice(0, at)
          this.buffer = this.buffer.slice(at + 1)
          if (!line) continue
          try {
            this.message(decodeMessage(line) as FromWorker)
          } catch {
            // A child that writes something else has no say in this host.
          }
        }
      }
    } catch {
      // The pipe ends when the process does.
    }
  }

  post(m: ToWorker) {
    const sink = this.proc.stdin as { write(chunk: string): unknown }
    sink.write(`${encodeMessage(m)}\n`)
  }

  async terminate() {
    try {
      this.proc.kill()
    } finally {
      await this.proc.exited.catch(() => {})
    }
  }

  onMessage(fn: (m: FromWorker) => void) {
    this.message = fn
  }

  onExit(fn: (code: number) => void) {
    this.onExitFn = fn
  }
}
