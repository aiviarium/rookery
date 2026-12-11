// A port of a host on this machine: a server on 127.0.0.1 that pipes each connection through the host's
// Network.connect (rookery.hosts.host_clients.vscode_module), as `rookery forward` does from the command line.
import * as net from 'node:net'
import type { Calls } from './common'

export interface ForwardOptions {
  /** The host's facet, `host.<id>`. */
  facet: string
  /** The host's name, for the person. */
  host: string
  /** The host's port. */
  port: number
  /** What the host calls the port, such as novnc. */
  name?: string
  /** What runs there, such as http. */
  protocol?: string
  /** The local port; the host's own by default, any free one where it is taken. */
  local?: number
}

export interface Forward {
  readonly host: string
  readonly port: number
  readonly name?: string
  readonly protocol?: string
  /** The local port. */
  readonly local: number
  /** The connections that are open. */
  readonly open: number
  /** Stops listening and hangs up what is open. */
  close(): Promise<void>
}

export async function forward(bridge: Calls, o: ForwardOptions, changed: () => void = () => {}): Promise<Forward> {
  const sockets = new Set<net.Socket>()
  const server = net.createServer({ allowHalfOpen: true }, (sock) => {
    sockets.add(sock)
    changed()
    // Each connection is a call of the host: its input is the viewer's bytes, its output the host's.
    const call = bridge.stream('connect', { port: o.port }, o.facet)
    call.ondata = (path, bytes) => {
      if (path === '' && !sock.destroyed) sock.write(bytes)
    }
    sock.on('data', (chunk) => {
      // One chunk at a time: the call takes the next once the host has taken this one.
      sock.pause()
      call.write('/data', chunk).then(
        () => sock.resume(),
        () => sock.destroy(),
      )
    })
    sock.on('end', () => call.close())
    sock.on('error', () => sock.destroy())
    sock.on('close', () => {
      sockets.delete(sock)
      call.cancel()
      changed()
    })
    call.done.then(
      () => sock.end(),
      () => sock.destroy(),
    )
  })

  const listen = (port: number) =>
    new Promise<number>((resolve, reject) => {
      const failed = (e: Error) => reject(e)
      server.once('error', failed)
      server.listen(port, '127.0.0.1', () => {
        server.off('error', failed)
        resolve((server.address() as net.AddressInfo).port)
      })
    })
  let local: number
  try {
    local = await listen(o.local ?? o.port)
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code !== 'EADDRINUSE') throw e
    local = await listen(0)
  }
  server.on('error', () => {})

  return {
    host: o.host,
    port: o.port,
    name: o.name,
    protocol: o.protocol,
    local,
    get open() {
      return sockets.size
    },
    close: () =>
      new Promise<void>((resolve) => {
        server.close(() => resolve())
        for (const s of sockets) s.destroy()
      }),
  }
}
