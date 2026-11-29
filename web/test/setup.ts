// Test preload: a DOM (happy-dom), the UI kit's sources, and .tsx through Solid's compiler.
// Run with Bun's browser conditions (bun run test), so Solid resolves to its browser build.

import { GlobalRegistrator } from "@happy-dom/global-registrator"
import { plugin } from "bun"
import { solidTsx, syncKit } from "../tools/solid"

syncKit()
GlobalRegistrator.register({ url: "http://localhost/", width: 1280, height: 800 })
plugin(solidTsx({ dev: true }))
