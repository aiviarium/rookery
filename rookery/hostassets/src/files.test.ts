// The file system provider against a host's Files service in memory: what VS Code asks of a file system, as the
// Files calls it leads to, and what the host answers, as the errors VS Code understands.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import type * as vscode from 'vscode'
import { fakeVscode, Uri } from './fakevscode'
import { HostFiles } from './files'
import { problem, TestBridge, until, type Remote } from './testing'

const FACET = 'host.0123456789abcdef0123456789abcdef'
const enc = (s: string) => new TextEncoder().encode(s)
const dec = (b: Uint8Array) => new TextDecoder().decode(b)

interface Entry {
  kind: 'file' | 'directory' | 'symlink'
  data?: Uint8Array
  mode: number
  target?: string
}

/** A host's file tree and the calls of the Files service and exec over it. */
class Tree {
  entries = new Map<string, Entry>([
    ['/home/agent', { kind: 'directory', mode: 0o755 }],
    ['/home/agent/a.txt', { kind: 'file', mode: 0o644, data: enc('alpha') }],
    ['/home/agent/run.sh', { kind: 'file', mode: 0o755, data: enc('#!/bin/sh\n') }],
    ['/home/agent/ro.txt', { kind: 'file', mode: 0o444, data: enc('read only') }],
    ['/home/agent/sub', { kind: 'directory', mode: 0o755 }],
    ['/home/agent/sub/b.txt', { kind: 'file', mode: 0o644, data: enc('beta') }],
    ['/home/agent/link', { kind: 'symlink', mode: 0o777, target: '/home/agent/sub' }],
    ['/home/agent/dead', { kind: 'symlink', mode: 0o777, target: '/nowhere' }],
  ])
  listPages = 0

  private info(path: string, e: Entry) {
    return { path, kind: e.kind, size: e.data?.length ?? 0, mode: e.mode, modifiedAt: '2026-01-02T03:04:05Z', ...(e.target && { target: e.target }) }
  }
  private follow(path: string): [string, Entry] | undefined {
    let e = this.entries.get(path)
    while (e?.kind === 'symlink') {
      path = e.target!
      e = this.entries.get(path)
    }
    return e && [path, e]
  }
  children(path: string) {
    return [...this.entries].filter(([p]) => p.startsWith(path + '/') && !p.slice(path.length + 1).includes('/')).sort(([a], [b]) => a.localeCompare(b))
  }
  have = (p: string) => this.entries.has(p)
  text = (p: string) => dec(this.entries.get(p)!.data!)

  script() {
    return {
      calls: {
        stat: (path: string) => {
          const f = this.follow(path)
          return f ? this.info(f[0], f[1]) : null
        },
        'Files.list': (i: { path: string; after?: string }) => {
          this.listPages++
          const all = this.children(i.path)
          const from = i.after ? Number(i.after) : 0
          const page = all.slice(from, from + 3)
          return { path: i.path, entries: page.map(([p, e]) => this.info(p, e)), ...(from + 3 < all.length && { next: String(from + 3) }) }
        },
        exec: (i: { command: string[] }) => {
          const path = i.command.at(-1)!
          const say = (code: number, msg = '') => ({ exitCode: code, stdout: new Uint8Array(), stderr: enc(msg), truncated: false, timedOut: false })
          if (this.have(path)) return say(1, `mkdir: cannot create directory '${path}': File exists`)
          if (!this.have(path.slice(0, path.lastIndexOf('/')))) return say(1, `mkdir: cannot create directory '${path}': No such file or directory`)
          this.entries.set(path, { kind: 'directory', mode: 0o755 })
          return say(0)
        },
        remove: (i: { path: string; recursive: boolean }) => {
          if (!this.have(i.path)) throw problem('Not Found', 404)
          const below = [...this.entries.keys()].filter((p) => p.startsWith(i.path + '/'))
          if (below.length && !i.recursive) throw problem('Precondition Failed', 412)
          for (const p of [i.path, ...below]) this.entries.delete(p)
        },
        rename: (i: { from: string; to: string }) => {
          if (!this.have(i.from)) throw problem('Not Found', 404)
          if (this.have(i.to)) throw problem('Conflict', 409)
          for (const [p, e] of [...this.entries]) {
            if (p === i.from || p.startsWith(i.from + '/')) {
              this.entries.delete(p)
              this.entries.set(i.to + p.slice(i.from.length), e)
            }
          }
        },
      },
      streams: {
        'Files.read': (r: Remote) => {
          const f = this.follow(r.input.path)
          if (!f || f[1].kind !== 'file') return r.fail('Not Found')
          const data = f[1].data!
          for (let at = 0; at < data.length; at += 4) r.emit('/data', data.slice(at, at + 4))
          r.end({ info: this.info(f[0], f[1]) })
        },
        'Files.write': async (r: Remote) => {
          await until(() => r.written.some((w) => w.fin), 'the end of the data')
          const { path, overwrite, mode } = r.input
          if (this.have(path) && !overwrite) return r.fail('Conflict')
          const data = new Uint8Array(r.written.reduce((n, w) => n + w.bytes.length, 0))
          let at = 0
          for (const w of r.written) (data.set(w.bytes, at), (at += w.bytes.length))
          this.entries.set(path, { kind: 'file', data, mode: mode ?? 0o644 })
          r.end(this.info(path, this.entries.get(path)!))
        },
      },
    }
  }
}

