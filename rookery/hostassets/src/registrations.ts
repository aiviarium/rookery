// Clients before bridge.registerCommand import this module once for its
// hash. Share the commands of that build across those hubs too.
import type * as vscode from 'vscode'

type Api = typeof vscode
export type Target = { hub: string; facet?: string; view?: string; input?: { type?: number; value: unknown } }
export type Handler = (target: Target) => Promise<void>
export type Options = { title?: string; view?: string; entry?: (item: unknown) => boolean }

interface Registration {
  command: vscode.Disposable
  hubs: Map<string, Handler>
}

const legacy = new WeakMap<Api, Map<string, Registration>>()

export function registerShared(api: Api, hub: string, id: string, run: Handler): vscode.Disposable {
  let ids = legacy.get(api)
  if (!ids) legacy.set(api, (ids = new Map()))
  let r = ids.get(id)
  if (!r) {
    const hubs = new Map<string, Handler>()
    const command = api.commands.registerCommand(id, async (target?: Target) => {
      if (target !== undefined) return target && hubs.get(target.hub)?.(target)
      const choices = [...hubs].map(([label, handler]) => ({ label, handler }))
      const choice = choices.length === 1 ? choices[0] : await api.window.showQuickPick(choices, { placeHolder: 'Choose a hub' })
      if (choice && hubs.get(choice.label) === choice.handler) return choice.handler({ hub: choice.label })
    })
    ids.set(id, (r = { command, hubs }))
  }
  r.hubs.set(hub, run)
  return {
    dispose() {
      if (r.hubs.get(hub) !== run) return
      r.hubs.delete(hub)
      if (!r.hubs.size) {
        ids.delete(id)
        r.command.dispose()
      }
    },
  }
}
