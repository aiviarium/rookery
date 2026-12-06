// A second third-party server half, to tell one plugin's process from another's.
import { defineServer, t } from "@rookery/sdk"

export default defineServer((rk) => {
  rk.facet("", (f) => {
    f.method("pid", { input: t.unit, output: t.struct({ pid: t.uint }) }, () => ({ pid: process.pid }))
    f.method("crash", { input: t.unit, output: t.unit }, () => process.exit(3))
  })
})
