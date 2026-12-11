// The terminal asset's page: xterm.js and the document around it (terminal.html) given to run().
import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import { connect } from 'sparrow-code'
import { run, type TerminalPage } from './terminal'

const $ = <T extends HTMLElement>(id: string) => document.getElementById(id) as T

const note = $('note')
const again = $('new')

const page: TerminalPage = {
  screen: $('screen'),
  say(text, tone) {
    note.textContent = text
    note.hidden = text === ''
    note.dataset.tone = tone ?? ''
  },
  offerNew: (offered) => (again.hidden = !offered),
  onNew: (h) => again.addEventListener('click', h),
  onResize: (h) => new ResizeObserver(h).observe($('screen')),
  theme(vars, kind) {
    for (const [name, value] of Object.entries(vars)) document.documentElement.style.setProperty(name, value)
    document.documentElement.dataset.theme = kind
  },
}

const bridge = await connect()
run(bridge, page, { Terminal, FitAddon })
