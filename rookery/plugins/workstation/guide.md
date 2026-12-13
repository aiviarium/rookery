# Workstation

This plugin comes with Rookery and sets up what people and an agent work
with on a workstation.

| Feature | What it installs |
| --- | --- |
| `workstation/desktop` | One XFCE session on display :1 as the agent, in TigerVNC with noVNC beside it, which the console's Remote desktop tab draws through the hub, and a guide for agents |
| `workstation/remote-desktop` | xrdp on 127.0.0.1:3389 with an XFCE session per login as the agent, which `rookery desktop HOST` opens in a native RDP client through the hub |
| `workstation/ide` | Theia on 127.0.0.1:3100 with terminals, extensions and language servers on the workstation |
| `workstation/toolchains` | Node.js and the toolchains of the chosen categories, through mise and Ubuntu's packages, and Chrome |
| `workstation/applications` | LibreOffice, GIMP, Firefox, the command line programs the agent works with and Python tools for documents |

Use `rookery forward HOST PORT` to reach a service through the hub. Each
listens on loopback. The port names are `vnc`, `novnc`, `rdp` and `ide`.

## Theia IDE

Add `workstation/ide` to the profile and apply it. The first apply builds
the IDE from the Sparrow revision in `files/sparrow.rev`. The plugin pins
that revision so each workstation builds the same IDE.

Open the address printed by `rookery forward HOST ide`. In the host's
Files view, open `.config/rookery/ide-token` in the agent's home and copy
the token into the sign-in form. The IDE opens `~/workspace` by default.
Set `workspace` to another folder under the agent's home to change it.

## Heavy commands

Builds and test suites that size themselves for the whole machine, started by
several agents at once, starve each other. Run them through the host's queue
and they take turns:

    box run --tier heavy --timeout 30m -- cargo build

`--tier` is `heavy` for builds and test suites, or `medium` for lighter work;
the host says how many of each run at once. `--timeout` is required: a command
that runs past it is stopped, so one stuck command never holds up the rest, and
the host cuts it to its longest. `box` says on stderr what it waits for and
since when. `--wait 5m` gives up after waiting that long, and `--no-wait` at
once. `box queue` shows what runs and what waits.

| Exit status | Meaning |
| --- | --- |
| the command's own | it ran and ended |
| 75 | no place before `--wait` ran out, or at once with `--no-wait`: try again later |
| 124 | the command ran past its timeout and was stopped |

A queued command that starts another one through `box run` runs it inside its
own place, without waiting for itself. Tools with daemons (a Gradle daemon, an
open Unity Editor) do their work outside the queue: queue the command that
starts them, not what they keep doing. The queue orders work and limits nothing
a command uses.

Each feature's config is in its `plugin.spar`, with a label and a default for
every field; `rookery plugin check` prints them.

## Memory limits

The role's `agentMemoryHigh` and `agentMemoryMax` settings (85% and 92% of the
host's memory by default) limit everything the agent runs together, through a
drop-in of its `user-UID.slice`. When memory runs out, the kernel ends
processes in that slice first; rookeryd and SSH keep `OOMScoreAdjust=-900`
and the host stays reachable. `systemctl status user-UID.slice` and
`journalctl -k | grep -i oom` say why a process was ended. The `zram` setting
adds compressed swap to a host that has none.

## Desktop tools

`box desktop TOOL [ARGS...]` and `box mcp` (an MCP server on stdio, for an
agent that speaks MCP) steer the shared desktop behind one lock, so two
agents never click at once. `--json-args JSON` gives a tool its arguments as
JSON, and `--out FILE` says where a screenshot goes. `box desktop pause` makes
the tools that act on the desktop refuse until `box desktop resume`, for a
person to take over.

| Tool | What it does |
| --- | --- |
| `screenshot` | The screen as a PNG: `--window ID` or `--region X,Y,W,H` for a part, `--grid N` for a labelled grid every N screen pixels, `--scale WIDTH` to shrink it |
| `click X Y [BUTTON]`, `double_click`, `move`, `drag X1 Y1 X2 Y2`, `mouse_down`, `mouse_up` | The pointer |
| `type TEXT`, `key CHORD` (such as `ctrl+shift+t`), `hold_key KEY`, `release_key KEY`, `scroll up\|down [STEPS]` | The keyboard and the wheel |
| `clipboard` | The clipboard's text |
| `windows`, `focus ID` | The windows, as `id`, `desktop`, `pid`, `x`, `y`, `w`, `h` and `title`, and focusing one |
| `wait_change [TIMEOUT_MS] [REGION]` | Waits until the screen, or a region, changes |
| `tree [WINDOW]`, `click_element PATH` | The accessibility tree as JSON, and acting on one of its elements by `path`: its first action, or a click at the centre of its bounds |

