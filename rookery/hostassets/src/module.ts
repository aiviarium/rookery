// The module `rookery.hosts` brings for VS Code, run once per hub in the extension host
// (rookery.hosts.host_clients.vscode_module): a terminal on a host, a port of a host on this machine, the host's
// desktop and its files in the explorer, over the calls of the hosts' facets.
import type * as vscode from 'vscode'
import { messageOf, type Calls } from './common'
import { forward, type Forward } from './forward'
import { listHosts, portsOf, usable, type Host } from './hosts'
import { pseudoterminal } from './pty'
import { terminals } from './session'
import { registerShared, type Handler, type Options, type Target } from './registrations'

/** What a module is given as its bridge: the calls, and the views it may open. */
export interface ModuleBridge extends Calls {
  context(): { hub: string; facet: string }
  registerCommand?(id: string, run: Handler, options: Options): vscode.Disposable
  open(target: { facet?: string; view?: string; input?: unknown }): Promise<void>
}

type Api = typeof vscode

/** The commands the module registers, which a keybinding or another extension may run; the menu offers them by name. */
export const commands = {
  menu: 'rookery.host.menu',
  terminal: 'rookery.host.terminal',
  forward: 'rookery.host.forward',
  forwards: 'rookery.host.forwards',
  desktop: 'rookery.host.desktop',
  addFolder: 'rookery.host.addFolder',
} as const

interface Entry<T> extends vscode.QuickPickItem {
  value: T
}

