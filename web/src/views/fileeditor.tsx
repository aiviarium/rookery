// A text file on a host in the code editor: opened through the host's file methods, saved with the SHA-256 it was
// read at (Files.write's ifMatch), so a file that changed on the host since is a conflict the person decides, not an
// overwrite. The file is watched with Files.stat while it is open: a clean editor follows a change on disk, a dirty
// one says so. A file bigger than one read opens read-only (labelled), never cut.

import { Badge, Button, Callout, IconButton } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createSignal, onCleanup, Show } from "solid-js"
import type { FileInfo } from "../api"
import { attachFor, type LspHost, type LspStatus } from "../lsp"
import { Code, describe } from "../rpc"
import { copyText } from "./clipboard"
import { CodeEditor } from "./code"
import type { Ctx } from "./common"

/** The calls a file editor makes, bound to one path and account. */
export interface FileStore {
  /** The file's content and its SHA-256. */
  read(): Promise<{ info: FileInfo; sha256: Uint8Array; data: Uint8Array }>
  /** What the path is now, without its content. */
  stat(): Promise<FileInfo | null>
  /** Writes the file: only while its SHA-256 is `ifMatch`, or over whatever is there when it is absent. */
  write(data: Uint8Array, ifMatch?: Uint8Array): Promise<FileInfo>
}

/** Whether a write was refused because the file changed since it was read (status Aborted, core section 8). */
export const isConflict = (e: unknown) => (e as { code?: number } | undefined)?.code === Code.aborted

export async function sha256(data: Uint8Array): Promise<Uint8Array | undefined> {
  try {
    return new Uint8Array(await crypto.subtle.digest("SHA-256", data as BufferSource))
  } catch {
    return undefined
  }
}

const same = (a: FileInfo | null, b: FileInfo) => !!a && a.size === b.size && +a.modifiedAt === +b.modifiedAt

export interface FileEditorProps {
  ctx: Ctx
  store: FileStore
  path: string
  /** Whether the host lets this account write the file. */
  writable: boolean
  /** How often the file is looked at on the host, in ms. 0: not at all. Default 5000. */
  watch?: number
  /** Language servers on the host: the file's own server runs in its workspace while it is open. */
  lsp?: { host: LspHost; key: string }
  /** More buttons in the toolbar, before Save. */
  actions?: JSX.Element
  /** Called when the file has been read or saved, for the view's size and date. */
  onInfo?: (info: FileInfo) => void
}

type State = { text: string; saved: string; sha?: Uint8Array; info: FileInfo; partial: boolean }

