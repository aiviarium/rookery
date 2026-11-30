import { describe, expect, test } from "bun:test"
import type { Api } from "../src/api"
import { makeSettings } from "../src/settings"

describe("settings", () => {
  test("a read without a place resolves in the call's space; one that names a place keeps it", async () => {
    const asked: unknown[] = []
    const api = {
      settings: {
        get: async (k: unknown) => {
          asked.push(k)
          return { namespace: "p", key: "p.x" }
        },
        list: async (q: unknown) => {
          asked.push(q)
          return []
        },
      },
    } as unknown as Api
    const s = makeSettings(api, "p", { space: "s1" })
    await s.get("x")
    await s.get("p.x", { host: "h1" })
    await s.all()
    expect(asked).toEqual([
      { namespace: "p", key: "p.x", space: "s1" },
      { namespace: "p", key: "p.x", host: "h1" },
      { namespace: "p", space: "s1" },
    ])
  })
})
