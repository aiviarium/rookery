// make sparrow-update: packs Sparrow's JavaScript packages from a checkout into vendor/sparrow, which the SDK and the
// extension host install from. Rookery builds against those tarballs only, so a Sparrow
// checkout that is on another branch or halfway through a change can't break it; this script is the one place
// that reads one.
//
//   bun tools/sparrow-update.ts            from $SPARROW_DIR, else ../sparrow
//
// Then commit vendor/sparrow (SOURCE names the Sparrow commit) and bun.lock.
import { existsSync, rmSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const repo = resolve(dirname(fileURLToPath(import.meta.url)), "..")
const sparrow = resolve(process.env.SPARROW_DIR || join(repo, "..", "sparrow"))
if (!existsSync(join(sparrow, "tools", "pack-js.mjs"))) {
  throw new Error(`No Sparrow checkout with tools/pack-js.mjs at ${sparrow}; set SPARROW_DIR`)
}

async function run(cmd: string[], cwd: string) {
  const p = Bun.spawn(cmd, { cwd, stdout: "inherit", stderr: "inherit" })
  if ((await p.exited) !== 0) throw new Error(`${cmd.join(" ")} failed in ${cwd}`)
}

if (!existsSync(join(sparrow, "node_modules"))) await run(["npm", "ci"], sparrow)
await run(["node", "tools/pack-js.mjs", join(repo, "vendor", "sparrow")], sparrow)
// The SDK and the host use the protocol package only.
rmSync(join(repo, "vendor", "sparrow", "aiviarium-sparrow-client-0.1.0.tgz"), { force: true })
// The tarballs keep their names across Sparrow commits, so the lockfile has to be told to read them again.
await run(["bun", "install", "--force"], repo)
console.log(`\n${await Bun.file(join(repo, "vendor", "sparrow", "SOURCE")).text()}`)
