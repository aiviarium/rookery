// The module as a person uses it: the commands, the quick picks and what they lead to, against a fake of the API
// VS Code gives and a test bridge for the hub's rookery.hosts and the hosts' facets.
import assert from 'node:assert/strict'
import * as net from 'node:net'
import { test } from 'node:test'
import { fakeVscode } from './fakevscode'
import { commands, activate } from './module'
import { problem, TestBridge, until, type Remote } from './testing'

const STUDIO = 'host.00000000000000000000000000000001'
const ATTIC = 'host.00000000000000000000000000000002'
const hosts = [
  { id: '1', name: 'studio', facet: STUDIO, state: 'online', level: 'use', sessions: 2 },
  { id: '2', name: 'attic', facet: ATTIC, state: 'offline', level: 'manage' },
  { id: '3', name: 'barn', facet: 'host.00000000000000000000000000000003', state: 'online', level: 'use' },
]
const port = (p: number, name: string, protocol: string) => ({ feature: 'workstation/desktop', port: p, name, label: name, protocol })

async function setup(listed = hosts, v = fakeVscode(), hub = 'https://hub.test', legacy = false) {
  const remotes: Remote[] = []
  const attached: Remote[] = []
  const bridge = new TestBridge(
    { 'rookery.hosts': 'rookery.hosts', [STUDIO]: 'rookery.host', 'host.00000000000000000000000000000003': 'rookery.host' },
    {
      calls: {
        list: (i: { after?: unknown }) => (i.after === undefined ? { hosts: listed.slice(0, 2), next: 'p2' } : { hosts: listed.slice(2) }),
        get: (id: string) => listed.find((h) => h.id === id) ?? (() => { throw problem('Not Found', 404) })(),
        getByName: (n: string) => listed.find((h) => h.name === n) ?? (() => { throw problem('Not Found', 404) })(),
        ports: () => [port(5901, 'vnc', 'vnc'), port(6080, 'novnc', 'http')],
        'Host.status': () => ({ home: '/home/agent', filesFacet: STUDIO + '.files' }),
        'Sessions.list': () => [{ id: 'old', kind: 'terminal', state: 'running', title: 'Build', startedAt: '2026-01-01T00:00:00Z' }],
        'Sessions.open': () => ({ id: 'new-1', kind: 'terminal', state: 'running' }),
      },
      streams: { connect: (r) => void remotes.push(r), attach: (r) => void attached.push(r) },
    },
  )
  const options = new Map<string, import('./registrations').Options>()
  const disposable = await activate({
    context: () => ({ ...bridge.context, hub }),
    call: bridge.call.bind(bridge), stream: bridge.stream.bind(bridge), open: bridge.open.bind(bridge),
    registerCommand: legacy ? undefined : (id, run, opts) => {
      options.set(id, opts)
      return v.api.commands.registerCommand(id, (target) => run(target ?? { hub, facet: 'rookery.hosts' }))
    },
  }, v.api)
  const run = (id: string, target?: unknown) => v.log.commands.get(id)!(target)
  return { bridge, options, v, log: v.log, remotes, attached, disposable, run }
}

test('registers its commands and a status bar item, and removes them again', async () => {
  const { log, disposable } = await setup()
  assert.deepEqual([...log.commands.keys()].sort(), Object.values(commands).sort())
  assert.equal(log.providers.size, 0)
  assert.equal(log.bar.shown, false)
  assert.deepEqual(log.bar.command, { command: commands.forwards, title: 'Forwarded ports', arguments: [{ hub: 'https://hub.test', facet: 'rookery.hosts' }] })
  disposable.dispose()
  assert.equal(log.commands.size, 0)
  assert.equal(log.providers.size, 0)
  assert.equal(log.bar.disposed, true)
})

