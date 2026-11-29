import { defineServer } from "@rookery/sdk"

export default defineServer(() => {
  setTimeout(() => process.exit(7), 10)
})
