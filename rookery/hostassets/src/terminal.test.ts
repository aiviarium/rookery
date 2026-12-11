// The terminal asset as messages: a test bridge stands for the host and a fake for xterm.js's Terminal.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { problem, TestBridge, theme, until, type Remote } from './testing'
import { run, type Fit, type Term, type TerminalLibs, type TerminalPage } from './terminal'

const FACET = 'host.0123456789abcdef0123456789abcdef'
const text = (b: Uint8Array) => new TextDecoder().decode(b)

class FakeTerm implements Term {
  static all: FakeTerm[] = []
  cols = 100
  rows = 30
  options: { theme?: object; fontFamily?: string } = {}
  written: string[] = []
  resets = 0
  addons: unknown[] = []
  handlers: { data?: (d: string) => void; binary?: (d: string) => void; resize?: (s: { cols: number; rows: number }) => void } = {}
  constructor(readonly init?: object) {
    FakeTerm.all.push(this)
  }
  loadAddon(a: unknown) {
    this.addons.push(a)
  }
  open() {}
  write(d: Uint8Array | string) {
    this.written.push(typeof d === 'string' ? d : text(d))
  }
  reset() {
    this.resets++
  }
  focus() {}
  onData(h: (d: string) => void) {
    this.handlers.data = h
  }
  onBinary(h: (d: string) => void) {
    this.handlers.binary = h
  }
  onResize(h: (s: { cols: number; rows: number }) => void) {
    this.handlers.resize = h
  }
}

class FakeFit implements Fit {
  fits = 0
  fit() {
    this.fits++
  }
}

class FakePage implements TerminalPage {
  screen = {}
  says: [string, string | undefined][] = []
  offered = false
  vars: Record<string, string> = {}
  next = () => {}
  say(note: string, tone?: 'critical') {
    this.says.push([note, tone])
  }
  offerNew(o: boolean) {
    this.offered = o
  }
  onNew(h: () => void) {
    this.next = h
  }
  onResize() {}
  theme(vars: Record<string, string>) {
    this.vars = vars
  }
  get last() {
    return this.says.at(-1)
  }
}

const libs: TerminalLibs = { Terminal: FakeTerm, FitAddon: FakeFit as unknown as TerminalLibs['FitAddon'] }
const session = (id: string, state = 'running') => ({ id, kind: 'terminal', state, startedAt: '2026-01-01T00:00:00Z' })

function host(opts: { saved?: unknown; get?: (id: string) => unknown } = {}) {
  FakeTerm.all = []
  const attached: Remote[] = []
  let n = 0
  const bridge = new TestBridge(
    { [FACET]: 'rookery.host' },
    {
      calls: { 'Sessions.open': () => session(`new-${++n}`), 'Sessions.get': (id) => (opts.get ?? ((i: string) => session(i)))(id as string) },
      streams: { attach: (r) => void attached.push(r) },
    },
    { theme: theme({ background: '#202020', foreground: '#ddd', accent: '#38f', mono: 'Fira Code' }) },
  )
  bridge.state = opts.saved
  const page = new FakePage()
  const stop = run(bridge, page, libs).stop
  return { bridge, page, attached, stop, term: () => FakeTerm.all[0] }
}

const opens = (b: TestBridge) => b.made.filter((m) => m.method === 'Sessions.open')

test('opens a terminal as big as the frame, attaches to it and remembers it', async () => {
  const { bridge, attached, term } = host()
  await until(() => attached.length === 1, 'the attach')
  assert.deepEqual(opens(bridge)[0].input, { kind: 'terminal', command: [], env: {}, size: { cols: 100, rows: 30 }, title: 'Terminal' })
  assert.deepEqual(attached[0].input, { session: 'new-1', readOnly: false, size: { cols: 100, rows: 30 } })
  assert.deepEqual(bridge.state, { session: 'new-1' })
  attached[0].emit('/output', 'hello\r\n')
  assert.deepEqual(term().written, ['hello\r\n'])
})

test('sends typing, the mouse and the size to the session, which takes them as input and control frames', async () => {
  const { attached, term } = host()
  await until(() => attached.length === 1)
  term().handlers.data!('ls é\r')
  term().handlers.binary!('\x1b[M\x80\xff')
  term().handlers.resize!({ cols: 132, rows: 43 })
  await until(() => attached[0].written.length === 3, 'the writes')
  const [typed, mouse, resize] = attached[0].written
  assert.deepEqual([typed.path, text(typed.bytes)], ['/input', 'ls é\r'])
  assert.deepEqual([mouse.path, [...mouse.bytes]], ['/input', [0x1b, 0x5b, 0x4d, 0x80, 0xff]])
  assert.deepEqual([resize.path, [...resize.bytes]], ['/control', [1, 4, 0, 132, 0, 43, 0]])
})

test('joins the terminal it showed before, while that runs', async () => {
  const { bridge, attached } = host({ saved: { session: 'kept' } })
  await until(() => attached.length === 1)
  assert.equal(opens(bridge).length, 0)
  assert.equal(attached[0].input.session, 'kept')
})

test('opens another where the terminal it showed ended or is gone', async () => {
  for (const get of [() => ({ id: 'kept', kind: 'terminal', state: 'exited' }), () => { throw problem('Not Found', 404) }]) {
    const { bridge, attached } = host({ saved: { session: 'kept' }, get })
    await until(() => attached.length === 1)
    assert.equal(opens(bridge).length, 1)
    assert.equal(attached[0].input.session, 'new-1')
  }
})

test('offers a new terminal when the program ends, and opens one on request', async () => {
  const { bridge, page, attached, term } = host({ saved: { session: 'kept' } })
  await until(() => attached.length === 1)
  attached[0].end()
  await until(() => page.offered, 'the offer')
  assert.deepEqual(page.last, ['The terminal ended.', undefined])
  page.next()
  await until(() => attached.length === 2, 'the second attach')
  assert.equal(page.offered, false)
  assert.equal(attached[1].input.session, 'new-1', 'a new terminal, not the one that ended')
  assert.equal(term().resets, 2)
  assert.equal(opens(bridge).length, 1)
})

test('says why when it cannot attach', async () => {
  const { page, attached } = host()
  await until(() => attached.length === 1)
  attached[0].fail('Forbidden')
  await until(() => page.offered)
  assert.deepEqual(page.last, ['The terminal was lost: Forbidden', 'critical'])
})

test('leaving hangs up and says nothing more', async () => {
  const { page, attached, stop } = host()
  await until(() => attached.length === 1)
  stop()
  await until(() => attached[0].cancelled, 'the hang up')
  await new Promise((r) => setTimeout(r, 20))
  assert.equal(page.offered, false)
  assert.deepEqual(page.says.filter(([n]) => n.includes('ended')), [])
})

test('wears the theme of the client, and again when it changes', async () => {
  const { bridge, page, term } = host()
  assert.equal(page.vars['--background'], '#202020')
  assert.deepEqual(term().options.theme, { background: '#202020', foreground: '#ddd', cursor: '#38f', selectionBackground: '#38f' })
  assert.equal(term().options.fontFamily, 'Fira Code')
  const fits = (term().addons[0] as FakeFit).fits
  bridge.wear({ kind: 'light', tokens: { background: '#fff', foreground: '#111' } })
  assert.deepEqual(term().options.theme, { background: '#fff', foreground: '#111', cursor: '#111' })
  assert.ok((term().addons[0] as FakeFit).fits > fits)
})