test('opens a terminal on a host the person picks among those online, new or one that runs', async () => {
  const { bridge, log, attached, run } = await setup()
  log.answers.push('studio', '$(add) New terminal')
  await run(commands.terminal)
  assert.deepEqual(log.picks[0], ['barn', 'studio'], 'the hosts that are online, over all pages, by name')
  assert.deepEqual(log.picks[1], ['$(add) New terminal', 'Build'])
  assert.deepEqual(log.terminals.map((t) => [t.name, t.shown]), [['studio', true]])
  log.terminals[0].pty.open({ columns: 80, rows: 24 })
  await until(() => attached.length === 1)
  assert.equal(attached[0].input.session, 'new-1')

  log.answers.push('studio', 'Build')
  await run(commands.terminal)
  log.terminals[1].pty.open({ columns: 80, rows: 24 })
  await until(() => attached.length === 2)
  assert.equal(attached[1].input.session, 'old')
  assert.equal(bridge.made.filter((m) => m.method === 'Sessions.open').length, 1)
})

test('forwards a port of a host to 127.0.0.1, lists it, opens a web one in the browser and stops it', async () => {
  const { log, remotes, run } = await setup()
  log.answers.push('studio', '6080', 'Open in browser')
  await run(commands.forward)
  assert.deepEqual(log.picks[1], ['5901', '6080', '$(edit) Another port…'])
  const local = Number(/127\.0\.0\.1:(\d+)/.exec(log.infos[0])![1])
  assert.match(log.infos[0], /^studio:6080 is at 127\.0\.0\.1:\d+\.$/)
  assert.deepEqual(log.opened, [`http://127.0.0.1:${local}/`])
  assert.equal(log.bar.shown, true)
  assert.equal(log.bar.text, '$(plug) 1 forwarded port')

  // The forwarded port carries a connection to the host's.
  const c = net.connect(local, '127.0.0.1')
  await new Promise((r) => c.once('connect', r))
  c.write('ping')
  await until(() => remotes.length === 1 && remotes[0].written.length === 1, 'the connection')
  assert.equal(remotes[0].input.port, 6080)
  c.destroy()

  log.answers.push(`127.0.0.1:${local}`, 'Stop forwarding')
  await run(commands.forwards)
  assert.equal(log.bar.shown, false)
  await assert.rejects(new Promise((_, no) => net.connect(local, '127.0.0.1').once('error', no)), { code: 'ECONNREFUSED' })
})

test('forwards a port the person types, and offers no browser for what is not web', async () => {
  const { log, run, disposable } = await setup()
  log.answers.push('barn', '$(edit) Another port…', '2222')
  await run(commands.forward)
  assert.match(log.infos[0], /^barn:2222 is at 127\.0\.0\.1:\d+\.$/)
  assert.deepEqual(log.opened, [])
  disposable.dispose()
})

test('opens the host desktop view on the hub', async () => {
  const { bridge, log, run } = await setup()
  log.answers.push('studio')
  await run(commands.desktop)
  assert.deepEqual(bridge.opened, [{ facet: STUDIO, view: 'desktop' }])
})

test('adds the home of a host to the workspace as a Sparrow folder', async () => {
  const { log, run, v } = await setup()
  log.answers.push('studio')
  await run(commands.addFolder)
  const [at, remove, folder] = log.folders[0] as [number, number, { uri: { toString(): string }; name: string }]
  assert.deepEqual([at, remove, folder.uri.toString(), folder.name], [0, 0, `sparrow://hub.test/${STUDIO}.files/home/agent`, 'studio'])
  v.raw.workspace.workspaceFolders = [folder]
  log.answers.push('studio')
  await run(commands.addFolder)
  assert.equal(log.folders.length, 1, 'a workspace never holds the same home twice')
  assert.deepEqual(log.errors, [])
})

test('offers the commands of the hub and hides an empty list of forwarded ports', async () => {
  const { log, run } = await setup()
  log.answers.push('$(vm) Open the desktop', 'barn')
  await run(commands.menu)
  assert.deepEqual(log.opened, [])
  assert.equal(log.picks[0].length, 4)
  assert.deepEqual(log.picks[1], ['barn', 'studio'])
})

test('says so where no host is online, and shows a failure instead of throwing it', async () => {
  const none = await setup([{ ...hosts[1] }])
  await none.run(commands.terminal)
  assert.deepEqual(none.log.infos, ['Rookery: no host is available for that command.'])

  const { bridge, log, run } = await setup()
  ;(bridge as unknown as { script: { calls: Record<string, unknown> } }).script.calls.list = () => {
    throw problem('Forbidden', 403)
  }
  await run(commands.terminal)
  assert.deepEqual(log.errors, ['Rookery: Forbidden'])
})

