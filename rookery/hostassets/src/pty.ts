// A terminal of a host in VS Code's terminal panel: a pseudoterminal over Sessions.attach
// (rookery.hosts.host_clients.vscode_module).
import type * as vscode from 'vscode'
import { utf8, type Calls, messageOf } from './common'
import { attach, open, type Joined, type Size } from './session'

type Api = Pick<typeof vscode, 'EventEmitter'>

/**
 * The pseudoterminal of a session of the host: `session` joins one that runs, absent opens a new terminal.
 * Closing the VS Code terminal leaves the session running on the host, which another attach joins again.
 */
export function pseudoterminal(api: Api, bridge: Calls, facet: string, session?: string): vscode.Pseudoterminal {
  const write = new api.EventEmitter<string>()
  const close = new api.EventEmitter<number | void>()
  let joined: Joined | undefined
  let closed = false
  const decoder = new TextDecoder()

  return {
    onDidWrite: write.event,
    onDidClose: close.event,
    open(dims) {
      const size: Size = { cols: dims?.columns ?? 80, rows: dims?.rows ?? 24 }
      void (async () => {
        try {
          const id = session ?? (await open(bridge, size, facet))
          if (closed) return
          joined = attach(bridge, id, size, (bytes) => write.fire(decoder.decode(bytes, { stream: true })), facet)
          await joined.ended
          if (closed) return
          write.fire('\r\n[The terminal ended.]\r\n')
          close.fire(0)
        } catch (e) {
          if (closed) return
          write.fire(`\r\n[Cannot use the terminal: ${messageOf(e)}]\r\n`)
          close.fire(1)
        }
      })()
    },
    close() {
      closed = true
      joined?.leave()
    },
    handleInput: (data) => joined?.write(utf8(data)),
    setDimensions: (d) => joined?.resize({ cols: d.columns, rows: d.rows }),
  }
}
