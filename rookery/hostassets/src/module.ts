// The module `rookery.hosts` brings for VS Code, run once per hub in the extension host
// (rookery.hosts.host_clients.vscode_module): a terminal on a host, a port of a host on this machine, the host's
// desktop and its files in the explorer, over the calls of the hosts' facets.
import type * as vscode from 'vscode'
import { messageOf, type Calls } from './common'
import { HostFiles, SCHEME } from './files'
import { forward, type Forward } from './forward'
import { homeOf, listHosts, portsOf, type Host } from './hosts'
import { pseudoterminal } from './pty'
import { terminals } from './session'

/** What a module is given as its bridge: the calls, and the views it may open. */
export interface ModuleBridge extends Calls {
  open(target: { facet?: string; view?: string; input?: unknown }): Promise<void>
}

type Api = typeof vscode

/** The commands the module registers, which a keybinding or another extension may run; the status bar item offers them by name. */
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
  const forwards = new Set<Forward>()
  const subscriptions: vscode.Disposable[] = []
  const bar = api.window.createStatusBarItem(api.StatusBarAlignment.Left, 0)
  bar.command = commands.menu
  const drawBar = () => {
    bar.text = forwards.size === 0 ? '$(remote) Rookery hosts' : `$(remote) Rookery hosts: ${forwards.size} forwarded`
    bar.tooltip = 'Terminals, ports, desktops and files of Rookery hosts'
  }
  drawBar()
  bar.show()

  const fail = (e: unknown) => void api.window.showErrorMessage(`Rookery: ${messageOf(e)}`)
  const command = (id: string, run: () => Promise<void>) => subscriptions.push(api.commands.registerCommand(id, () => run().catch(fail)))

  /** Asks which host; none are offered while none is online. */
  async function pickHost(placeHolder: string): Promise<Host | undefined> {
    const online = (await listHosts(bridge)).filter((h) => h.state === 'online')
    if (online.length === 0) return void api.window.showInformationMessage('Rookery: no host is online.')
    if (online.length === 1) return online[0]
    const items: Entry<Host>[] = online.map((h) => ({ label: h.name, description: h.sessions ? `${h.sessions} sessions` : '', value: h }))
    return (await api.window.showQuickPick(items, { placeHolder }))?.value
  }

  const hostUri = (host: Host, path: string) => api.Uri.from({ scheme: SCHEME, authority: host.name, path })

  command(commands.terminal, async () => {
    const host = await pickHost('Open a terminal on which host?')
    if (!host) return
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
    api.window.createTerminal({ name: host.name, pty: pseudoterminal(api, bridge, host.facet, session) }).show()
  })

  command(commands.forward, async () => {
    const host = await pickHost('Forward a port of which host?')
    if (!host) return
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
    const f = await forward(bridge, { facet: host.facet, host: host.name, port: port.port, name: port.name, protocol: port.protocol }, drawBar)
    forwards.add(f)
    drawBar()
    const open = f.protocol === 'http' ? 'Open in browser' : undefined
    const answer = await api.window.showInformationMessage(`${host.name}:${f.port} is at 127.0.0.1:${f.local}.`, ...(open ? [open] : []))
    if (open && answer === open) await openInBrowser(f)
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
    if (act === 'Open in browser') await openInBrowser(chosen)
    else if (act === 'Copy address') await api.env.clipboard.writeText(`127.0.0.1:${chosen.local}`)
    else if (act === 'Stop forwarding') {
      forwards.delete(chosen)
      await chosen.close()
      drawBar()
    }
  })

  command(commands.desktop, async () => {
    const host = await pickHost('Open the desktop of which host?')
    if (host) await bridge.open({ facet: host.facet, view: 'desktop' })
  })

  const files = new HostFiles(api, bridge, async (name) => {
    const host = (await bridge.call('getByName', name)) as Host
    return host.facet
  })
  subscriptions.push(api.workspace.registerFileSystemProvider(SCHEME, files, { isCaseSensitive: true }))
  // A window that keeps a host's folder resolves it before the module is back; show it once the provider is.
  if (api.workspace.workspaceFolders?.some((f: { uri: { scheme: string } }) => f.uri.scheme === SCHEME)) {
    void api.commands.executeCommand('workbench.files.action.refreshFilesExplorer')
  }

  command(commands.addFolder, async () => {
    const host = await pickHost('Add the files of which host?')
    if (!host) return
    const home = await homeOf(bridge, host)
    api.workspace.updateWorkspaceFolders(api.workspace.workspaceFolders?.length ?? 0, 0, { uri: hostUri(host, home), name: host.name })
  })

  const menu: [string, string][] = [
    ['$(terminal) Open a terminal on a host', commands.terminal],
    ['$(plug) Forward a port', commands.forward],
    ['$(list-unordered) Forwarded ports', commands.forwards],
    ['$(vm) Open the desktop', commands.desktop],
    ['$(root-folder) Add a host’s files to the workspace', commands.addFolder],
  ]
  command(commands.menu, async () => {
    const chosen = await api.window.showQuickPick(
      menu.map(([label, value]) => ({ label, value })),
      { placeHolder: 'Rookery hosts' },
    )
    if (chosen) await api.commands.executeCommand(chosen.value)
  })

  return {
    dispose() {
      for (const f of forwards) void f.close()
      forwards.clear()
      for (const s of subscriptions) s.dispose()
      bar.dispose()
    },
  }
}
