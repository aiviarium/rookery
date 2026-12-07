import { defineServer, RookeryError, t } from "@rookery/sdk"

export default defineServer((rk) => {
  rk.facet("", (f) => {
    f.method(
      "greet",
      {
        input: t.struct({ name: t.string }),
        output: t.struct({ greeting: t.string, as: t.optional(t.string), from: t.string }),
      },
      (ctx, { name }) => ({ greeting: `Hello, ${name}`, as: ctx.user, from: rk.id }),
    )
    f.method("where", { input: t.unit, output: t.struct({ space: t.optional(t.string) }) }, (ctx) => ({
      space: ctx.space ?? undefined,
    }))
    f.method("reset", { level: "manage", input: t.unit, output: t.bool }, () => true)
    f.method(
      "remember",
      { input: t.struct({ value: t.string }), output: t.struct({ stored: t.string }) },
      async (_, { value }) => {
        const key = { namespace: rk.id, name: "last", scope: "global" as const }
        await rk.api.secrets.set({ key, value: new TextEncoder().encode(value) })
        return { stored: new TextDecoder().decode(await rk.api.secrets.get(key)) }
      },
    )
    f.method("slow", { input: t.unit, output: t.string }, (ctx) => {
      return new Promise((resolve) => {
        const timer = setTimeout(() => resolve("late"), 60_000)
        ctx.signal.addEventListener("abort", async () => {
          clearTimeout(timer)
          await Bun.sleep(75)
          console.info("unary handler finished cleanup")
          resolve("cancelled")
        })
      })
    })
    f.method("pid", { input: t.unit, output: t.struct({ pid: t.uint }) }, () => ({ pid: process.pid }))
    f.method(
      "env",
      { input: t.unit, output: t.struct({ names: t.list(t.string), home: t.optional(t.string) }) },
      () => ({ names: Object.keys(process.env).sort(), home: process.env.HOME }),
    )
    f.method("crash", { input: t.unit, output: t.unit }, () => process.exit(3))
    f.method("fail", { input: t.unit, output: t.unit }, () => {
      throw new RookeryError("not_found", "no thing x", {
        variant: "missing",
        value: { kind: "thing", id: "x" },
      })
    })
    f.stream("count", { input: t.struct({ to: t.uint }), output: t.uint }, async function* (_, { to }) {
      for (let i = 1; i <= to; i++) yield i
    })
  })
  rk.facet("greeter", (f) =>
    f.method(
      "hello",
      {
        input: t.struct({ name: t.optional(t.string) }),
        output: t.struct({ hello: t.string, from: t.string }),
      },
      (_, { name }) => ({ hello: name ?? "you", from: rk.id }),
    ),
  )
  rk.jobs.handle("echo.build", async (job, { n }) => {
    await job.progress(1, 2, "halfway")
    await job.step({ id: "build", name: "Build", state: "running" })
    await job.log(`building ${n}`)
    await job.step({ id: "build", name: "Build", state: "succeeded" })
    return { built: Number(n) * 2, attempt: job.attempt, kind: job.kind }
  })
  rk.onDispose(async () => {
    const key = { namespace: rk.id, name: "disposed", scope: "global" as const }
    await rk.api.secrets.set({ key, value: new TextEncoder().encode("yes") })
  })
})
