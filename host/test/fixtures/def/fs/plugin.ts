import { readFileSync } from "node:fs"
import { definePlugin } from "@rookery/sdk"

export default definePlugin({ features: [{ id: "x", label: readFileSync("/etc/hostname", "utf8") }] })
