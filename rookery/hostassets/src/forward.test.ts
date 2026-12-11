// The port forwarder on real sockets of 127.0.0.1, with a test bridge for the host: each connection is one
// Network.connect call, whose input is what the person's program sends and whose output is what the host's port answers.
import assert from 'node:assert/strict'
import * as net from 'node:net'
import { test } from 'node:test'
import { forward, type Forward } from './forward'
import { TestBridge, until, type Remote } from './testing'

const FACET = 'host.0123456789abcdef0123456789abcdef'

function setup() {
  const remotes: Remote[] = []
  const bridge = new TestBridge({ [FACET]: 'rookery.host' }, { streams: { connect: (r) => void remotes.push(r) } })
  const open: Forward[] = []
  const start = async (o: { port?: number; local?: number } = {}, changed?: () => void) => {
    const f = await forward(bridge, { facet: FACET, host: 'studio', port: o.port ?? 6080, name: 'novnc', protocol: 'http', local: o.local ?? 0 }, changed)
    open.push(f)
    return f
  }
  return { bridge, remotes, start, open }
}

const dial = (port: number) =>
  new Promise<net.Socket>((resolve, reject) => {
    // A program that is told the other side has ended ends its own.
    const s = net.connect({ port, host: '127.0.0.1', allowHalfOpen: true }, () => resolve(s))
    s.once('error', reject)
    s.on('end', () => s.end())
  })

/** What a socket receives, until `n` bytes are in or it ends. */
const receive = (s: net.Socket, n: number) =>
  new Promise<string>((resolve) => {
    let got = ''
    s.on('data', (d) => {
      got += d.toString('latin1')
      if (got.length >= n) resolve(got)
    })
    s.on('close', () => resolve(got))
  })

const cleanup = async (open: Forward[]) => {
  for (const f of open) await f.close()
}

test('pipes the bytes both ways through a connect call of the host', async () => {
  const { bridge, remotes, start, open } = setup()
  try {
    const f = await start()
    const c = await dial(f.local)
    c.write('GET / HTTP/1.0\r\n\r\n')
    await until(() => remotes.length === 1 && remotes[0].written.length > 0, 'the bytes')
    assert.deepEqual(bridge.made[0], { method: 'connect', input: { port: 6080 }, facet: FACET })
    assert.equal(Buffer.concat(remotes[0].written.map((w) => w.bytes)).toString(), 'GET / HTTP/1.0\r\n\r\n')
    assert.ok(remotes[0].written.every((w) => w.path === '/data'))
    const answer = receive(c, 6)
    remotes[0].emit('', 'HTTP/1')
    assert.equal(await answer, 'HTTP/1')
    c.destroy()
  } finally {
    await cleanup(open)
  }
})

test('carries a large stream whole and in order', async () => {
  const { remotes, start, open } = setup()
  try {
    const f = await start()
    const c = await dial(f.local)
    const sent = Buffer.alloc(3 << 20)
    for (let i = 0; i < sent.length; i++) sent[i] = (i * 31 + (i >> 8)) & 0xff
    c.write(sent)
    await until(() => Buffer.concat((remotes[0]?.written ?? []).map((w) => w.bytes)).length === sent.length, 'all the bytes')
    assert.ok(Buffer.concat(remotes[0].written.map((w) => w.bytes)).equals(sent))
    c.destroy()
  } finally {
    await cleanup(open)
  }
})

test('ends the call input when the program stops sending, and the connection when the host ends', async () => {
  const { remotes, start, open } = setup()
  try {
    const f = await start()
    const c = await dial(f.local)
    await until(() => remotes.length === 1)
    c.end()
    await until(() => remotes[0].closed, 'the end of the input')
    assert.equal(remotes[0].cancelled, false, 'the host may still answer')
    const answer = receive(c, 3)
    remotes[0].emit('', 'bye')
    remotes[0].end()
    assert.equal(await answer, 'bye')
  } finally {
    await cleanup(open)
  }
})

test('ends the call input when the program goes, and the connection when the call ends or fails', async () => {
  const { remotes, start, open } = setup()
  try {
    const f = await start()
    const a = await dial(f.local)
    const b = await dial(f.local)
    await until(() => remotes.length === 2 && f.open === 2, 'two connections')
    a.destroy()
    await until(() => remotes[0].closed, 'the end of the input')
    remotes[0].end()
    await until(() => f.open === 1, 'one connection')
    const closed = new Promise((r) => b.on('close', r))
    remotes[1].fail('Not Found', -32004)
    await closed
    await until(() => f.open === 0, 'none')
  } finally {
    await cleanup(open)
  }
})

test('takes another port where the local one is in use', async () => {
  const { start, open } = setup()
  const taken = net.createServer().listen(0, '127.0.0.1')
  await new Promise((r) => taken.once('listening', r))
  const port = (taken.address() as net.AddressInfo).port
  try {
    const f = await start({ local: port })
    assert.notEqual(f.local, port)
    assert.equal(f.port, 6080)
    ;(await dial(f.local)).destroy()
  } finally {
    taken.close()
    await cleanup(open)
  }
})

test('close stops listening and hangs up what is open', async () => {
  const { remotes, start } = setup()
  const changes: number[] = []
  const f = await start({}, () => changes.push(f.open))
  const c = await dial(f.local)
  await until(() => remotes.length === 1)
  const closed = new Promise((r) => c.on('close', r))
  await f.close()
  await closed
  assert.equal(remotes[0].cancelled, true)
  await assert.rejects(dial(f.local), { code: 'ECONNREFUSED' })
  assert.deepEqual(changes.slice(0, 1), [1], 'a connection is told when it comes')
})
