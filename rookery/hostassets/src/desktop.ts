// The shared desktop of a host in a frame: noVNC over a call of the host's Network.connect to the VNC port its
// features declare (rookery.hosts.host_clients.desktop_asset). The logic takes the page and the libraries as
// arguments, so a test drives it with a fake bridge and no browser; desktop.entry.ts wires the real ones.
import type { CodeBridge, CodeCall, CodeTheme } from 'sparrow-code'
import { cssVars, kindOf, messageOf, readAll, text } from './common'

/** Where workstation/desktop keeps the plain VNC password, below the agent's home: TigerVNC reads an obfuscated copy of it, noVNC needs this one. */
export const PASSWORD_FILE = '.config/tigervnc/password'

/** What the page offers the logic. */
export interface DesktopPage {
  /** The element noVNC draws in. */
  screen: unknown
  /** What is going on, in a tone; empty to say nothing. */
  say(note: string, tone?: 'critical'): void
  /** The theme as CSS custom properties, and whether it is light, dark or high contrast. */
  theme(vars: Record<string, string>, kind: string): void
  /** The person asks to connect again. */
  onReconnect(handler: () => void): void
  /** The person hands the desktop text to paste. */
  onPaste(handler: (text: string) => void): void
  /** The desktop's clipboard text, for the person's. */
  copy(text: string): void
  /** Asks for the password; undefined where the person gives none. */
  askPassword(): Promise<string | undefined>
}

/** What noVNC's RFB gives the logic. */
export interface Rfb {
  scaleViewport: boolean
  resizeSession: boolean
  background: string
  addEventListener(type: string, handler: (event: { detail: any }) => void): void
  disconnect(): void
  sendCredentials(credentials: { password: string }): void
  clipboardPasteFrom(text: string): void
}

export interface DesktopLibs {
  RFB: new (target: unknown, channel: unknown, options?: { credentials?: { password?: string } }) => Rfb
  /** The WebSocket stand-in of a call's bytes (sparrow-code's socketOf). */
  socketOf(call: CodeCall, input?: string, output?: string): unknown
}

interface HostPort {
  port: number
  protocol: string
}

/** The VNC password of the shared desktop, read from the agent's home as `rookery desktop` reads the RDP one; undefined where the file is missing. */
export async function vncPassword(bridge: CodeBridge): Promise<string | undefined> {
  const status = (await bridge.call('Host.status')) as { roots?: { path: string }[] }
  const home = status.roots?.[0]?.path
  if (!home) return undefined
  const file = bridge.stream('Files.read', { path: `${home}/${PASSWORD_FILE}` })
  try {
    return text(await readAll(file, '/data')).split('\n')[0].trim() || undefined
  } catch (e) {
    if (kindOf(e) === 'not_found') return undefined
    throw e
  }
}

export function run(bridge: CodeBridge, page: DesktopPage, libs: DesktopLibs): { stop(): void } {
  let rfb: Rfb | undefined
  let call: CodeCall | undefined
  let attempt = 0

  const wear = (theme: CodeTheme) => {
    page.theme(cssVars(theme), theme.kind)
    if (rfb) rfb.background = theme.tokens.background ?? ''
  }
  wear(bridge.context.theme)
  bridge.on('theme', wear)

  const hangUp = () => {
    attempt++
    try {
      rfb?.disconnect()
    } catch {
      // a connection that never opened has nothing to close
    }
    call?.cancel()
    rfb = call = undefined
  }

  async function connect() {
    hangUp()
    const mine = attempt
    page.say('Connecting…')
    try {
      const ports = (await bridge.call('ports')) as HostPort[]
      const vnc = ports.find((p) => p.protocol === 'vnc')
      if (!vnc) return page.say('This host has no shared desktop: add workstation/desktop to its profile and apply it.', 'critical')
      const password = await vncPassword(bridge).catch(() => undefined)
      if (mine !== attempt) return
      const c = (call = bridge.stream('connect', { port: vnc.port }))
      const r = (rfb = new libs.RFB(page.screen, libs.socketOf(c, '/data', ''), { credentials: password === undefined ? {} : { password } }))
      // The shared desktop keeps its size: a viewer scales the picture to its frame (rookery.hosts.host_clients.desktop_asset).
      r.scaleViewport = true
      r.resizeSession = false
      r.background = bridge.context.theme.tokens.background ?? ''
      r.addEventListener('connect', () => mine === attempt && page.say(''))
      r.addEventListener('disconnect', (e) => {
        if (mine !== attempt) return
        page.say(e.detail?.clean ? 'Disconnected.' : 'The connection to the desktop was lost.', e.detail?.clean ? undefined : 'critical')
        c.cancel()
      })
      r.addEventListener('securityfailure', (e) => mine === attempt && page.say(`The desktop refused the connection${e.detail?.reason ? `: ${e.detail.reason}` : ''}.`, 'critical'))
      r.addEventListener('credentialsrequired', () => {
        void page.askPassword().then((p) => (p === undefined ? r.disconnect() : r.sendCredentials({ password: p })))
      })
      r.addEventListener('clipboard', (e) => page.copy(String(e.detail?.text ?? '')))
    } catch (e) {
      if (mine === attempt) page.say(`Cannot open the desktop: ${messageOf(e)}`, 'critical')
    }
  }

  page.onReconnect(() => void connect())
  page.onPaste((t) => rfb?.clipboardPasteFrom(t))
  void connect()
  return { stop: hangUp }
}