export async function activate(bridge: ModuleBridge, api: Api): Promise<vscode.Disposable> {
  const { hub, facet } = bridge.context()
  const forwards = new Set<Forward>()
  const subscriptions: vscode.Disposable[] = []
  let disposed = false
  const bar = api.window.createStatusBarItem(api.StatusBarAlignment.Left, 0)
  bar.command = { command: commands.forwards, title: 'Forwarded ports', arguments: [{ hub, facet }] }
  bar.tooltip = `Forwarded ports on ${hub}`
  const drawBar = () => {
    if (disposed) return
    if (!forwards.size) return bar.hide()
    bar.text = `$(plug) ${forwards.size} forwarded port${forwards.size === 1 ? '' : 's'}`
    bar.show()
  }

  function command(id: string, run: Handler, options: Options = {}) {
    const handler = async (target: Target) => {
      if (disposed || target.hub !== hub || (target.facet !== undefined && target.facet !== facet)) return
      try {
        await run(target)
      } catch (e) {
        if (!disposed) void api.window.showErrorMessage(`Rookery: ${messageOf(e)}`)
      }
    }
    subscriptions.push(bridge.registerCommand?.(id, handler, options) ?? registerShared(api, hub, id, handler))
  }

  const capability = (id: string) => id === commands.terminal ? 'terminals' : id === commands.addFolder ? 'files' : undefined

  /** Only a command without a record may list hosts. A stale record must never choose another host. */
  async function selected(target: Target, id: string): Promise<Host | undefined> {
    if (target.view !== 'host' || typeof target.input?.value !== 'string' || !target.input.value) throw new Error('Choose a host record.')
    const host = await bridge.call('get', target.input.value) as Host
    if (!host || host.id !== target.input.value || !usable(host, capability(id))) {
      return void api.window.showInformationMessage('Rookery: this host is offline or unavailable for that command.')
    }
    return host
  }

  function onHost(id: string, title: string, placeHolder: string, run: (host: Host) => Promise<void>) {
    const entry = (item: unknown) => usable(item as Host, capability(id))
    command(id, async (target) => {
      if (target.view === undefined && target.input === undefined) {
        const online = (await listHosts(bridge)).filter(entry)
        if (!online.length) return void api.window.showInformationMessage('Rookery: no host is available for that command.')
        const items: Entry<Host>[] = online.map((h) => ({ label: h.name, description: h.sessions ? `${h.sessions} sessions` : '', value: h }))
        const picked = online.length === 1 ? online[0] : (await api.window.showQuickPick(items, { placeHolder }))?.value
        if (!picked || disposed) return
        target = { hub, facet, view: 'host', input: { value: picked.id } }
      }
      const host = await selected(target, id)
      if (host && !disposed) await run(host)
    }, { title, view: 'host', entry })
  }

  onHost(commands.terminal, 'Open Terminal', 'Open a terminal on which host?', async (host) => {
    let session: string | undefined
    const running = await terminals(bridge, host.facet)
    if (running.length > 0) {
      const items: Entry<string | undefined>[] = [
        { label: '$(add) New terminal', value: undefined },
        ...running.map((s) => ({ label: s.title || 'Terminal', description: s.startedAt ? `since ${new Date(s.startedAt).toLocaleString()}` : '', value: s.id })),
      ]
      const chosen = await api.window.showQuickPick(items, { placeHolder: `A terminal on ${host.name}` })
      if (!chosen) return
      session = chosen.value
    }
    if (disposed) return
    api.window.createTerminal({ name: host.name, pty: pseudoterminal(api, bridge, host.facet, session) }).show()
  })

  onHost(commands.forward, 'Forward a Port…', 'Forward a port of which host?', async (host) => {
    const ports = await portsOf(bridge, host)
    const items: Entry<{ port: number; name?: string; protocol?: string } | undefined>[] = [
      ...ports.map((p) => ({ label: `${p.port}`, description: `${p.label || p.name}, ${p.protocol}`, value: p })),
      { label: '$(edit) Another port…', value: undefined },
    ]
    const chosen = await api.window.showQuickPick(items, { placeHolder: `Forward a port of ${host.name}` })
    if (!chosen) return
    let port = chosen.value
    if (!port) {
      const typed = await api.window.showInputBox({
        prompt: `A port of ${host.name}`,
        validateInput: (v) => (Number.isInteger(Number(v)) && Number(v) > 0 && Number(v) < 65536 ? undefined : 'A port number, 1 to 65535.'),
      })
      if (typed === undefined) return
      port = { port: Number(typed) }
    }
    if (disposed) return
    const f = await forward(bridge, { facet: host.facet, host: host.name, port: port.port, name: port.name, protocol: port.protocol }, drawBar)
    if (disposed) return f.close()
    forwards.add(f)
    drawBar()
    const open = f.protocol === 'http' ? 'Open in browser' : undefined
    const answer = await api.window.showInformationMessage(`${host.name}:${f.port} is at 127.0.0.1:${f.local}.`, ...(open ? [open] : []))
    if (!disposed && open && answer === open) await openInBrowser(f)
  })

  const openInBrowser = async (f: Forward) => void (await api.env.openExternal(api.Uri.parse(`http://127.0.0.1:${f.local}/`)))

  command(commands.forwards, async () => {
    if (forwards.size === 0) return void api.window.showInformationMessage('Rookery: no port is forwarded.')
    const items: Entry<Forward>[] = [...forwards].map((f) => ({
      label: `127.0.0.1:${f.local}`,
      description: `${f.host}:${f.port}${f.name ? `, ${f.name}` : ''}`,
      detail: f.open === 0 ? 'no connection' : `${f.open} connection${f.open === 1 ? '' : 's'}`,
      value: f,
    }))
    const chosen = (await api.window.showQuickPick(items, { placeHolder: 'A forwarded port' }))?.value
    if (!chosen) return
    const acts = [...(chosen.protocol === 'http' ? ['Open in browser'] : []), 'Copy address', 'Stop forwarding']
    const act = await api.window.showQuickPick(acts, { placeHolder: `127.0.0.1:${chosen.local}` })
    if (disposed) return
    if (act === 'Open in browser') await openInBrowser(chosen)
    else if (act === 'Copy address') await api.env.clipboard.writeText(`127.0.0.1:${chosen.local}`)
    else if (act === 'Stop forwarding') {
      forwards.delete(chosen)
      await chosen.close()
      drawBar()
    }
  })

  onHost(commands.desktop, 'Open Desktop', 'Open the desktop of which host?', async (host) => {
    await bridge.open({ facet: host.facet, view: 'desktop' })
  })

  onHost(commands.addFolder, 'Add Files to Workspace', 'Add the files of which host?', async (host) => {
    const { home, filesFacet } = host.home && host.filesFacet ? host : await bridge.call('Host.status', undefined, host.facet) as Host
    if (!home || !filesFacet) throw new Error('This host does not offer a files folder. Update its agent and try again.')
    if (disposed) return
    const uri = api.Uri.from({ scheme: 'sparrow', authority: new URL(hub).host.toLowerCase(), path: `/${filesFacet}${home}` })
    if (api.workspace.workspaceFolders?.some((folder) => folder.uri.toString() === uri.toString())) {
      await api.commands.executeCommand('workbench.view.explorer')
      return
    }
    if (!api.workspace.updateWorkspaceFolders(api.workspace.workspaceFolders?.length ?? 0, 0, { uri, name: host.name })) {
      throw new Error('Could not add the folder to this workspace.')
    }
  })

  const menu: [string, string][] = [
    ['$(terminal) Open a terminal on a host', commands.terminal],
    ['$(plug) Forward a port', commands.forward],
    ['$(list-unordered) Forwarded ports', commands.forwards],
    ['$(vm) Open the desktop', commands.desktop],
    ['$(root-folder) Add a host’s files to the workspace', commands.addFolder],
  ]
  command(commands.menu, async (target) => {
    const bound = target.input !== undefined || target.view !== undefined
    const host = bound ? await selected(target, commands.menu) : undefined
    if (disposed || (bound && !host)) return
    const items = menu.filter(([, id]) => id === commands.forwards ? forwards.size : !host || usable(host, capability(id)))
    const chosen = await api.window.showQuickPick(
      items.map(([label, value]) => ({ label, value })),
      { placeHolder: host?.name ?? 'Rookery hosts' },
    )
    if (chosen && !disposed) await api.commands.executeCommand(chosen.value, chosen.value === commands.forwards ? { hub, facet } : target)
  }, { title: 'Host Commands…', view: 'host' })

  return {
    dispose() {
      disposed = true
      for (const f of forwards) void f.close()
      forwards.clear()
      for (const s of subscriptions) s.dispose()
      bar.dispose()
    },
  }
}
