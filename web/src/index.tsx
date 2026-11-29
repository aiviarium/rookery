// Rookery's web module: the entry the hub's client loads from the rookery.console facet's web.modules.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { namespaceOf, uiFor } from "@aiviarium/sparrow-client/ui"
import { Api } from "./api"
import { registerConsole } from "./app"
import { hostRpc } from "./rpc"

export default function register(host: ModuleHost): void {
  const stop = registerConsole(uiFor(host), new Api(hostRpc(host)), namespaceOf(host.module.facet))
  host.onDispose(stop)
}
