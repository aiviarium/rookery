// The hosts the module's hub lists (facet rookery.hosts) and what the module asks of one.
import type { Calls } from './common'

export interface Host {
  id: string
  name: string
  /** The host's facet, `host.<id>`. */
  facet: string
  state: string
  level: string
  capabilities?: { name: string; ready: boolean }[]
  sessions?: number
  home?: string
  filesFacet?: string
}

/** The caller needs use, and the host must still serve the capability when it reports them. */
export function usable(host: Host, capability?: 'terminals' | 'files'): boolean {
  if (host?.state !== 'online' || !host.facet || (host.level !== 'use' && host.level !== 'manage')) return false
  return !capability || !host.capabilities || host.capabilities.some((c) => c.name === capability && c.ready)
}

export interface ForwardPort {
  feature: string
  port: number
  name: string
  label?: string
  protocol: string
}

interface Page {
  hosts?: Host[]
  next?: unknown
}

/** At most this many pages of hosts are read. */
const MAX_PAGES = 50

/** The hosts the person may view, by name. */
export async function listHosts(bridge: Calls): Promise<Host[]> {
  const hosts: Host[] = []
  let after: unknown
  for (let i = 0; i < MAX_PAGES; i++) {
    const page = (await bridge.call('list', { types: [], states: [], labels: {}, ...(after !== undefined && { after }) })) as Page
    hosts.push(...(page.hosts ?? []))
    after = page.next
    if (after === undefined || after === null) break
  }
  return hosts.sort((a, b) => a.name.localeCompare(b.name))
}

/** The ports a host's features forward, which `ports` lists. */
export async function portsOf(bridge: Calls, host: Host): Promise<ForwardPort[]> {
  return ((await bridge.call('ports', undefined, host.facet)) as ForwardPort[] | null) ?? []
}
