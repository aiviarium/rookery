// A host's files in VS Code's explorer: a FileSystemProvider for rookery-host://<host>/<path> over the Files service
// of the host's facet (rookery.hosts.host_clients.vscode_module).
import type * as vscode from 'vscode'
import { kindOf, messageOf, readAll, text, type Calls } from './common'

export const SCHEME = 'rookery-host'

type Api = Pick<typeof vscode, 'EventEmitter' | 'FileType' | 'FileSystemError' | 'FileChangeType' | 'FilePermission'>

interface Info {
  path: string
  kind: 'file' | 'directory' | 'symlink' | 'other'
  size: number | string
  mode: number | string
  modifiedAt: string | number
  target?: string
}

interface Listing {
  entries?: Info[]
  next?: unknown
}

/** One write call carries at most this many bytes. */
const CHUNK = 1 << 20

const when = (t: string | number | undefined): number => {
  if (typeof t === 'number') return t
  const ms = Date.parse(t ?? '')
  return Number.isNaN(ms) ? 0 : ms
}

const baseName = (path: string) => path.slice(path.lastIndexOf('/') + 1)

export class HostFiles implements vscode.FileSystemProvider {
  private readonly changes: vscode.EventEmitter<vscode.FileChangeEvent[]>
  readonly onDidChangeFile: vscode.Event<vscode.FileChangeEvent[]>
  /** The facet of each host's name, as it was found. */
  private readonly facets = new Map<string, string>()

  /** `facetOf` finds the facet of a host by its name. */
  constructor(
    private readonly api: Api,
    private readonly bridge: Calls,
    private readonly facetOf: (host: string) => Promise<string>,
  ) {
    this.changes = new api.EventEmitter()
    this.onDidChangeFile = this.changes.event
  }

  /** The host does not tell what changed. */
  watch(): vscode.Disposable {
    return { dispose() {} }
  }

  private async facet(uri: vscode.Uri): Promise<string> {
    let f = this.facets.get(uri.authority)
    if (!f) {
      f = await this.facetOf(uri.authority).catch((e) => {
        throw this.api.FileSystemError.Unavailable(`${uri.authority}: ${messageOf(e)}`)
      })
      this.facets.set(uri.authority, f)
    }
    return f
  }

  /** Runs a call of the host, with its failures as file system errors. */
  private async on<T>(uri: vscode.Uri, run: (facet: string) => Promise<T>): Promise<T> {
    const facet = await this.facet(uri)
    try {
      return await run(facet)
    } catch (e) {
      const E = this.api.FileSystemError
      if (e instanceof E) throw e
      switch (kindOf(e)) {
        case 'not_found':
          throw E.FileNotFound(uri)
        case 'permission_denied':
          throw E.NoPermissions(uri)
        case 'already_exists':
          throw E.FileExists(uri)
        default:
          throw E.Unavailable(messageOf(e))
      }
    }
  }

  private typeOf(info: Info | null, linked = false): vscode.FileType {
    const T = this.api.FileType
    const own = info?.kind === 'directory' ? T.Directory : info?.kind === 'file' ? T.File : T.Unknown
    return linked ? T.SymbolicLink | own : own
  }

  private async info(facet: string, path: string): Promise<Info | null> {
    return ((await this.bridge.call('stat', path, facet)) as Info | null) ?? null
  }

  private stat_(info: Info): vscode.FileStat {
    const mtime = when(info.modifiedAt)
    return { type: this.typeOf(info), ctime: mtime, mtime, size: Number(info.size), ...(!(Number(info.mode) & 0o200) && { permissions: this.api.FilePermission.Readonly }) }
  }

  stat(uri: vscode.Uri): Promise<vscode.FileStat> {
    return this.on(uri, async (facet) => {
      const info = await this.info(facet, uri.path)
      if (!info) throw this.api.FileSystemError.FileNotFound(uri)
      return this.stat_(info)
    })
  }