A screenshot answers `path`, `width`, `height` and `scale`: the screen pixels
per image pixel, so a point in a scaled image is its coordinates times
`scale`. The labels of a grid are screen coordinates, so a point on the grid
needs no multiplying. Without a window or region, the image is the whole
screen.

`tree` needs applications started after the session turned accessibility on: the session switches the AT-SPI bus on, and apps started after the session read it, Chrome and Electron included. Restart a program that was already open.

## Sound and recording

The session's programs play into a null sink named `rookery`, described as
`Rookery`, which is its default sink. The sink's monitor, `rookery.monitor`,
has the same sound. A recording reads the monitor, so nobody needs to listen.

`box desktop` and `box mcp` record the session and read what they make:

| Tool | What it does |
| --- | --- |
| `record_audio [SECONDS] [OUT]` | The sound as a WAV, for 1 to 600 seconds, 10 by default |
| `record_screen [--seconds N] [--fps N] [--audio] [--region X,Y,W,H] [--out FILE]` | The display as an MP4. It runs for 1 to 600 seconds, 10 by default, at 1 to 60 frames a second, 15 by default. With the sound when `--audio` |
| `record_audio start`, `record_audio stop`, `record_screen start`, `record_screen stop` | One recording of each kind that runs until stopped |
| `video_info PATH` | A video's duration in seconds, width, height, frames a second, video and audio codecs, and bytes |
| `video_frames PATH [--every S] [--at T,T,...] [--max N] [--scale WIDTH]` | PNG frames. One every S seconds (1 by default), or at the seconds `--at` names. At most 20, scaled to WIDTH pixels wide (1280 by default) |

Only one recording of each kind runs at a time, named by a pid file in the
runtime directory: `rookery-recording.pid` for the screen and
`rookery-audio.pid` for the sound. A recording takes no lock, so clicking,
typing and screenshots go on while one runs. Its file goes to `--out`, else to a
timestamped name in `$XDG_RUNTIME_DIR/box/`. A recording reports its `path`,
`seconds` and `bytes`, and a screen recording its `width` and `height` too.
`video_frames` reports the frame paths, and `box mcp` returns their images.

The recording tools read PipeWire's PulseAudio bridge, which the feature
starts as the agent's `pipewire.socket`, `pipewire-pulse.socket` and
`wireplumber.service` user units. Without the bridge, `record_audio` and
`record_screen` fail with ffmpeg's message.

## Sign-ins

