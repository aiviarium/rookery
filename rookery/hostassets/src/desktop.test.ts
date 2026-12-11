// The desktop asset as messages: a test bridge stands for the host, a fake for noVNC's RFB, and the real
// socketOf of the Sparrow helper carries the bytes between them.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { socketOf } from 'sparrow-code'
import { run, type DesktopLibs, type DesktopPage, type Rfb } from './desktop'
import { TestBridge, theme, until, type Remote, type Script } from './testing'

const FACET = 'host.0123456789abcdef0123456789abcdef'

class FakeRfb implements Rfb {
  static all: FakeRfb[] = []
  scaleViewport = false
  resizeSession = true
  background = ''
  disconnected = false
  sent: { password: string }[] = []
  pasted: string[] = []
  private listeners: Record<string, ((e: { detail: any }) => void)[]> = {}
  constructor(
    readonly target: unknown,
    readonly channel: any,
    readonly options: { credentials?: { password?: string } } | undefined,
  ) {
    FakeRfb.all.push(this)
  }
  addEventListener(type: string, h: (e: { detail: any }) => void) {
    ;(this.listeners[type] ??= []).push(h)
  }
  emit(type: string, detail: unknown = {}) {
    for (const h of this.listeners[type] ?? []) h({ detail })
  }
  disconnect() {
    this.disconnected = true
  }
  sendCredentials(c: { password: string }) {
    this.sent.push(c)
  }
  clipboardPasteFrom(t: string) {
    this.pasted.push(t)
  }
}

class FakePage implements DesktopPage {
  screen = { id: 'screen' }
  says: [string, string | undefined][] = []
  vars: Record<string, string> = {}
  kind = ''
  copied: string[] = []
  typed: string | undefined = 'typed-password'
  asked = 0
  reconnect = () => {}
  paste = (_: string) => {}
  say(note: string, tone?: 'critical') {
    this.says.push([note, tone])
  }
  theme(vars: Record<string, string>, kind: string) {
    this.vars = vars
    this.kind = kind
  }
  onReconnect(h: () => void) {
    this.reconnect = h
  }
  onPaste(h: (t: string) => void) {
    this.paste = h
  }
  copy(t: string) {
    this.copied.push(t)
  }
  async askPassword() {
    this.asked++
    return this.typed
  }
  get last() {
    return this.says.at(-1)
  }
}

const libs = (): DesktopLibs => ({ RFB: FakeRfb as unknown as DesktopLibs['RFB'], socketOf })

const ports = () => [
  { feature: 'workstation/desktop', port: 5901, name: 'vnc', label: 'Desktop', protocol: 'vnc' },
  { feature: 'workstation/desktop', port: 6080, name: 'novnc', label: 'Desktop in a browser', protocol: 'http' },
]

/** A host whose password file holds `password`, or is not there where it is undefined. */
function host(over: { password?: string; ports?: unknown[] } = {}, streams: Script['streams'] = {}) {
  const password = 'password' in over ? over.password : 'secret99'
  FakeRfb.all = []
  const bridge = new TestBridge(
    { [FACET]: 'rookery.host' },
    {
      calls: { ports: () => over.ports ?? ports(), 'Host.status': () => ({ roots: [{ path: '/home/agent', writable: true }] }) },
      streams: {
        'Files.read': (r) => {
          assert.deepEqual(r.input, { path: '/home/agent/.config/tigervnc/password' })
          if (password === undefined) return r.fail('Not Found')
          r.emit('/data', `${password}\n`)
          r.end()
        },
        connect: () => {},
        ...streams,
      },
    },
    { theme: theme({ background: '#101010', foreground: '#eee', mono: 'monospace' }) },
  )
  const page = new FakePage()
  return { bridge, page, session: run(bridge, page, libs()) }
}

const rfbOf = async (i = 0) => {
  await until(() => FakeRfb.all.length > i, 'the viewer')
  return FakeRfb.all[i]
}

