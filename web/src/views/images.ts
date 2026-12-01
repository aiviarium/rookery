// Images for a rich-text field, by address: the hub's console has no way to upload a file yet, so the "/" menu's
// Image asks for the address of one already on the web or the hub.

import type { ImageSource } from "../editor/api"
import type { Ctx } from "./common"

export function imageByAddress(ctx: Ctx): ImageSource {
  return {
    async pick() {
      const src = await ctx.ui.prompt({
        title: "Add an image",
        body: "The address of an image on the web (https://…) or on this hub (/…).",
        field: { key: "src", kind: "text", title: "Address", required: true, placeholder: "https://", mono: true },
        confirm: "Add",
      })
      return typeof src === "string" && src.trim() ? { src: src.trim() } : undefined
    },
  }
}