Programs on the host open browser pages through `box open`: `xdg-open`,
`$BROWSER` (`BROWSER="box open"` in the desktop's environment) and the desktop
portal's `OpenURI` all reach it, because `rookery-open.desktop` is the agent's
handler for `http` and `https` and the portal opens a URL through the default
handler. rookeryd matches the URL against the host's rules and either opens it
on the shared desktop or sends it to the user. By default OAuth and device-code
pages, the providers' sign-in pages and URLs with a `redirect_uri`,
`redirect_url` or `callback` query parameter go to the user; everything else
opens on the desktop.

A sent URL waits in `Urls.pending` of `rookery.host` and arrives on
`Urls.watch`, with the program and process that asked for it, so a client can
open it on the user's own machine. When the URL's query redirects to
`http://localhost:N` or `http://127.0.0.1:N`, the request carries
`callback_port: N`: open a tunnel to that port with `Network.connect` and the
sign-in finishes there. `Urls.dismiss` forgets a request. rookeryd keeps the
last 50 and forgets one after an hour.

An agent can hand a sign-in to the user on purpose with `box open --user URL`,
whatever the rules say.

The role's `openRules` setting overrides the defaults: a list of `{match, to}`
where `match` is a regular expression and `to` is `desktop` or `user`, and the
first match wins. The role writes it to `/etc/rookery/open-rules.json`, which
rookeryd rereads when it changes. A rule that sends a URL to the desktop wins
over the default sign-in list.

Programs that start Chrome directly, rather than through `xdg-open`, `$BROWSER`
or the portal, never reach the handler: their pages stay on the shared desktop.

## Window policy

`box desktop watch-windows` runs in the desktop session and acts on the
windows that open. Its rules are tried in order, and the first match is the
one taken:

1. `/etc/rookery/window-rules.d/*.json`, sorted by name, which plugins install.
2. The profile's `windowRules` setting, written to `/etc/rookery/window-rules.json`.
3. The built-in defaults.

The defaults dismiss crash reporters and update notices, and leave every other
window alone. They never accept: accepting a prompt weakens it, so only a rule
someone writes accepts.

A rule matches on `class`, `title` or `program`, each a regular expression,
and acts with `dismiss`, `close`, `accept` or `leave`:

```json
[
  {"class": "(?i)^apport", "action": "dismiss", "name": "crash-reporter"},
  {"title": "(?i)^Unlock the keyring$", "action": "accept", "keys": "Return", "name": "keyring"}
]
```

All of a rule's matchers must match. A class regex matches either part of
WM_CLASS. `program` is the program the kernel names for the window's process.
The role's `windowRules` setting takes the same list, and a plugin adds a file
of its own to the folder. Rules reload when a file changes. An apply then
takes effect without restarting the session.

`dismiss` presses Escape in the window and closes it when it is still there a
second later. `close` closes it. `accept` activates it and presses `keys`,
Return by default; `dismiss` and `accept` hold the desktop lock, as the tools
do, and pause with them. `leave` does nothing.

`box desktop watch-windows` prints each window and what it did with it as a
JSON line. rookeryd keeps the last 20 and logs each one as `a window opened`
with its class, rule and action: `rookery.host` `Desktop.watch_windows` gives
them to a client, and `journalctl -u rookeryd | grep 'a window opened'` shows
them on the host.

## Graphics

`workstation/desktop` renders on the host's GPU when it has one. Without a
GPU, Mesa falls back to llvmpipe and lavapipe by itself. Its config
`software_rendering` forces CPU rendering even when the host has a GPU, and
`render_node` picks a GPU, as a render node such as `/dev/dri/renderD129` or
a PCI address such as `0000:01:00.0`; empty picks the discrete GPU. The agent
is in the `render` and `video` groups whenever the host has `/dev/dri`.

`cat $XDG_RUNTIME_DIR/rookery-gpu` shows the node, PCI address and driver the
desktop chose. `glxinfo -B` and `vulkaninfo --summary` show the renderer in
use. With several GPUs, `DRI_PRIME=pci-0000_01_00_0` runs one program on
another. NVIDIA's proprietary driver works through PRIME offload when it is
installed; Rookery doesn't install it.

## Build caches

With `build_caches` on (the default), `workstation/toolchains` sets up
compiler caches for the toolchains it installs. Rookery writes each config
below only when the agent's account has none. It leaves a file you made as it is. Turn the field off in a
profile to skip all of it.

| Category | What it sets up |
| --- | --- |
| `native` | `sccache` (Ubuntu's package, where it has one) as cargo's `rustc-wrapper`, capped at 20 GiB in `~/.config/sccache/config`, with the cache in `~/.cache/sccache`; `[profile.dev] debug = "line-tables-only"` in `~/.cargo/config.toml`; `ccache` |
| `jvm` | `~/.gradle/gradle.properties` with the build cache, the configuration cache and a 10 minute daemon timeout, so the daemons of agents working in parallel do not linger |

The storage report lists `sccache` and `ccache`, and the cleanup action
empties them.

What stays at the default, because it is already shared or cannot be:

| Tool | Why nothing is set |
| --- | --- |
| Go | One `GOCACHE` and `GOMODCACHE` per account serve every worktree |
| Bun and pnpm | Their global caches are shared by default |
| Maven | `~/.m2` is shared by default |
| .NET | The NuGet cache is shared by default. `dotnet build-server shutdown` frees the memory of its servers |
| C and C++ | Use `cmake -DCMAKE_C_COMPILER_LAUNCHER=ccache -DCMAKE_CXX_COMPILER_LAUNCHER=ccache`, per project, never a global wrapper |
| A shared `target/` | Left out. Cargo's lock on the folder makes builds wait for each other |

### Measured

On `laptop-devbox` (8 threads, 15 GB) on 2026-12-06, the Rust Rookery
workspace at `rust-final`. It has 22 crates. The build was
`cargo build --workspace` with 4 jobs and memory capped at 4 GB. Other
agents used the machine at a load of 3 to 12, so times vary by about a
third.

| Variant | Clean build | Second tree, clean | No change | One crate touched |
| --- | --- | --- | --- | --- |
| Defaults | 155 s | 153 s | 9.5 s | 5.6 s |
| sccache | 166 s | 109 s | 0.7 s | 6.5 s |
| mold | 193 s | 281 s | 0.9 s | 8.6 s |
| sccache and mold and line tables | 274 s | 170 s | 1.3 s | 15 s |
| Full debug info (`debug = 2`) | 248 s | | | |

- **sccache** costs about 7% on a first build and saves about 30% in a
  second worktree of the same code, and its no-change build takes under a
  second. Its cache took 426 MB for this workspace. Kept.
- **mold** gave no gain. The workspace links small programs, and the mold
  runs came out slower, under a heavier load. Dropped. Try it for a project that
  links large binaries: `rustflags = ["-C", "link-arg=-fuse-ld=mold"]`
  with `linker = "clang"` in a `[target]` table.
- **Line tables** (`debug = "line-tables-only"`) gave a `target/` of 3.4 GB
  and a peak memory of 1.1 GB, against 5.4 GB and 2.3 GB with full debug
  info. This workspace sets it already. The rows above include it. Kept
  in the account's config for projects that do not.

| Other tool | Measure |
| --- | --- |
| Go, `go build ./...` of Rookery | 66 s with an empty cache, 14 s in a second worktree sharing it, 68 s with a cache of its own. The cache is 0.5 to 0.7 GB |
| Bun, `bun install` of Crow | 13 s with an empty cache, 0.4 s in a second worktree sharing it, 12 s with a cache of its own. The cache and each `node_modules` are 0.65 GB |

The JVM, .NET and C++ settings come from the tools' documentation: this
host has no project of those kinds to measure.

## Browsers

`workstation/applications` installs Playwright in `/opt/rookery-tools/venv` and
its Chromium as the agent, under `~/.cache/ms-playwright`. Use that browser in
tests, so it is the one the role provisioned.

These numbers come from one host, on 6 December 2026. It is a laptop with an
Intel i5-1135G7 and Iris Xe graphics. Its kernel is 7.0.0-44. Each is the
median of five runs of a 200 KB page with 50 images, measured while the load
average stayed under 6. Page load is `goto` after a new page, and screenshot is
a full-page one, in milliseconds. No VM was available, so there is no VM
column. CPU rendering was forced with flags on this GPU host, not measured on a
machine without a GPU. Playwright was 1.65.0 with Chromium 158.0.8127.18.

| Mode | Flags | Launch | Page load | Screenshot |
| --- | --- | ---: | ---: | ---: |
| Headless, default | none | 42 | 113 | 535 |
| Headless, default | `--disable-gpu` | 30 | 89 | 473 |
| Headless, default | `--use-gl=swiftshader --use-angle=swiftshader` | 28 | 81 | 518 |
| Headless, default | `--enable-gpu-rasterization --ignore-gpu-blocklist` | 29 | 79 | 468 |
| Headless, default | `--use-angle=vulkan` | 28 | 89 | 485 |
| Headless, new | none | 84 | 101 | 499 |
| Headless, new | `--disable-gpu` | 77 | 98 | 480 |
| Headless, new | `--use-gl=swiftshader --use-angle=swiftshader` | 83 | 109 | 498 |
| Headless, new | `--enable-gpu-rasterization --ignore-gpu-blocklist` | 84 | 100 | 509 |
| Headless, new | `--use-angle=vulkan` | 83 | 116 | 497 |
| Headed | none | 160 | 131 | 493 |
| Headed | `--disable-gpu` | 184 | 123 | 517 |
| Headed | `--use-gl=swiftshader --use-angle=swiftshader` | 159 | 155 | 600 |
| Headed | `--enable-gpu-rasterization --ignore-gpu-blocklist` | 172 | 153 | 575 |
| Headed | `--use-angle=vulkan` | 185 | 138 | 1465 |
| Headless, default | `--disable-dev-shm-usage` | 35 | 84 | 550 |
| Headless, default | `chromium_sandbox=False` | 33 | 96 | 500 |

The default headless row is `chromium.launch()`, which runs the headless
shell. The new headless row is `chromium.launch(channel="chromium")`, the full
Chromium in its new headless mode.

Run headless unless a test needs the desktop. The default launch starts in
42 ms against 84 ms for the new headless mode.

On a host with a GPU, don't set any flags. None of them is 15% faster than the
default in both launch and screenshot, and `--use-angle=vulkan` is three times
slower for a headed screenshot.

With rendering on the CPU, use `--disable-gpu`. It keeps the headless
screenshot at 473 ms against 535 ms for the default, and the headed one at
517 ms against 600 ms for `--use-gl=swiftshader --use-angle=swiftshader`.

Reuse one browser for a test file, with a context per test and its pages in
that context. A test file's ten pages took 5.9 s in one browser against 6.3 s
with a browser for each page. A launch costs 30 to 45 ms headless and 160 to
185 ms headed, and more under load.

In a container, check `df -h /dev/shm`. Where it is 64 MB, pass
`--disable-dev-shm-usage`. This host has 7.5 GB and the flag didn't change the
result (550 ms against 535 ms, within the noise).

The AppArmor profile and the setuid sandbox helper the role adds in containers
didn't cost anything measurable: `chromium_sandbox=False` launched in 33 ms
against 42 ms with the sandbox, again within run-to-run noise. Leave the
sandbox on.