export function FileEditor(p: FileEditorProps): JSX.Element {
  const enc = new TextEncoder()
  const [state, setState] = createSignal<State>()
  const [text, setText] = createSignal("")
  const [error, setError] = createSignal<string>()
  const [conflict, setConflict] = createSignal(false)
  const [changed, setChanged] = createSignal(false)
  const [busy, setBusy] = createSignal(false)
  const dirty = () => !!state() && text() !== state()!.saved
  const [lspStatus, setLspStatus] = createSignal<LspStatus>()
  let releaseLsp: (() => void) | undefined
  let gone = false
  onCleanup(() => {
    gone = true
    releaseLsp?.()
  })
  // Once Monaco is up, the host's server for this file's language (if installed) is attached to it.
  const startLsp = async () => {
    if (!p.lsp || !p.ctx.code || releaseLsp) return
    try {
      const code = await p.ctx.code()
      const release = await attachFor(code, p.lsp.host, p.lsp.key, p.path, setLspStatus)
      if (gone) release?.()
      else releaseLsp = release
    } catch {
      // No language server is no reason to stop editing; the badge simply isn't there.
    }
  }

  const adopt = async (info: FileInfo, data: Uint8Array, sha?: Uint8Array) => {
    const s = new TextDecoder().decode(data)
    setState({ text: s, saved: s, sha: sha ?? (await sha256(data)), info, partial: info.size > data.length })
    setText(s)
    setConflict(false)
    setChanged(false)
    p.onInfo?.(info)
  }
  const open = async () => {
    try {
      setError(undefined)
      const r = await p.store.read()
      await adopt(r.info, r.data, r.sha256)
    } catch (e) {
      setError(describe(e))
    }
  }
  void open()

  const save = async (force = false) => {
    const s = state()
    if (!s || busy() || s.partial || !p.writable) return
    setBusy(true)
    try {
      const data = enc.encode(text())
      const info = await p.store.write(data, force ? undefined : s.sha)
      setState({ ...s, saved: text(), sha: await sha256(data), info })
      setConflict(false)
      setChanged(false)
      setError(undefined)
      p.onInfo?.(info)
    } catch (e) {
      if (isConflict(e)) setConflict(true)
      else setError(describe(e))
    } finally {
      setBusy(false)
    }
  }

  // Watch the file: a clean editor takes what is on disk, a dirty one is told.
  const every = p.watch ?? 5000
  if (every > 0) {
    const timer = setInterval(async () => {
      const s = state()
      if (!s || busy()) return
      try {
        const now = await p.store.stat()
        if (!now || same(now, s.info)) return
        if (dirty()) setChanged(true)
        else await open()
      } catch {
        // A host that doesn't answer is shown by the next save, not by the watch.
      }
    }, every)
    onCleanup(() => clearInterval(timer))
  }

  const [wrap, setWrap] = createSignal(savedWrap())
  const toggleWrap = () => {
    const w = !wrap()
    setWrap(w)
    saveWrap(w)
  }
  const copy = async () =>
    p.ctx.ui.toast((await copyText(text())) ? { title: "Copied", tone: "ok" } : { title: "Could not copy", tone: "danger" })

  return (
    <div class="rk-file" data-file={dirty() ? "dirty" : "clean"}>
      <Show when={error()}>{(m) => <Callout tone="danger">{m()}</Callout>}</Show>
      <Show when={conflict()}>
        <Callout tone="warn" title="Changed on the host">
          <div class="rk-row rk-row--tight">
            <Button size="sm" variant="danger" onClick={() => void save(true)}>
              Overwrite
            </Button>
            <Button size="sm" onClick={() => void open()}>
              Reload
            </Button>
          </div>
        </Callout>
      </Show>
      <Show when={changed() && !conflict()}>
        <Callout tone="info" title="Changed on the host">
          <div class="rk-row rk-row--tight">
            <Button size="sm" onClick={() => void open()}>
              Reload
            </Button>
          </div>
        </Callout>
      </Show>
      <Show when={state()}>
        {(s) => (
          <>
            <div class="rk-file__bar">
              <Show when={dirty()} fallback={<Badge>Saved</Badge>}>
                <Badge tone="warn">Unsaved changes</Badge>
              </Show>
              <Show when={!p.writable || s().partial}>
                <Badge>Read-only</Badge>
              </Show>
              <Show when={lspStatus()}>
                {(l) => (
                  <Badge tone={l().state === "ready" ? "ok" : "warn"}>
                    {l().state === "ready" ? l().server : `${l().server}: ${l().state}`}
                  </Badge>
                )}
              </Show>
              <span class="rk-grow" />
              <IconButton
                icon="wrap-text"
                label="Wrap lines"
                size="sm"
                variant={wrap() ? "primary" : "ghost"}
                onClick={toggleWrap}
              />
              <IconButton icon="copy" label="Copy contents" size="sm" variant="ghost" onClick={() => void copy()} />
              {p.actions}
              <Show when={dirty()}>
                <Button size="sm" onClick={() => setText(s().saved)}>
                  Revert
                </Button>
              </Show>
              <Show when={p.writable && !s().partial}>
                <Button size="sm" variant="primary" icon="check" busy={busy()} disabled={!dirty()} onClick={() => void save()}>
                  Save
                </Button>
              </Show>
            </div>
            <div class="rk-file__body">
              <CodeEditor
                ctx={p.ctx}
                bare
                label={`Editing ${p.path}`}
                path={p.path}
                value={text()}
                readOnly={!p.writable || s().partial}
                options={{ wordWrap: wrap() ? "on" : "off" }}
                onChange={setText}
                onSave={() => void save()}
                onReady={() => void startLsp()}
              />
            </div>
          </>
        )}
      </Show>
    </div>
  )
}

const wrapKey = "rookery.file.wrap"
function savedWrap(): boolean {
  try {
    return localStorage.getItem(wrapKey) === "1"
  } catch {
    return false
  }
}
function saveWrap(on: boolean): void {
  try {
    localStorage.setItem(wrapKey, on ? "1" : "0")
  } catch {
    // a per-viewer convenience only
  }
}
