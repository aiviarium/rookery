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
      { input: t.struct({ value: t.value }), output: t.struct({ stored: t.value }) },
      async (_, { value }) => {
        await rk.storage.set("last", value)
        return { stored: await rk.storage.get("last") }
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
    await job.log(`building ${n}`)
    return { built: Number(n) * 2, attempt: job.attempt, kind: job.kind }
  })
  rk.onDispose(async () => {
    await rk.storage.set("disposed", true)
  })
})
