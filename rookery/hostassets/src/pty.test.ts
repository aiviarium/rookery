// The pseudoterminal of a host's session in VS Code's terminal panel, with a test bridge for the host.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fakeVscode } from './fakevscode'
import { pseudoterminal } from './pty'
import { TestBridge, until, type Remote } from './testing'

const FACET = 'host.0123456789abcdef0123456789abcdef'

function setup(session?: string) {
  const attached: Remote[] = []
  const bridge = new TestBridge(
    { [FACET]: 'rookery.host' },
    { calls: { 'Sessions.open': () => ({ id: 'new-1', kind: 'terminal', state: 'running' }) }, streams: { attach: (r) => void attached.push(r) } },
  )
  const pty = pseudoterminal(fakeVscode().api, bridge, FACET, session)
  const out: string[] = []
  const closed: unknown[] = []
  pty.onDidWrite((s) => out.push(s))
  pty.onDidClose!((c) => closed.push(c))
  return { bridge, pty, attached, out, closed }
}

test('opens a terminal at the panel size and attaches to it on the host', async () => {
  const { bridge, pty, attached } = setup()
  pty.open({ columns: 90, rows: 25 })
  await until(() => attached.length === 1, 'the attach')
  assert.deepEqual(bridge.made[0], { method: 'Sessions.open', input: { kind: 'terminal', command: [], env: {}, size: { cols: 90, rows: 25 }, title: 'Terminal' }, facet: FACET })
  assert.deepEqual(bridge.made[1], { method: 'attach', input: { session: 'new-1', readOnly: false, size: { cols: 90, rows: 25 } }, facet: FACET })
})

test('joins a session that runs, without opening one', async () => {
  const { bridge, pty, attached } = setup('kept')
  pty.open(undefined)
  await until(() => attached.length === 1)
  assert.equal(bridge.made.length, 1)
  assert.deepEqual(attached[0].input, { session: 'kept', readOnly: false, size: { cols: 80, rows: 24 } })
})

test('sends typing and size, and shows output whole where a character is split between chunks', async () => {
  const { pty, attached, out } = setup('kept')
  pty.open({ columns: 80, rows: 24 })
  await until(() => attached.length === 1)
  pty.handleInput!('echo é\r')
  pty.setDimensions!({ columns: 120, rows: 40 })
  await until(() => attached[0].written.length === 2)
  assert.deepEqual(attached[0].written.map((w) => [w.path, [...w.bytes]]), [
    ['/input', [...new TextEncoder().encode('echo é\r')]],
    ['/control', [1, 4, 0, 120, 0, 40, 0]],
  ])
  const e = new TextEncoder().encode('é')
  attached[0].emit('/output', Uint8Array.of(0x68, e[0]))
  attached[0].emit('/output', Uint8Array.of(e[1], 0x21))
  assert.equal(out.join(''), 'hé!')
})

test('closing the panel leaves the session running, and the program ending closes the panel', async () => {
  const a = setup('kept')
  a.pty.open({ columns: 80, rows: 24 })
  await until(() => a.attached.length === 1)
  a.pty.close()
  await until(() => a.attached[0].cancelled, 'the detach')
  await new Promise((r) => setTimeout(r, 20))
  assert.deepEqual(a.closed, [])
  assert.deepEqual(a.out, [])

  const b = setup('kept')
  b.pty.open({ columns: 80, rows: 24 })
  await until(() => b.attached.length === 1)
  b.attached[0].end()
  await until(() => b.closed.length === 1, 'the close')
  assert.match(b.out.join(''), /terminal ended/)
})

test('says why a terminal cannot be used', async () => {
  const { pty, attached, out, closed } = setup('gone')
  pty.open({ columns: 80, rows: 24 })
  await until(() => attached.length === 1)
  attached[0].fail('Not Found')
  await until(() => closed.length === 1)
  assert.deepEqual(closed, [1])
  assert.match(out.join(''), /Cannot use the terminal: Not Found/)
})
