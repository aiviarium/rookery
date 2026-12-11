// The desktop asset's page: noVNC and the document around it (desktop.html) given to run().
import RFB from '@novnc/novnc'
import { connect, socketOf } from 'sparrow-code'
import { run, type DesktopPage } from './desktop'

const $ = <T extends HTMLElement>(id: string) => document.getElementById(id) as T

const note = $('note')
const passwordForm = $<HTMLFormElement>('password-form')
const passwordField = $<HTMLInputElement>('password')
const clipboard = $<HTMLTextAreaElement>('clipboard')
let reconnect = () => {}
let paste = (_: string) => {}
let wanted: ((p: string | undefined) => void) | undefined

const page: DesktopPage = {
  screen: $('screen'),
  say(text, tone) {
    note.textContent = text
    note.hidden = text === ''
    note.dataset.tone = tone ?? ''
  },
  theme(vars, kind) {
    for (const [name, value] of Object.entries(vars)) document.documentElement.style.setProperty(name, value)
    document.documentElement.dataset.theme = kind
  },
  onReconnect: (h) => (reconnect = h),
  onPaste: (h) => (paste = h),
  copy(text) {
    // The page may not write the person's clipboard unasked: keep the text where the Copy button can reach it.
    clipboard.value = text
    $('copy').hidden = text === ''
    void navigator.clipboard?.writeText(text).catch(() => {})
  },
  askPassword: () =>
    new Promise((resolve) => {
      wanted = resolve
      passwordForm.hidden = false
      passwordField.focus()
    }),
}

$('reconnect').addEventListener('click', () => reconnect())
$('paste').addEventListener('click', () => {
  void navigator.clipboard?.readText().then(paste, () => {})
})
$('copy').addEventListener('click', () => {
  clipboard.select()
  document.execCommand('copy')
})
document.addEventListener('paste', (e) => {
  const t = e.clipboardData?.getData('text/plain')
  if (t) paste(t)
})
passwordForm.addEventListener('submit', (e) => {
  e.preventDefault()
  const p = passwordField.value
  passwordField.value = ''
  passwordForm.hidden = true
  wanted?.(p)
  wanted = undefined
})

const bridge = await connect()
run(bridge, page, { RFB, socketOf })
