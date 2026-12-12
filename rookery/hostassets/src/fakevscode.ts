// The little of VS Code's API the module uses, as plain objects for tests.
import type * as vscode from 'vscode'

export class EventEmitter<T> {
  private listeners: ((e: T) => void)[] = []
  event = (h: (e: T) => void) => {
    this.listeners.push(h)
    return { dispose: () => (this.listeners = this.listeners.filter((x) => x !== h)) }
  }
  fire(e: T) {
    for (const h of this.listeners) h(e)
  }
}

export class Uri {
  constructor(
    readonly scheme: string,
    readonly authority: string,
    readonly path: string,
  ) {}
  static from(c: { scheme: string; authority?: string; path?: string }) {
    return new Uri(c.scheme, c.authority ?? '', c.path ?? '')
  }
  static parse(s: string) {
    const u = new URL(s)
    return new Uri(u.protocol.slice(0, -1), u.host, u.pathname)
  }
  toString() {
    return `${this.scheme}://${this.authority}${this.path}`
  }
}

/** The API as a module is given it, with what the person did and was shown kept for the test to read. */
export function fakeVscode() {
  const log = {
    commands: new Map<string, (target?: unknown) => unknown>(),
    providers: new Map<string, unknown>(),
    picks: [] as unknown[][],
    infos: [] as string[],
    errors: [] as string[],
    opened: [] as string[],
    clipboard: '',
    terminals: [] as { name: string; pty: vscode.Pseudoterminal; shown: boolean }[],
    folders: [] as unknown[],
    bar: { text: '', command: undefined as string | vscode.Command | undefined, shown: false, disposed: false },
    /** What the person answers, in order: a quick pick's label (or a predicate), an input box's text. */
    answers: [] as unknown[],
  }
  const answer = () => log.answers.shift()
  const api = {
    EventEmitter,
    Uri,
    StatusBarAlignment: { Left: 1, Right: 2 },
    commands: {
      registerCommand: (id: string, run: (target?: unknown) => unknown) => {
        if (log.commands.has(id)) throw new Error('duplicate registration: ' + id)
        log.commands.set(id, run)
        return { dispose: () => log.commands.delete(id) }
      },
      executeCommand: async (id: string, target?: unknown) => log.commands.get(id)?.(target),
    },
    workspace: {
      registerFileSystemProvider: (scheme: string, p: unknown) => {
        log.providers.set(scheme, p)
        return { dispose: () => log.providers.delete(scheme) }
      },
      workspaceFolders: undefined as unknown[] | undefined,
      updateWorkspaceFolders: (...a: unknown[]) => {
        log.folders.push(a)
        return true
      },
    },
    env: {
      openExternal: async (u: Uri) => void log.opened.push(u.toString()),
      clipboard: { writeText: async (t: string) => void (log.clipboard = t) },
    },
    window: {
      createStatusBarItem: () => ({
        set text(t: string) {
          log.bar.text = t
        },
        get text() {
          return log.bar.text
        },
        set command(c: string | vscode.Command | undefined) {
          log.bar.command = c
        },
        tooltip: '',
        show: () => (log.bar.shown = true),
        hide: () => (log.bar.shown = false),
        dispose: () => (log.bar.disposed = true),
      }),
      showQuickPick: async (items: ({ label: string } | string)[]) => {
        log.picks.push(items.map((i) => (typeof i === 'string' ? i : i.label)))
        const a = answer()
        return items.find((i) => (typeof i === 'string' ? i : i.label) === a)
      },
      showInputBox: async () => answer() as string | undefined,
      showInformationMessage: async (m: string, ...buttons: string[]) => {
        log.infos.push(m)
        const a = log.answers[0]
        if (typeof a === 'string' && buttons.includes(a)) return log.answers.shift()
        return undefined
      },
      showErrorMessage: async (m: string) => void log.errors.push(m),
      createTerminal: (o: { name: string; pty: vscode.Pseudoterminal }) => {
        const t = { name: o.name, pty: o.pty, shown: false }
        log.terminals.push(t)
        return { show: () => (t.shown = true) }
      },
    },
  }
  return { api: api as unknown as typeof vscode, log, raw: api }
}
