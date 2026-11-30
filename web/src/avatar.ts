// People's pictures: blobs, drawn from blob: URLs, which Sparrow's shell accepts for sparrow.hub.user (spec/ui.md
// 5.7) and which need no route of their own to the blob. A data: URL would do too, but the shell cuts URLs at 2048
// characters.

import type { Api } from "./api"

/** What a picture may be, as the server checks it. */
export const AVATAR_TYPES = ["image/png", "image/jpeg", "image/webp", "image/gif"]
export const MAX_AVATAR = 1 << 20

const cache = new Map<string, Promise<string | undefined>>()

/** A blob: URL of a picture's blob, or undefined when it can't be read or is not an image it may be. */
export function avatarUrl(api: Api, id: string): Promise<string | undefined> {
  let p = cache.get(id)
  if (!p) {
    p = (async () => {
      const info = await api.blobs.get(id)
      if (!AVATAR_TYPES.includes(info.contentType.toLowerCase()) || info.size > MAX_AVATAR) return undefined
      const data = await api.blobs.read(id)
      return URL.createObjectURL(new Blob([new Uint8Array(data)], { type: info.contentType.toLowerCase() }))
    })().catch(() => {
      cache.delete(id)
      return undefined
    })
    cache.set(id, p)
  }
  return p
}

/** Why a file can't be a picture, or undefined when it can. */
export function avatarProblem(f: { type: string; size: number }): string | undefined {
  if (!AVATAR_TYPES.includes(f.type.toLowerCase())) return "A picture is a PNG, JPEG, WebP or GIF image"
  if (f.size > MAX_AVATAR) return "A picture is at most 1 MiB"
  return undefined
}
