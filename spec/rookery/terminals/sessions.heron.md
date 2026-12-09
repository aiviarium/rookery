# Sessions {#sessions}

<term id="session">
A terminal or a process the host daemon runs on a host, as the [agent account](#hosts.hosts.agent_account) or, with
`manage`, as another account, with its output kept for reading and attaching.
</term>

<term id="attach">
Joining a [session](#terminals.sessions.session): its output as a live byte stream, first
a paint of the current screen, then everything it writes, and the caller's input and
control frames, resize, focus and the emulator's replies, in the other direction.
</term>

<term id="observer">
An attached caller that reads a session's output and sends no input or control frames.
</term>

<term id="terminal_holder" aliases={["terminal holder"]}>
A per-account process independent of the host daemon that owns pseudo-terminals, their running
programs and their emulators, keeping its binary version until it holds no terminals.
</term>

<rule id="host_emulates" refs="system.host_daemon">
<must>keep each terminal's screen in a terminal emulator of its own on the host, supporting the alternate screen, mouse reporting, bracketed paste, truecolor, the kitty keyboard protocol, OSC 8 links, OSC 52 clipboard, title and working directory, and Unicode widths</must>
</rule>

<rule id="first_paint" refs="system.host_daemon">
<when>a caller attaches</when>
<must>send first a paint that reproduces the terminal's current screen, modes, scrollback and cursor, or raw output from a requested byte offset, then its output unchanged as it comes</must>
<then>a full-screen TUI shows correctly to a caller who attaches in the middle of it</then>
</rule>

<rule id="many_viewers" refs="system.host_daemon">
<must>let several callers attach to one session at once, each with its own flow control, so a slow viewer neither loses output nor slows the others, and reset and repaint the screen for a viewer that falls more than 1 MiB behind</must>
</rule>

<rule id="session_access" refs="system.host_daemon">
<must>share every session of the [agent account](#hosts.hosts.agent_account) with everyone who holds `use` on the host, restrict sessions of other accounts to their opener and callers with `manage` who adopt them, and let any caller who may use a session attach interactively or as an [observer](#terminals.sessions.observer)</must>
</rule>

<rule id="size_owner" refs="system.host_daemon">
<must>size a terminal by the interactive attached callers that send resizes, ignoring resizes from observers, and announce size changes to session watchers</must>
</rule>

<rule id="replies_tagged" refs="system.host_daemon">
<must>carry an attached viewer's emulator replies on the control stream apart from typed input so they do not count as typing, let interactive viewers answer the program's terminal queries while any is attached, and answer queries from the host's own emulator when none is attached, except OSC 7501 queries, which the holder always answers</must>
</rule>

<rule id="terminals_survive" refs="system.host_daemon">
<must>keep every terminal, its program, its screen and its output running in its account's [terminal holder](#terminals.sessions.terminal_holder) through a restart or an update of the host daemon, reconnect to it when the daemon is back, and end piped process sessions when the host daemon stops</must>
<then>long-running shells and coding agents survive updates of the host daemon</then>
</rule>

<rule id="output_kept" refs="system.host_daemon">
<must>keep a bounded scrollback of each session's output (2 MiB for a terminal, 16 MiB for a process) that callers can read by byte offset or last lines, and keep a terminal's screen readable as text</must>
</rule>

<rule id="write_without_attach" refs="system.host_daemon">
<must>let a caller write into a session, resize a terminal, signal its foreground process group, label it, toggle keeping a shell on exit and close it without attaching</must>
</rule>

<rule id="programmatic_terminals" refs="system.host_daemon">
<must>let callers start lasting terminals directly or from host templates, send text once a typing person pauses (refusing while the terminal's [program status](#terminals.status.program_status) is blocked unless forced), press named keys encoded for the terminal's keyboard modes, wait for quiet, text or exit, interrupt with a single stop key, Esc for a program that reports its status and Ctrl+C otherwise unless the caller names one, without escalating, place temporary files beside a terminal that are removed with it, and read the terminal's program status</must>
</rule>

<rule id="close_and_kill_session" refs="system.host_daemon">
<when>a session is closed or killed</when>
<must>end a terminal with `SIGHUP`, `SIGTERM` then `SIGKILL` (or kill a process after 5 seconds), forgetting the session and its output on close while keeping the finished terminal, its screen and its output on kill until closed</must>
</rule>

<rule id="session_events" refs="system.host_daemon">
<must>stream the sessions a caller may use as an initial snapshot followed by every change, including start, status, title, labels, size, keep, exit and removal, until the caller ends the call</must>
</rule>