function setup(facetOf?: (host: string) => Promise<string>) {
  const tree = new Tree()
  const bridge = new TestBridge({ [FACET]: 'rookery.host' }, tree.script())
  const v = fakeVscode()
  const calls: string[] = []
  const files = new HostFiles(v.api, bridge, facetOf ?? (async (h) => (calls.push(h), FACET)))
  const changes: [number, string][] = []
  files.onDidChangeFile((es) => es.forEach((e) => changes.push([e.type, e.uri.path])))
  const uri = (path: string) => Uri.from({ scheme: 'rookery-host', authority: 'studio', path }) as unknown as vscode.Uri
  return { tree, bridge, files, uri, calls, changes }
}

const code = (p: Promise<unknown>, want: string) => assert.rejects(p, (e: any) => (assert.equal(e.code, want), true))

test('stat tells what a path is, and read only files', async () => {
  const { files, uri } = setup()
  const a = await files.stat(uri('/home/agent/a.txt'))
  assert.deepEqual([a.type, a.size, a.mtime, a.permissions], [1, 5, Date.parse('2026-01-02T03:04:05Z'), undefined])
  assert.equal((await files.stat(uri('/home/agent/sub'))).type, 2)
  assert.equal((await files.stat(uri('/home/agent/ro.txt'))).permissions, 1)
  assert.equal((await files.stat(uri('/home/agent/link'))).type, 2, 'a link is what it points at')
  await code(files.stat(uri('/home/agent/none')), 'FileNotFound')
})

test('lists a folder across pages, and marks links with what they point at', async () => {
  const { files, uri, tree } = setup()
  const got = await files.readDirectory(uri('/home/agent'))
  assert.equal(tree.listPages, 2)
  assert.deepEqual(Object.fromEntries(got), { 'a.txt': 1, dead: 64, link: 66, 'ro.txt': 1, 'run.sh': 1, sub: 2 })
})

test('reads a file whole, and a missing one is not found', async () => {
  const { files, uri } = setup()
  assert.equal(dec(await files.readFile(uri('/home/agent/a.txt'))), 'alpha')
  await code(files.readFile(uri('/home/agent/none')), 'FileNotFound')
})

test('writes a new file, an old one with its permissions, and in chunks', async () => {
  const { files, uri, tree, changes } = setup()
  await files.writeFile(uri('/home/agent/new.txt'), enc('fresh'), { create: true, overwrite: false })
  assert.equal(tree.text('/home/agent/new.txt'), 'fresh')
  await files.writeFile(uri('/home/agent/run.sh'), enc('#!/bin/sh\necho hi\n'), { create: true, overwrite: true })
  assert.equal(tree.text('/home/agent/run.sh'), '#!/bin/sh\necho hi\n')
  assert.equal(tree.entries.get('/home/agent/run.sh')!.mode, 0o755, 'saving a script keeps it executable')
  const big = new Uint8Array((2 << 20) + 5).map((_, i) => i & 0xff)
  await files.writeFile(uri('/home/agent/big.bin'), big, { create: true, overwrite: true })
  assert.deepEqual(tree.entries.get('/home/agent/big.bin')!.data, big)
  assert.deepEqual(changes, [
    [2, '/home/agent/new.txt'],
    [1, '/home/agent/run.sh'],
    [2, '/home/agent/big.bin'],
  ])
})