const record = (value: string, hub = 'https://hub.test') => ({ hub, facet: 'rookery.hosts', view: 'host', input: { type: 68, value } })

test('a command on a record checks its id and uses its facet, without a fleet query or a host picker', async () => {
  const { bridge, options, log, run, disposable } = await setup()
  const target = record('1')
  for (const id of [commands.terminal, commands.forward, commands.desktop, commands.addFolder]) {
    const o = options.get(id)!
    assert.equal(o.view, 'host')
    assert.equal(o.entry!(hosts[0]), true)
    assert.equal(o.entry!(hosts[1]), false)
    assert.equal(o.entry!({ ...hosts[0], level: 'view' }), false)
    assert.equal(o.entry!({ ...hosts[0], state: 'pending' }), false)
  }
  const blocked = { ...hosts[0], capabilities: [{ name: 'terminals', ready: false }, { name: 'files', ready: true }] }
  assert.equal(options.get(commands.terminal)!.entry!(blocked), false)
  assert.equal(options.get(commands.addFolder)!.entry!(blocked), true)

  log.answers.push('Build')
  await run(commands.terminal, target)
  assert.equal(log.terminals[0].name, 'studio')
  assert.deepEqual(bridge.made.slice(0, 2).map((m) => [m.facet, m.method, m.input]), [
    ['rookery.hosts', 'get', '1'], [STUDIO, 'Sessions.list', undefined],
  ])
  log.answers.push('$(vm) Open the desktop')
  await run(commands.menu, target)
  assert.deepEqual(bridge.opened, [{ facet: STUDIO, view: 'desktop' }])
  await run(commands.addFolder, target)
  assert.equal(log.folders.length, 1)
  log.answers.push('5901')
  await run(commands.forward, target)
  assert.equal(log.bar.shown, true)
  assert.ok(log.infos.at(-1)?.startsWith('studio:5901'))
  assert.equal(log.picks.length, 3, 'only a session, an action and a port')
  assert.ok(bridge.made.every((m) => m.method !== 'list'))
  disposable.dispose()
})

test('a stale, inaccessible, offline or foreign selection never falls back to another host', async () => {
  const { bridge, log, run } = await setup([...hosts, { ...hosts[0], id: '4', level: 'view' }])
  await run(commands.menu, record('2'))
  await run(commands.terminal, record('4'))
  await run(commands.desktop, record('gone'))
  await run(commands.forward, record('1', 'https://other.test'))
  await run(commands.addFolder, { ...record('1'), view: 'different' })
  assert.deepEqual(bridge.made.map((m) => [m.method, m.input]), [['get', '2'], ['get', '4'], ['get', 'gone']])
  assert.equal(log.infos.length, 2)
  assert.equal(log.errors.length, 2)
  assert.deepEqual([log.picks, log.terminals, log.folders, bridge.opened], [[], [], [], []])
  assert.equal(log.bar.shown, false)
})

test('on an older bridge the same build registers once and dispatches explicitly across hubs', async () => {
  const v = fakeVscode()
  const left = await setup(hosts, v, 'https://east.test', true)
  const right = await setup(hosts, v, 'https://west.test', true)
  assert.equal(v.log.commands.size, Object.keys(commands).length)
  const target = record('1', 'https://west.test')
  await right.run(commands.desktop, target)
  assert.deepEqual(left.bridge.made, [])
  assert.deepEqual(right.bridge.opened, [{ facet: STUDIO, view: 'desktop' }])
  assert.deepEqual(v.log.picks, [])
  right.disposable.dispose()
  await left.run(commands.desktop, target)
  assert.deepEqual(left.bridge.made, [])
  await left.run(commands.desktop, record('1', 'https://east.test'))
  assert.equal(left.bridge.opened.length, 1)
  left.disposable.dispose()
  assert.equal(v.log.commands.size, 0)
})
