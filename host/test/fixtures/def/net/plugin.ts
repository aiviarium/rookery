import { definePlugin } from "@rookery/sdk"

const res = await fetch("http://192.0.2.1/")
export default definePlugin({ features: [{ id: String(res.status), label: "x" }] })
