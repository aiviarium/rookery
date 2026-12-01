// What the Files view works out from a listing: icons, permission bits, the order of rows, which files are only shown.

import { expect, describe as group, test } from "bun:test"
import type { FileInfo } from "../src/api"
import { extOf, iconFor, isImage, looksLikeLog, nameOf, perms, sortFiles } from "../src/views/files"

const f = (path: string, kind: FileInfo["kind"] = "file", size = 1, at = 1, mode = 0o644): FileInfo => ({
  path,
  kind,
  size,
  mode,
  modifiedAt: new Date(at * 1000),
})

group("icons", () => {
  test("a folder, a link, a picture, an archive, code and text each have their own", () => {
    expect(iconFor(f("/a/b", "directory"))).toBe("folder")
    expect(iconFor(f("/a/b", "symlink"))).toBe("link")
    expect(iconFor(f("/a/logo.PNG"))).toBe("image")
    expect(iconFor(f("/a/backup.tar.gz"))).toBe("archive")
    expect(iconFor(f("/a/main.go"))).toBe("code")
    expect(iconFor(f("/a/notes.txt"))).toBe("file-text")
    expect(iconFor(f("/a/socket", "other"))).toBe("file")
  })

  test("names and extensions", () => {
    expect(nameOf("/a/b/c.txt")).toBe("c.txt")
    expect(nameOf("/")).toBe("/")
    expect(extOf("archive.tar.gz")).toBe("gz")
    expect(extOf(".profile")).toBe("")
    expect(isImage("/x/y.webp")).toBe(true)
    expect(isImage("/x/y.txt")).toBe(false)
  })
})

group("modes and logs", () => {
  test("permission bits read as ls shows them", () => {
    expect(perms(0o755)).toBe("rwxr-xr-x")
    expect(perms(0o644)).toBe("rw-r--r--")
    expect(perms(0o600)).toBe("rw-------")
  })

  test("logs are shown, not edited", () => {
    expect(looksLikeLog("/srv/app/server.log")).toBe(true)
    expect(looksLikeLog("/var/log/syslog")).toBe(true)
    expect(looksLikeLog("/srv/app/main.go")).toBe(false)
  })
})

group("the order of rows", () => {
  const rows = [
    f("/d/file10.txt", "file", 5, 3),
    f("/d/zeta", "directory"),
    f("/d/file2.txt", "file", 50, 1),
    f("/d/Alpha", "directory"),
    f("/d/b.txt", "file", 20, 2),
  ]
  const names = (r: FileInfo[]) => r.map((x) => nameOf(x.path))

  test("folders come first, and names compare as a person reads them", () => {
    expect(names(sortFiles(rows, { key: "name", dir: "asc" }))).toEqual(["Alpha", "zeta", "b.txt", "file2.txt", "file10.txt"])
  })

  test("a descending sort turns the files around and keeps the folders on top", () => {
    expect(names(sortFiles(rows, { key: "name", dir: "desc" }))).toEqual(["zeta", "Alpha", "file10.txt", "file2.txt", "b.txt"])
  })

  test("by size and by date", () => {
    expect(names(sortFiles(rows, { key: "size", dir: "desc" })).slice(2)).toEqual(["file2.txt", "b.txt", "file10.txt"])
    expect(names(sortFiles(rows, { key: "modifiedAt", dir: "asc" })).slice(2)).toEqual(["file2.txt", "b.txt", "file10.txt"])
  })
})
