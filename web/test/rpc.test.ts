import { describe, expect, test } from "bun:test"
import type { ModuleHost } from "@aiviarium/sparrow-client"
import { hostRpc, SPACE_KEY } from "../src/rpc"

describe("the current space", () => {
  test("calls to plugins carry it while a page of the space is open; other calls never do", async () => {
    const sent: { facet: string; metadata?: Record<string, string> }[] = []
    const session = {
      call: async (facet: string, _m: string, _i: unknown, o: { metadata?: Record<string, string> }) => {
        sent.push({ facet, metadata: o.metadata })
        return null
      },
      open: (facet: string, _m: string, _i: unknown, o: { metadata?: Record<string, string> }) => {
        sent.push({ facet, metadata: o.metadata })
        return {}
      },
    }
    const rpc = hostRpc({ module: { facet: "rookery.console" }, session } as unknown as ModuleHost)
    await rpc.call("rookery.p.tasks", "list", null)
    const leaveA = rpc.enterSpace!("a")
    await rpc.call("rookery.p.tasks", "list", null)
    rpc.open("rookery.p.tasks", "watch", null)
    await rpc.call("rookery.settings", "list", {})
    const leaveB = rpc.enterSpace!("b")
    leaveA()
    await rpc.call("rookery.p.tasks", "list", null)
    leaveB()
    await rpc.call("rookery.p.tasks", "list", null)
    expect(sent.map((s) => s.metadata?.[SPACE_KEY])).toEqual([undefined, "a", "a", undefined, "b", undefined])
  })
})
