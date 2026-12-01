// Language servers over a channel: monaco-languageclient's client on a socket-shaped transport, so the editor gets
// completion, hover, diagnostics, definitions, rename and formatting from whatever answers on the other end. The
// host-side runner (plan section 3: the server next to the files, its stdio relayed over a hub stream) hands
// attachLanguageServer an LspChannel; webSocketChannel is one, for a server behind a WebSocket today.

import { MonacoLanguageClient } from "monaco-languageclient"
import { Uri } from "vscode"
import { CloseAction, ErrorAction } from "vscode-languageclient/browser"
import { WebSocketMessageReader, WebSocketMessageWriter } from "vscode-ws-jsonrpc"
import type { LanguageServer, LanguageServerConfig, LspChannel } from "./api"

/** Opens a WebSocket and resolves once it is open. Each frame is one JSON-RPC message, as vscode-ws-jsonrpc has it. */
export function webSocketChannel(url: string): Promise<LspChannel> {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(url)
    ws.addEventListener("error", () => reject(new Error(`the language server at ${url} didn't answer`)), { once: true })
    ws.addEventListener(
      "open",
      () =>
        resolve({
          send: (content) => ws.send(content),
          onMessage: (cb) => ws.addEventListener("message", (e) => cb(e.data)),
          onError: (cb) => ws.addEventListener("error", (e) => cb(e)),
          onClose: (cb) => ws.addEventListener("close", (e) => cb(e.code, e.reason)),
          dispose: () => ws.close(),
        }),
      { once: true },
    )
  })
}

/** Starts a language client for `config.languages` on a channel, and resolves once the server has initialized. */
export async function attachLanguageServer(config: LanguageServerConfig): Promise<LanguageServer> {
  const channel = await config.open()
  // vscode-ws-jsonrpc calls this shape an IWebSocket: send, three callbacks and dispose.
  const socket = { $type: "IWebSocket" as const, ...channel }
  const reader = new WebSocketMessageReader(socket)
  const writer = new WebSocketMessageWriter(socket)
  let closeIt: () => void = () => {}
  const closed = new Promise<void>((resolve) => {
    closeIt = resolve
  })
  reader.onClose(() => closeIt())
  const client = new MonacoLanguageClient({
    name: config.name,
    clientOptions: {
      documentSelector: config.languages.map((language) => ({ language })),
      initializationOptions: config.options,
      workspaceFolder: config.workspace
        ? { uri: Uri.file(config.workspace), name: config.workspace.split("/").pop() || config.workspace, index: 0 }
        : undefined,
      // A closed connection ends the client: the host-side runner decides whether to start the server again.
      errorHandler: { error: () => ({ action: ErrorAction.Continue }), closed: () => ({ action: CloseAction.DoNotRestart }) },
    },
    messageTransports: { reader, writer },
  })
  await client.start()
  return {
    closed,
    async dispose() {
      if (client.isRunning()) await client.stop().catch(() => {})
      channel.dispose()
      closeIt()
    },
  }
}
