// A terminal of a host in a frame: xterm.js over Sessions.attach (rookery.hosts.host_clients.terminal_asset). The logic
// takes the page and the libraries as arguments, so a test drives it with a fake bridge and no browser;
// terminal.entry.ts wires the real ones.
import type { CodeBridge, CodeTheme } from 'sparrow-code'
import { cssVars, messageOf } from './common'
import { attach, binary, open, type Joined, type Size } from './session'

/** What the page offers the logic. */
export interface TerminalPage {
  /** The element xterm draws in. */
  screen: unknown
  /** What is going on, in a tone; empty to say nothing. */
  say(note: string, tone?: 'critical'): void
  /** Whether "New terminal" is offered. */
  offerNew(offered: boolean): void
  onNew(handler: () => void): void
  /** The frame's size changed. */
  onResize(handler: () => void): void
  theme(vars: Record<string, string>, kind: string): void
}

/** What xterm's Terminal gives the logic. */
export interface Term {
  cols: number
  rows: number
  options: { theme?: object; fontFamily?: string }
  loadAddon(addon: unknown): void
  open(parent: unknown): void
  write(data: Uint8Array | string): void
  reset(): void
  focus(): void
  onData(handler: (data: string) => void): unknown
  onBinary(handler: (data: string) => void): unknown
  onResize(handler: (size: Size) => void): unknown
}

export interface Fit {
  fit(): void
}

export interface TerminalLibs {
  Terminal: new (options?: object) => Term
  FitAddon: new () => Fit
}

/** xterm's colours from the client's tokens. */
export function xtermTheme(theme: CodeTheme): Record<string, string> {
  const t = theme.tokens
  const pick = (o: Record<string, string>) => Object.fromEntries(Object.entries(o).filter(([, v]) => v))
  return pick({ background: t.background, foreground: t.foreground, cursor: t.accent ?? t.foreground, selectionBackground: t.accent })
}

/** The session the frame last showed, which the client keeps for it between visits. */
interface Saved {
  session?: string
}

export function run(bridge: CodeBridge, page: TerminalPage, libs: TerminalLibs): { stop(): void } {
  const term = new libs.Terminal({ cursorBlink: true, allowProposedApi: false, scrollback: 5000 })
  const fit = new libs.FitAddon()
  term.loadAddon(fit)
  term.open(page.screen)

  const wear = (theme: CodeTheme) => {
    page.theme(cssVars(theme), theme.kind)
    term.options.theme = xtermTheme(theme)
    if (theme.tokens.mono) term.options.fontFamily = theme.tokens.mono
    fit.fit()
  }
  wear(bridge.context.theme)
  bridge.on('theme', wear)

  let joined: Joined | undefined
  let attempt = 0
  const size = (): Size => ({ cols: term.cols, rows: term.rows })

  const leave = () => {
    attempt++
    joined?.leave()
    joined = undefined
  }

  async function join(id: string, mine: number) {
    const j = (joined = attach(bridge, id, size(), (bytes) => term.write(bytes)))
    try {
      await j.ended
      if (mine === attempt) {
        page.say('The terminal ended.')
        page.offerNew(true)
      }
    } catch (e) {
      if (mine === attempt) {
        page.say(`The terminal was lost: ${messageOf(e)}`, 'critical')
        page.offerNew(true)
      }
    }
  }

  async function start(fresh: boolean) {
    leave()
    const mine = attempt
    page.offerNew(false)
    page.say('')
    term.reset()
    try {
      let id: string | undefined
      if (!fresh) {
        // A frame that is shown again picks its terminal up where the person left it, if it still runs.
        const saved = ((await bridge.getState().catch(() => undefined)) as Saved | null | undefined)?.session
        if (saved) {
          const s = (await bridge.call('Sessions.get', saved).catch(() => undefined)) as { state?: string } | undefined
          if (s?.state === 'running') id = saved
        }
      }
      if (mine !== attempt) return
      if (!id) {
        id = await open(bridge, size())
        await bridge.setState({ session: id } satisfies Saved)
      }
      if (mine !== attempt) return
      term.focus()
      await join(id, mine)
    } catch (e) {
      if (mine === attempt) {
        page.say(`Cannot open a terminal: ${messageOf(e)}`, 'critical')
        page.offerNew(true)
      }
    }
  }

  // The person's typing goes to the session; a binary string is what xterm sends for the mouse.
  const encoder = new TextEncoder()
  term.onData((data) => joined?.write(encoder.encode(data)))
  term.onBinary((data) => joined?.write(binary(data)))
  term.onResize((s) => joined?.resize(s))
  page.onResize(() => fit.fit())
  page.onNew(() => void start(true))
  fit.fit()
  void start(false)
  return { stop: leave }
}
