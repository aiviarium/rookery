# Desktop tools for agents {#desktop_tools}

A workstation's shared desktop is steered by agents through `box desktop` and `box mcp`, the same
tools on the command line and as MCP tools, with one lock for the tools that act on the desktop.

<rule id="desktop_lock" refs="system.host_daemon">
<must>hold one lock file in the runtime directory, or in `/tmp/rookery-UID` where that is not writable, for as long as a tool acts on the desktop, so two callers never act on it at once, and end a program it runs after 20 seconds</must>
<rationale>`wait_change` holds the lock for each screenshot only, so it never keeps others out while it waits</rationale>
</rule>

<rule id="desktop_tools" refs="system.host_daemon">
<must>offer the tools `screenshot`, `click`, `double_click`, `drag`, `move`, `mouse_down`, `mouse_up`, `type`, `key`, `hold_key`, `release_key`, `scroll`, `clipboard`, `windows`, `focus`, `wait_change`, `tree`, `click_element`, `record_audio`, `record_screen`, `video_info` and `video_frames`, check each argument against its range and refuse an unknown one, and let a person pause the tools that act on the desktop, which then refuse until it is resumed</must>
<then>`windows` answers each window's `id`, `desktop`, `pid`, `x`, `y`, `w`, `h` and `title`; `wait_change` takes screenshots every 500 ms, whole or of a region, until their SHA-256 differs from the first or its timeout passes, and answers whether it changed and after how many milliseconds</then>
</rule>

<rule id="desktop_screenshot" refs="system.host_daemon">
<must>answer a screenshot as a PNG of the whole screen, of one window, or of one region, drawn with a labelled grid every N screen pixels when asked, and shrunk to a target width when asked, with its width, height and scale</must>
<then>the scale is the screen pixels per image pixel, 1 when the image is not shrunk, so an agent multiplies a point of the image by it; a grid's labels are screen coordinates, whatever the scale</then>
</rule>

<rule id="desktop_tree" refs="system.host_daemon">
<must>answer `tree` as the AT-SPI tree of the session, or of one window, as JSON elements with `role`, `name`, `states`, `bounds`, `actions`, `path` and `children`, at most 12 levels deep and 2000 elements, marked `truncated` when cut, and let `click_element` run the first action of the element at a path, or click the centre of its bounds when it has none</must>
<then>a path is the child indexes from the desktop root, such as `0/3/1`; the session starts with accessibility on, so applications started in it appear</then>
</rule>

<rule id="desktop_mcp" refs="system.command_line">
<must>serve the same tools as an MCP server on standard input and output, as newline-delimited JSON-RPC 2.0 that answers `initialize`, `ping`, `tools/list` and `tools/call` and takes `notifications/initialized`, with a screenshot as an image content block followed by its size and scale as text, and a tool's failure as an error result</must>
</rule>

<rule id="desktop_env" refs="system.command_line">
<must>start `box desktop` and `box mcp` again through `agent-env` once, so the display, its Xauthority and the session bus are set, from any shell of the agent</must>
<rationale>a variable it sets for the second start stops a third</rationale>
</rule>

## Sound and recordings {#desktop_media}

The shared desktop's sound goes to one null sink, `rookery`, and its monitor is what a recording
reads. `box desktop` records the session and its sound, and reads the videos it makes.

<rule id="desktop_sound" refs="system.host_daemon">
<when>the workstation's desktop feature is applied</when>
<must>install PipeWire, its PulseAudio bridge, WirePlumber and PulseAudio's tools, start the agent's `pipewire.socket`, `pipewire-pulse.socket` and `wireplumber.service` as user units, and make a null sink named `rookery`, described as `Rookery`, the default sink when the session starts</must>
<rationale>a null sink keeps the session's sound while nobody listens, and its monitor is what an agent records</rationale>
</rule>

<rule id="desktop_recording" refs="system.command_line">
<must>offer `record_audio` and `record_screen`, each recording for `seconds` from 1 to 600, 10 by default, and each also with `start` and `stop`, which keep one recording of that kind at a time, named by a pid file in the runtime directory, and answer the file's path, seconds and bytes when it ends</must>
<then>`record_audio` records the `rookery` monitor as a WAV; `record_screen` records the display as an MP4 at `fps` frames a second from 1 to 60, 15 by default, of the whole screen or of `region`, with the sound when `audio` is set, and answers its width and height too, while `stop` returns the file a started recording made; a file goes to `out`, else to a timestamped name in the `box` folder of the runtime directory</then>
<rationale>one recording of each kind at a time, so a stop ends the recording it started; a recording takes no lock, so the agent keeps clicking and typing while one runs</rationale>
</rule>

<rule id="desktop_video" refs="system.command_line">
<must>offer `video_info` and `video_frames`: `video_info` answers a file's duration in seconds, width, height, frames a second, video codec, audio codec and bytes; `video_frames` writes a PNG at each named second, or every `every_s` from the start, at most 20 frames, scaled to `scale` pixels wide, and answers their paths, as image content blocks in MCP</must>
<rationale>an agent checks a recording it made without playing it, one frame at a time</rationale>
</rule>
