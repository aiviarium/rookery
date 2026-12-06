# Workstation

This plugin comes with Rookery and sets up what people and an agent work
with on a workstation.

| Feature | What it installs |
| --- | --- |
| `workstation/desktop` | One XFCE session on display :1 as the agent, in TigerVNC with noVNC beside it, which the console's Remote desktop tab draws through the hub, and a guide for agents |
| `workstation/remote-desktop` | xrdp on 127.0.0.1:3389 with an XFCE session per login as the agent, which `rookery desktop HOST` opens in a native RDP client through the hub |
| `workstation/toolchains` | Node.js and the toolchains of the chosen categories, through mise and Ubuntu's packages, and Chrome |
| `workstation/applications` | LibreOffice, GIMP, Firefox, the command line programs the agent works with and Python tools for documents |

`workstation/desktop` declares its VNC (5901) and noVNC (6080) ports and
`workstation/remote-desktop` its RDP port (3389): people with use on the
host reach them with `rookery forward HOST PORT`, through the hub, and
nothing else on the host listens for them beyond the loopback.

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

Each feature's config is in its `plugin.ts`, with a label and a default for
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