  readDirectory(uri: vscode.Uri): Promise<[string, vscode.FileType][]> {
    return this.on(uri, async (facet) => {
      const out: [string, vscode.FileType][] = []
      let after: unknown
      do {
        const page = (await this.bridge.call('Files.list', { path: uri.path, ...(after !== undefined && { after }) }, facet)) as Listing
        const entries = page.entries ?? []
        out.push(
          ...(await Promise.all(
            entries.map(async (e): Promise<[string, vscode.FileType]> => {
              // A link is what it points at, marked as a link.
              if (e.kind === 'symlink') return [baseName(e.path), this.typeOf(await this.info(facet, e.path).catch(() => null), true)]
              return [baseName(e.path), this.typeOf(e)]
            }),
          )),
        )
        after = page.next ?? undefined
      } while (after !== undefined && after !== null)
      return out
    })
  }

  createDirectory(uri: vscode.Uri): Promise<void> {
    // The Files service writes files; a folder is made by the host's own mkdir.
    return this.on(uri, async (facet) => {
      const r = (await this.bridge.call('exec', { command: ['mkdir', '--', uri.path], env: {} }, facet)) as { exitCode: number; stderr?: Uint8Array }
      if (r.exitCode === 0) return
      const why = text(r.stderr ?? new Uint8Array())
      const E = this.api.FileSystemError
      if (/File exists/i.test(why)) throw E.FileExists(uri)
      if (/No such file/i.test(why)) throw E.FileNotFound(uri)
      if (/Permission denied/i.test(why)) throw E.NoPermissions(uri)
      throw E.Unavailable(why.trim() || `mkdir ended with ${r.exitCode}`)
    })
  }

  readFile(uri: vscode.Uri): Promise<Uint8Array> {
    return this.on(uri, (facet) => readAll(this.bridge.stream('Files.read', { path: uri.path }, facet), '/data'))
  }

  writeFile(uri: vscode.Uri, content: Uint8Array, options: { create: boolean; overwrite: boolean }): Promise<void> {
    return this.on(uri, async (facet) => {
      const E = this.api.FileSystemError
      const old = await this.info(facet, uri.path)
      if (old?.kind === 'directory') throw E.FileIsADirectory(uri)
      if (old && options.create && !options.overwrite) throw E.FileExists(uri)
      if (!old && !options.create) throw E.FileNotFound(uri)
      // A file that is saved again keeps its permission bits.
      const call = this.bridge.stream('Files.write', { path: uri.path, overwrite: options.overwrite || !!old, ...(old && { mode: Number(old.mode) & 0o7777 }) }, facet)
      call.done.catch(() => {})
      try {
        let at = 0
        do {
          const end = Math.min(at + CHUNK, content.length)
          await call.write('/data', content.subarray(at, end), end === content.length)
          at = end
        } while (at < content.length)
      } catch (e) {
        await call.done // the call's own problem says why it took no more
        throw e
      }
      await call.done
      this.changes.fire([{ type: old ? this.api.FileChangeType.Changed : this.api.FileChangeType.Created, uri }])
    })
  }

  delete(uri: vscode.Uri, options: { recursive: boolean }): Promise<void> {
    return this.on(uri, async (facet) => {
      await this.bridge.call('remove', { path: uri.path, recursive: options.recursive }, facet)
      this.changes.fire([{ type: this.api.FileChangeType.Deleted, uri }])
    })
  }

  rename(from: vscode.Uri, to: vscode.Uri, options: { overwrite: boolean }): Promise<void> {
    return this.on(from, async (facet) => {
      if (to.authority !== from.authority) throw this.api.FileSystemError.NoPermissions(to)
      // The host's rename needs a free target.
      if (await this.info(facet, to.path)) {
        if (!options.overwrite) throw this.api.FileSystemError.FileExists(to)
        await this.bridge.call('remove', { path: to.path, recursive: true }, facet)
      }
      await this.bridge.call('rename', { from: from.path, to: to.path }, facet)
      this.changes.fire([
        { type: this.api.FileChangeType.Deleted, uri: from },
        { type: this.api.FileChangeType.Created, uri: to },
      ])
    })
  }
}