test('writes in pieces of at most a megabyte, the last one ending the data', async () => {
  const { files, uri, bridge } = setup()
  await files.writeFile(uri('/home/agent/big.bin'), new Uint8Array((2 << 20) + 5), { create: true, overwrite: true })
  const w = bridge.remotes['Files.write'][0].written
  assert.deepEqual(w.map((x) => [x.bytes.length, x.fin]), [[1 << 20, false], [1 << 20, false], [5, true]])
  await files.writeFile(uri('/home/agent/empty'), new Uint8Array(), { create: true, overwrite: true })
  assert.deepEqual(bridge.remotes['Files.write'][1].written.map((x) => [x.bytes.length, x.fin]), [[0, true]])
})

test('refuses what VS Code asked not to do', async () => {
  const { files, uri } = setup()
  await code(files.writeFile(uri('/home/agent/a.txt'), enc('x'), { create: true, overwrite: false }), 'FileExists')
  await code(files.writeFile(uri('/home/agent/none'), enc('x'), { create: false, overwrite: true }), 'FileNotFound')
  await code(files.writeFile(uri('/home/agent/sub'), enc('x'), { create: true, overwrite: true }), 'FileIsADirectory')
})

test('removes a file or a folder with what it holds, and a missing one is not found', async () => {
  const { files, uri, tree, changes } = setup()
  await files.delete(uri('/home/agent/a.txt'), { recursive: false })
  await files.delete(uri('/home/agent/sub'), { recursive: true })
  assert.deepEqual([tree.have('/home/agent/a.txt'), tree.have('/home/agent/sub/b.txt')], [false, false])
  await code(files.delete(uri('/home/agent/none'), { recursive: false }), 'FileNotFound')
  assert.deepEqual(changes, [[3, '/home/agent/a.txt'], [3, '/home/agent/sub']])
})

test('renames, and replaces a target only where VS Code allows it', async () => {
  const { files, uri, tree } = setup()
  await files.rename(uri('/home/agent/a.txt'), uri('/home/agent/c.txt'), { overwrite: false })
  assert.equal(tree.text('/home/agent/c.txt'), 'alpha')
  await code(files.rename(uri('/home/agent/c.txt'), uri('/home/agent/run.sh'), { overwrite: false }), 'FileExists')
  await files.rename(uri('/home/agent/c.txt'), uri('/home/agent/run.sh'), { overwrite: true })
  assert.equal(tree.text('/home/agent/run.sh'), 'alpha')
  const other = Uri.from({ scheme: 'rookery-host', authority: 'attic', path: '/x' }) as unknown as vscode.Uri
  await code(files.rename(uri('/home/agent/run.sh'), other, { overwrite: false }), 'NoPermissions')
})

test('makes a folder with the host mkdir, and says why it could not', async () => {
  const { files, uri, tree } = setup()
  await files.createDirectory(uri('/home/agent/new'))
  assert.equal(tree.entries.get('/home/agent/new')!.kind, 'directory')
  await code(files.createDirectory(uri('/home/agent/new')), 'FileExists')
  await code(files.createDirectory(uri('/home/agent/x/y')), 'FileNotFound')
})

test('finds the host by its name once, and says so where it cannot', async () => {
  const { files, uri, calls } = setup()
  await files.stat(uri('/home/agent/a.txt'))
  await files.stat(uri('/home/agent/sub'))
  assert.deepEqual(calls, ['studio'])
  const lost = setup(async () => {
    throw new Error('no such host')
  })
  await assert.rejects(lost.files.stat(lost.uri('/')), (e: any) => (assert.equal(e.code, 'Unavailable'), assert.match(e.message, /studio: no such host/), true))
})