test('connects to the VNC port with the host password, scaled to the frame and never resizing the desktop', async () => {
  let remote: Remote | undefined
  const { bridge, page } = host({}, { connect: (r) => (remote = r) })
  const rfb = await rfbOf()
  assert.deepEqual(bridge.made.find((m) => m.method === 'connect')?.input, { port: 5901 })
  assert.equal(rfb.target, page.screen)
  assert.deepEqual(rfb.options, { credentials: { password: 'secret99' } })
  assert.equal(rfb.scaleViewport, true)
  assert.equal(rfb.resizeSession, false)
  assert.ok(page.says.every(([note]) => !note.includes('secret99')), 'the password is shown nowhere')

  // The viewer's bytes go into the call's /data and the host's come back as messages.
  const sock = rfb.channel
  sock.binaryType = 'arraybuffer'
  const got: number[][] = []
  sock.onmessage = (e: { data: ArrayBuffer }) => got.push([...new Uint8Array(e.data)])
  sock.send(Uint8Array.of(1, 2, 3))
  await until(() => remote!.written.length === 1, 'the viewer bytes')
  assert.deepEqual([remote!.written[0].path, [...remote!.written[0].bytes]], ['/data', [1, 2, 3]])
  remote!.emit('', Uint8Array.of(9, 8))
  await until(() => got.length === 1, 'the host bytes')
  assert.deepEqual(got, [[9, 8]])
})

test('says so where the host shares no desktop, and calls nothing to connect', async () => {
  const { bridge, page } = host({ ports: [ports()[1]] })
  await until(() => page.says.some(([n]) => n.includes('no shared desktop')), 'the message')
  assert.equal(page.last?.[1], 'critical')
  assert.equal(FakeRfb.all.length, 0)
  assert.ok(!bridge.made.some((m) => m.method === 'connect'))
})

test('asks the person for the password where the host has none to give', async () => {
  const { page } = host({ password: undefined })
  const rfb = await rfbOf()
  assert.deepEqual(rfb.options, { credentials: {} })
  rfb.emit('credentialsrequired')
  await until(() => rfb.sent.length === 1, 'the credentials')
  assert.deepEqual(rfb.sent, [{ password: 'typed-password' }])
  assert.equal(page.asked, 1)
})

test('hangs up where the person gives no password', async () => {
  const { page } = host({ password: undefined })
  page.typed = undefined
  const rfb = await rfbOf()
  rfb.emit('credentialsrequired')
  await until(() => rfb.disconnected, 'the hang up')
})

test('reconnect ends the connection and makes another', async () => {
  const remotes: Remote[] = []
  const { page } = host({}, { connect: (r) => void remotes.push(r) })
  const first = await rfbOf()
  await until(() => remotes.length === 1)
  page.reconnect()
  const second = await rfbOf(1)
  assert.equal(first.disconnected, true)
  assert.equal(remotes[0].cancelled, true)
  assert.notEqual(second, first)
  assert.equal(remotes.length, 2)
  assert.equal(remotes[1].cancelled, false)
})

test('copies the desktop clipboard to the person and the person text to the desktop', async () => {
  const { page } = host()
  const rfb = await rfbOf()
  rfb.emit('clipboard', { text: 'from the desktop' })
  assert.deepEqual(page.copied, ['from the desktop'])
  page.paste('from the person')
  assert.deepEqual(rfb.pasted, ['from the person'])
})

test('tells a lost connection and a refused one', async () => {
  let remote: Remote | undefined
  const { page } = host({}, { connect: (r) => (remote = r) })
  const rfb = await rfbOf()
  rfb.emit('securityfailure', { reason: 'Authentication failed' })
  assert.deepEqual(page.last, ['The desktop refused the connection: Authentication failed.', 'critical'])
  rfb.emit('disconnect', { clean: false })
  assert.deepEqual(page.last, ['The connection to the desktop was lost.', 'critical'])
  assert.equal(remote?.cancelled, true)
})

test('wears the theme of the client, and again when it changes', async () => {
  const { bridge, page } = host()
  const rfb = await rfbOf()
  assert.equal(page.vars['--background'], '#101010')
  assert.equal(page.vars['--mono'], 'monospace')
  assert.equal(page.kind, 'dark')
  assert.equal(rfb.background, '#101010')
  bridge.wear({ kind: 'light', tokens: { background: '#fafafa' } })
  assert.equal(page.vars['--background'], '#fafafa')
  assert.equal(page.kind, 'light')
  assert.equal(rfb.background, '#fafafa')
})
