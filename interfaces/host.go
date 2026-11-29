package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.host@1: the facet rookeryd publishes as host.<id> on every
// managed host. Callers reach it through the hub: people and service
// accounts with a grant on the host, and node rookery. Methods at "use" act
// as the host's agent account; methods at "manage" act as root or change
// the host, and Rookery grants that level only to those who manage the
// host. A caller with view on a host sees it through rookery.hosts instead.
//
// Session ownership is rookeryd's: the per-session methods work on the
// sessions the caller opened or adopted, by the principal of the call.
func hostDef(b *Builder) {
	hostTypesLib(b)
	// Host
	termSize := b.Struct(128, "TermSize", "A terminal's size.",
		F("cols", Uint, "Columns."),
		F("rows", Uint, "Rows."))
	osInfo := b.Struct(129, "OsInfo", "The host's system.",
		F("name", String, "The distribution, such as ubuntu."),
		F("version", String, "Its version, such as 26.04."),
		F("arch", String, "The architecture, such as amd64."),
		F("kernel", String, "The kernel release."))
	applied := b.Struct(130, "Applied", "What the last apply left on the host.",
		F("revision", Uint, "The profile revision it applied."),
		F("sha256", Bytes, "The SHA-256 of the bundle."),
		F("at", Time, "When it ended."),
		F("ok", Bool, "Whether it succeeded."))
	fileRoot := b.Struct(131, "FileRoot", "A folder the file methods may reach.",
		F("path", String, "Its absolute path."),
		F("writable", Bool, "Whether files in it can be written."),
		F("checkouts", Bool, "Whether git checkouts go here."))
	b.Struct(132, "HostStatus", "Who the host is and what it runs, read cheaply.",
		F("id", HostId, "The host's id."),
		F("hostname", String, "Its hostname."),
		F("version", String, "The version of rookeryd."),
		F("os", osInfo, "Its system."),
		F("bootedAt", Time, "When it booted."),
		F("type", hostType, "What it was applied as."),
		F("features", List(String), "The plugin features applied, as plugin/feature."),
		O("applied", applied, "The last apply. Absent before the first."),
		F("roots", List(fileRoot), "Where the file methods may go."),
		F("sessions", Uint, "How many sessions are running."))
	memory := b.Struct(133, "Memory", "Memory in bytes.",
		F("total", Uint, "In all."),
		F("used", Uint, "In use."),
		F("available", Uint, "Available to programs."))
	filesystem := b.Struct(134, "Filesystem", "A mounted filesystem, in bytes.",
		F("mount", String, "Where it is mounted."),
		F("fstype", String, "Its type, such as ext4."),
		F("total", Uint, "Its size."),
		F("used", Uint, "Used."),
		F("available", Uint, "Available."))
	netIf := b.Struct(135, "NetInterface", "A network interface.",
		F("name", String, "Its name, such as eth0 or nebula1."),
		F("addresses", List(String), "Its addresses, with prefix length."),
		F("rxBytes", Uint, "Bytes received since boot."),
		F("txBytes", Uint, "Bytes sent since boot."))
	gpu := b.Struct(136, "Gpu", "A GPU.",
		F("name", String, "Its model."),
		F("memoryTotal", Uint, "Its memory in bytes."),
		F("memoryUsed", Uint, "Memory in use."),
		F("utilization", Float, "Its load, from 0 to 1."))
	unitCounts := b.Struct(137, "UnitCounts", "How many systemd units are in each state.",
		F("active", Uint, "Active."),
		F("failed", Uint, "Failed."),
		F("inactive", Uint, "Inactive."))
	stats := b.Struct(138, "Stats", "The host's load, measured now.",
		F("at", Time, "When it was read."),
		F("load", List(Float), "The load averages over 1, 5 and 15 minutes."),
		F("cpus", Uint, "Logical CPUs."),
		F("cpu", Float, "CPU use since the last read, from 0 to 1."),
		F("memory", memory, "Memory."),
		F("swap", memory, "Swap."),
		F("filesystems", List(filesystem), "Mounted filesystems."),
		F("network", List(netIf), "Network interfaces."),
		F("gpus", List(gpu), "GPUs."),
		F("units", unitCounts, "Unit states."),
		F("uptimeMs", Uint, "Milliseconds since boot."))
	powerVerb := b.Enum(139, "PowerVerb", "What to do with the host's power.",
		E(128, "reboot", "Restart it."),
		E(129, "poweroff", "Turn it off."),
		E(130, "suspend", "Suspend it."))
	power := b.Struct(140, "PowerRequest", "A power change.",
		F("verb", powerVerb, "What to do."),
		F("force", Bool, "Do it although sessions run."))
	b.Service(0, "Host", "The host itself.").
		Method(0, "status", Unit, Named(132), "Who the host is, what runs on it and what was applied, without measuring anything.", idem).
		Method(1, "stats", Unit, stats, "Load, CPU, memory, filesystems, network, GPUs and unit states, read now.", idem).
		Method(2, "power", power, Unit, "Reboots the host, powers it off or suspends it. Refused while sessions run, unless forced.", manage, errs(precondition)).
		Method(3, "screenshot", Unit, ByteStream(), "The shared desktop as a PNG, on a workstation.", idem, errs(precondition))

	// Actions
	runAction := b.Struct(141, "RunAction", "An action to run, with its arguments.",
		F("name", String, "The action's name, as Actions.list gives it."),
		F("arguments", ValueMap, "Its arguments."),
		O("terminal", termSize, "A terminal of this size, for an action that needs one."))
	choicesReq := b.Struct(142, "ChoicesRequest", "An argument whose values to offer.",
		F("action", String, "The action."),
		F("argument", String, "The argument."),
		F("arguments", ValueMap, "The values given so far, which the choices may depend on."))

	// Sessions
	sessionId := b.Alias(143, "SessionId", "A session's id on its host.", UUID)
	sessionKind := b.Enum(144, "SessionKind", "What a session runs.",
		E(131, "terminal", "A program on a pseudo-terminal, kept with its screen."),
		E(132, "process", "A program with piped standard input, output and error."))
	sessionState := b.Enum(145, "SessionState", "Whether a session runs.",
		E(133, "running", "It runs."),
		E(134, "exited", "Its program ended. Its output is kept until it is closed."))
	session := b.Struct(146, "Session", "A terminal or a process on the host.",
		F("id", sessionId, "Its id."),
		F("kind", sessionKind, "What it runs."),
		O("title", String, "Its title."),
		F("command", List(String), "The program and its arguments."),
		O("cwd", String, "The folder it started in."),
		F("account", String, "The account it runs as."),
		F("owner", Principal, "Who opened it."),
		F("participants", List(Principal), "Who may use it: its owner and those who adopted it."),
		O("action", String, "The action it runs, for an action's session."),
		F("state", sessionState, "Whether it runs."),
		O("exitCode", Int, "How its program ended, once it has."),
		F("startedAt", Time, "When it started."),
		O("endedAt", Time, "When its program ended."),
		O("size", termSize, "A terminal's size."),
		F("outputBytes", Uint, "How many bytes it has written. An offset for attach and output."))
	openSession := b.Struct(147, "OpenSession", "A session to open.",
		F("kind", sessionKind, "A terminal or a process."),
		F("command", List(String), "The program and its arguments. Empty for the account's login shell."),
		O("cwd", String, "The folder to start in. The account's home by default."),
		F("env", Map(String, String), "Variables to add to its environment."),
		O("title", String, "A title."),
		O("size", termSize, "A terminal's size."),
		O("timeoutMs", Uint, "End it after this long."),
		O("input", Bytes, "Standard input to write first, for a process."))
	openAs := b.Struct(148, "OpenSessionAs", "A session to open as another account.",
		F("account", String, "The account, such as root or the operator."),
		F("session", openSession, "The session."))
	attachReq := b.Struct(149, "AttachRequest", "Joining a session.",
		F("session", sessionId, "The session."),
		O("from", Uint, "Output from this byte offset. Absent: a terminal's current screen, a process's output from its start."),
		F("readOnly", Bool, "Only watch; send no input."),
		F("input", ByteStream(), "What the caller types, until it ends the call. Empty when read-only."))
	attached := b.Struct(150, "Attached", "A session joined.",
		F("session", session, "The session as it is now."),
		F("offset", Uint, "The output offset the stream starts at."),
		F("output", ByteStream(), "What the session writes, until its program ends or the caller leaves."))
	outputStream := b.Enum(151, "OutputStream", "Which output of a process.",
		E(135, "merged", "Standard output and error as they came."),
		E(136, "stdout", "Standard output."),
		E(137, "stderr", "Standard error."))
	outputReq := b.Struct(152, "OutputRequest", "A part of a session's output.",
		F("session", sessionId, "The session."),
		O("stream", outputStream, "For a process. merged by default."),
		O("from", Uint, "From this byte offset."),
		O("limit", Uint, "At most this many bytes."),
		O("tailLines", Uint, "Only the last lines, instead of from."))
	output := b.Struct(153, "Output", "A part of a session's output.",
		F("data", Bytes, "The bytes."),
		F("from", Uint, "The offset of the first byte."),
		F("next", Uint, "The offset after the last byte."),
		F("ended", Bool, "Whether the program ended and nothing more will come."))
	screenReq := b.Struct(154, "ScreenRequest", "A terminal's screen.",
		F("session", sessionId, "The session."),
		F("ansi", Bool, "Keep colours and attributes as escape sequences."),
		O("history", Uint, "Also this many lines of scrollback."))
	screen := b.Struct(155, "Screen", "A terminal as it looks now.",
		F("lines", List(String), "Its lines, top first."),
		F("cursorRow", Uint, "The cursor's row, from 0."),
		F("cursorCol", Uint, "The cursor's column, from 0."),
		F("size", termSize, "Its size."),
		F("offset", Uint, "The output offset it shows."))
	resizeReq := b.Struct(156, "ResizeRequest", "A new terminal size.",
		F("session", sessionId, "The session."),
		F("size", termSize, "Its size."))
	signal := b.Enum(157, "Signal", "A signal to send. Readers refuse values they don't know.",
		E(138, "int", "SIGINT."),
		E(139, "term", "SIGTERM."),
		E(140, "hup", "SIGHUP."),
		E(141, "kill", "SIGKILL."),
		E(142, "quit", "SIGQUIT."),
		E(143, "usr1", "SIGUSR1."),
		E(144, "usr2", "SIGUSR2."))
	signalReq := b.Struct(158, "SignalRequest", "A signal for a session's process group.",
		F("session", sessionId, "The session."),
		F("signal", signal, "The signal."))
	writeReq := b.Struct(159, "WriteRequest", "Input for a session, without attaching.",
		F("session", sessionId, "The session."),
		F("data", Bytes, "What to type or write. It is never recorded."))
	execReq := b.Struct(160, "ExecRequest", "A command to run to its end.",
		F("command", List(String), "The program and its arguments, never one line for a shell."),
		O("cwd", String, "The folder to run in."),
		F("env", Map(String, String), "Variables to add."),
		O("stdin", Bytes, "Its standard input."),
		O("timeoutMs", Uint, "At most this long. 60 seconds by default, an hour at most."))
	execAs := b.Struct(161, "ExecAs", "A command to run as another account.",
		F("account", String, "The account, such as root."),
		F("exec", execReq, "The command."))
	execResult := b.Struct(162, "ExecResult", "How a command ended.",
		F("exitCode", Int, "Its exit status; -1 when a signal ended it."),
		F("stdout", Bytes, "Its standard output, cut to what one message holds."),
		F("stderr", Bytes, "Its standard error, likewise."),
		F("truncated", Bool, "Whether output was cut."),
		F("timedOut", Bool, "Whether its timeout ended it."))

	b.Service(1, "Actions", "The host's own actions, such as status, update or secrets, which run as sessions.").
		Method(10, "list", Unit, List(ActionInfo), "The actions of the host, each with the level it needs and whether it can run now.", idem).
		Method(11, "run", runAction, session, "Runs an action whose level is use, as a session the caller owns.", errs(notFound, invalid, precondition, denied)).
		Method(12, "runPrivileged", runAction, session, "Runs any action, including those whose level is manage.", manage, errs(notFound, invalid, precondition)).
		Method(13, "choices", choicesReq, List(ValueT), "The values to offer for an argument of an action.", idem, errs(notFound))

	b.Service(2, "Sessions", "Terminals and processes. The per-session methods work on sessions the caller opened or adopted.").
		Method(20, "list", Unit, List(session), "The sessions the caller opened or adopted, running and ended.", idem).
		Method(21, "listAll", Unit, List(session), "Every session on the host.", manage, idem).
		Method(22, "open", openSession, session, "Opens a terminal or a process as the agent account.", errs(invalid, precondition, exhausted)).
		Method(23, "openPrivileged", openAs, session, "Opens a terminal or a process as another account, such as root.", manage, errs(invalid, notFound, precondition, exhausted)).
		Method(24, "get", sessionId, session, "One session.", idem, errs(notFound)).
		Method(25, "attach", attachReq, attached, "Joins a session: its output as a byte stream, live, and the caller's input as another.", errs(notFound, precondition)).
		Method(26, "output", outputReq, output, "A part of what a session wrote, by bytes or by its last lines.", idem, errs(notFound, outOfRange)).
		Method(27, "screen", screenReq, screen, "A terminal's screen as text.", idem, errs(notFound, precondition)).
		Method(28, "write", writeReq, Unit, "Types into a terminal or writes to a process's input, without attaching.", errs(notFound, precondition)).
		Method(29, "resize", resizeReq, Unit, "Gives a terminal a new size.", idem, errs(notFound, precondition)).
		Method(30, "signal", signalReq, Unit, "Sends a signal to a session's process group.", errs(notFound, precondition)).
		Method(31, "close", sessionId, Unit, "Ends a session (HUP, then KILL after 5 seconds) and forgets it with its output.", idem).
		Method(32, "adopt", sessionId, session, "Makes the caller a participant of any session, such as another person's or an action's.", manage, errs(notFound)).
		Method(33, "exec", execReq, execResult, "Runs a command to its end as the agent account and answers its output.", errs(invalid, precondition)).
		Method(34, "execPrivileged", execAs, execResult, "Runs a command to its end as another account, such as root.", manage, errs(invalid, notFound, precondition))

	// Files
	fileKind := b.Enum(163, "FileKind", "What a path is.",
		E(145, "file", "A regular file."),
		E(146, "directory", "A folder."),
		E(147, "symlink", "A symbolic link."),
		E(148, "other", "Anything else, such as a socket."))
	fileInfo := b.Struct(164, "FileInfo", "What a path is.",
		F("path", String, "Its absolute path."),
		F("kind", fileKind, "What it is."),
		F("size", Uint, "Its size in bytes."),
		F("mode", Uint, "Its permission bits."),
		F("modifiedAt", Time, "When it last changed."),
		O("target", String, "Where a symbolic link points."))
	listReq := b.Struct(165, "ListRequest", "A folder to list.",
		F("path", String, "Its absolute path, inside a root."),
		pageLimit, pageAfter)
	listing := b.Struct(166, "Listing", "A page of a folder's entries, by name.",
		F("path", String, "The folder."),
		F("entries", List(fileInfo), "Its entries."),
		pageNext)
	readReq := b.Struct(167, "ReadRequest", "A file to read.",
		F("path", String, "Its absolute path, inside a root."),
		O("offset", Uint, "From this byte."),
		O("length", Uint, "At most this many bytes."))
	fileData := b.Struct(168, "FileData", "A file's content.",
		F("info", fileInfo, "The file."),
		F("sha256", Bytes, "The SHA-256 of the whole file, for ifMatch."),
		F("data", ByteStream(), "The bytes asked for."))
	writeFile := b.Struct(169, "WriteFile", "A file to write.",
		F("path", String, "Its absolute path, inside a writable root. Missing folders are made."),
		F("data", ByteStream(), "Its new content."),
		O("ifMatch", Bytes, "Write only while the file's SHA-256 is this. Empty: only if it does not exist."),
		F("overwrite", Bool, "Replace a file that exists. Implied by ifMatch."),
		O("mode", Uint, "Its permission bits. 0644 by default."))
	removeReq := b.Struct(170, "RemoveRequest", "A path to remove.",
		F("path", String, "Its absolute path, inside a writable root, never a root itself."),
		F("recursive", Bool, "Also a folder with what it holds."))
	b.Service(3, "Files", "Files inside the host's roots, as the agent account.").
		Method(40, "stat", String, Opt(fileInfo), "What a path is, or nothing when nothing is there.", idem, errs(denied)).
		Method(41, "list", listReq, listing, "A page of what a folder holds.", idem, errs(notFound, precondition, denied)).
		Method(42, "read", readReq, fileData, "A file's content as a byte stream.", idem, errs(notFound, precondition, denied, outOfRange)).
		Method(43, "write", writeFile, fileInfo, "Writes a file from a byte stream.", errs(aborted, exists, precondition, denied)).
		Method(44, "remove", removeReq, Unit, "Removes a file, or a folder with recursive. Nothing there is no error.", idem, errs(precondition, denied))

	// Units and logs
	sysUnit := b.Struct(171, "SystemUnit", "A systemd unit and its state.",
		F("name", String, "Its name, such as ssh.service."),
		F("description", String, "Its description."),
		F("load", String, "Its load state, such as loaded."),
		F("active", String, "Its active state, such as active or failed."),
		F("sub", String, "Its sub-state, such as running."),
		O("enabled", String, "Its unit file state, such as enabled."))
	unitDetail := b.Struct(172, "UnitDetail", "A unit with all its properties.",
		F("unit", sysUnit, "The unit."),
		F("properties", Map(String, String), "Its properties, as systemctl show gives them."))
	unitVerb := b.Enum(173, "UnitVerb", "What to do to a unit.",
		E(149, "start", "Start it."),
		E(150, "stop", "Stop it."),
		E(151, "restart", "Restart it."),
		E(152, "reload", "Reload its configuration."),
		E(153, "enable", "Start it at boot."),
		E(154, "disable", "Don't start it at boot."))
	unitAction := b.Struct(174, "UnitAction", "An action on a unit.",
		F("unit", String, "The unit."),
		F("verb", unitVerb, "What to do."))
	b.Service(4, "Units", "The host's systemd units that rookeryd is configured to show.").
		Method(50, "list", Unit, List(sysUnit), "The units and their state.", idem).
		Method(51, "get", String, unitDetail, "One unit with its properties.", idem, errs(notFound)).
		Method(52, "act", unitAction, Unit, "Starts, stops, restarts, reloads, enables or disables a unit.", manage, errs(notFound, precondition))

	logQuery := b.Struct(175, "LogQuery", "Which journal entries.",
		O("unit", String, "Only this unit's."),
		O("since", Time, "From this time."),
		O("after", Cursor, "After this entry's cursor, instead of since."),
		O("priority", Uint, "Only entries at this priority or more urgent, from 0 (emerg) to 7 (debug)."),
		O("limit", Uint, "At most this many entries, for read."))
	journalEntry := b.Struct(176, "JournalEntry", "One journal entry.",
		F("cursor", Cursor, "Its position, for after."),
		F("at", Time, "When it was logged."),
		O("unit", String, "Its unit."),
		F("priority", Uint, "Its priority, from 0 to 7."),
		F("message", String, "Its message."),
		O("pid", Uint, "The process that logged it."))
	journalPage := b.Struct(177, "JournalPage", "Journal entries, oldest first.",
		F("entries", List(journalEntry), "The entries."),
		O("next", Cursor, "The cursor to read on from."))
	b.Service(5, "Logs", "The host's journal.").
		Method(55, "read", logQuery, journalPage, "Journal entries, oldest first.", manage, idem, errs(invalid)).
		Method(56, "follow", logQuery, Stream(journalEntry), "Journal entries, then each one as it is logged, until the caller ends the call.", manage, errs(invalid))

	// Processes
	process := b.Struct(178, "Process", "A process on the host.",
		F("pid", Uint, "Its id."),
		F("ppid", Uint, "Its parent's id."),
		F("user", String, "The account it runs as."),
		F("name", String, "Its name."),
		F("command", List(String), "Its command line."),
		F("state", String, "Its state letter, such as R or S."),
		F("cpu", Float, "Its CPU use, from 0 to the number of CPUs."),
		F("memory", Uint, "Its resident memory in bytes."),
		F("startedAt", Time, "When it started."))
	procSignal := b.Struct(179, "ProcessSignal", "A signal for a process.",
		F("pid", Uint, "The process."),
		F("signal", signal, "The signal."))
	b.Service(6, "Processes", "The host's processes.").
		Method(60, "list", Unit, List(process), "The processes, from /proc.", idem).
		Method(61, "signal", procSignal, Unit, "Sends a signal to a process.", manage, errs(notFound))

	// Secrets and registries
	hostSecret := b.Struct(180, "HostSecret", "A secret for the host's features, such as a token a plugin's feature writes to a file.",
		F("name", String, "Its name, as the features know it."),
		F("value", Bytes, "Its value."))
	secretPut := b.Struct(181, "SecretPut", "Secrets to store on the host.",
		F("secrets", List(hostSecret), "The secrets."),
		F("replace", Bool, "Remove every secret not in the list."))
	secretState := b.Struct(182, "SecretState", "A secret the host holds, without its value.",
		F("name", String, "Its name."),
		F("sha256", Bytes, "The SHA-256 of its value, to compare with."),
		F("updatedAt", Time, "When it was stored."))
	registryKind := b.Enum(183, "RegistryKind", "What a registry serves. Readers ignore logins of kinds they don't know.",
		E(155, "docker", "Container images."),
		E(156, "npm", "npm packages."),
		E(157, "pypi", "Python packages."),
		E(158, "maven", "Maven artifacts."))
	registryLogin := b.Struct(184, "RegistryLogin", "A login for a registry, which the host writes where its tools look for it.",
		F("name", String, "The registry's name."),
		F("kind", registryKind, "What it serves."),
		F("url", String, "Its address."),
		O("username", String, "The user name."),
		O("password", Bytes, "The password or token."),
		F("mirror", Bool, "Use it as the mirror of its kind's public registry."))
	registryPut := b.Struct(185, "RegistryPut", "Registry logins to store on the host.",
		F("logins", List(registryLogin), "The logins."),
		F("replace", Bool, "Remove every login not in the list."))
	registryState := b.Struct(186, "RegistryState", "A registry login the host holds, without its password.",
		F("name", String, "The registry's name."),
		F("kind", registryKind, "What it serves."),
		F("url", String, "Its address."),
		O("username", String, "The user name."),
		F("updatedAt", Time, "When it was stored."))
	b.Service(7, "Secrets", "Secrets Rookery sends to the host for its features.").
		Method(65, "put", secretPut, Unit, "Stores secrets, replacing those of the same names.", manage, errs(invalid)).
		Method(66, "list", Unit, List(secretState), "The secrets the host holds, without their values.", manage, idem).
		Method(67, "remove", List(String), Unit, "Removes secrets by name. A name not there is no error.", manage, idem)
	b.Service(8, "Registries", "Registry logins Rookery sends to the host.").
		Method(70, "put", registryPut, Unit, "Stores registry logins and writes them for the host's tools.", manage, errs(invalid)).
		Method(71, "list", Unit, List(registryState), "The registry logins the host holds, without passwords.", manage, idem).
		Method(72, "remove", List(String), Unit, "Removes registry logins by name.", manage, idem)

	// Apply
	applyReq := b.Struct(187, "ApplyRequest", "A provisioning bundle to apply.",
		F("bundle", ByteStream(), "The bundle: the role, the features, the variables and the secrets of one apply, as a tar archive."),
		F("sha256", Bytes, "The bundle's SHA-256. A bundle that does not match is refused."),
		F("revision", Uint, "The profile revision it was built from."),
		F("check", Bool, "Only report what would change."),
		F("tags", List(String), "Only the tasks with these tags. Empty: all."))
	taskStatus := b.Enum(188, "TaskStatus", "How a task of an apply went.",
		E(159, "ok", "It changed nothing."),
		E(160, "changed", "It changed something."),
		E(161, "failed", "It failed."),
		E(162, "skipped", "It did not apply."))
	taskEvent := b.Struct(189, "TaskEvent", "A task of an apply that ended.",
		F("play", String, "The play."),
		F("task", String, "The task."),
		F("status", taskStatus, "How it went."),
		F("durationMs", Uint, "How long it took."))
	applyResult := b.Struct(190, "ApplyResult", "How an apply ended.",
		F("ok", Bool, "Whether it succeeded."),
		F("revision", Uint, "The revision applied."),
		F("changed", Uint, "Tasks that changed something."),
		F("failed", Uint, "Tasks that failed."),
		F("skipped", Uint, "Tasks skipped."),
		O("failure", Failure, "Why it failed."))
	applyEvent := b.Union(191, "ApplyEvent", "One event of an apply.",
		V("log", LogItem, "A line of its output."),
		V("task", taskEvent, "A task ended."),
		V("result", applyResult, "The apply ended. Always the last event."))
	b.Service(9, "Apply", "Applying the host's profile with Ansible, locally.").
		Method(75, "apply", applyReq, Stream(applyEvent), "Unpacks a bundle, runs it with ansible-playbook on the host and streams its output. Cancelling the call stops it.", manage, errs(invalid, dataLoss, precondition))

	// Mesh
	lighthouse := b.Struct(192, "Lighthouse", "A Nebula lighthouse.",
		F("overlay", String, "Its overlay address."),
		F("public", List(String), "Where it is reached from outside, as host:port."))
	pending := b.Struct(193, "PendingConfig", "A mesh configuration that reverts unless it is confirmed.",
		F("revision", Uint, "Its revision."),
		F("revertAt", Time, "When it reverts."))
	meshStatus := b.Struct(194, "MeshStatus", "The host's place on the mesh.",
		F("address", String, "Its overlay address."),
		F("groups", List(String), "The groups its certificate names."),
		F("fingerprint", Bytes, "Its certificate's fingerprint."),
		F("expiresAt", Time, "When its certificate expires. It renews at half-life."),
		F("caFingerprints", List(Bytes), "The CAs it trusts."),
		F("revision", Uint, "The revision of its configuration."),
		O("pending", pending, "A change waiting for confirmation."),
		F("blocklistSize", Uint, "How many certificates it blocks."))
	firewallRule := b.Struct(195, "FirewallRule", "One inbound rule of the host's Nebula firewall.",
		F("port", String, "A port, a range such as 1000-2000, or any."),
		O("protocol", Named(TProtocol), "tcp or udp. Absent: both."),
		F("groups", List(String), "The groups that may reach it. Empty: no one."))
	meshConfig := b.Struct(196, "MeshConfig", "The host's mesh configuration, as Rookery computes it.",
		F("revision", Uint, "Its revision. Each change has a higher one."),
		F("caCertificates", List(Bytes), "The CAs to trust."),
		F("blocklist", List(Bytes), "Fingerprints of revoked certificates."),
		F("lighthouses", List(lighthouse), "The lighthouses."),
		F("firewall", List(firewallRule), "The inbound firewall."),
		F("mtu", Uint, "The TUN device's MTU, at least 1280."),
		F("confirmWithinMs", Uint, "Revert unless Mesh.confirm comes within this. 0: confirmed at once."),
		O("names", Map(String, String), "The mesh's stable names, such as hub.mesh.internal, and their overlay addresses, for /etc/hosts."))
	renewed := b.Struct(197, "Renewed", "A certificate the host just got.",
		F("fingerprint", Bytes, "Its fingerprint."),
		F("expiresAt", Time, "When it expires."))
	b.Service(10, "Mesh", "The host's Nebula: its certificate, its CAs, its blocklist and its firewall.").
		Method(80, "status", Unit, meshStatus, "The host's overlay address, groups, certificate and configuration.", idem).
		Method(81, "configure", meshConfig, Unit, "Applies a mesh configuration, which reverts by itself unless it is confirmed in time.", manage, errs(invalid, aborted)).
		Method(82, "confirm", Uint, Unit, "Confirms a pending configuration, from a new session, so it stays.", manage, idem, errs(notFound)).
		Method(83, "renew", Unit, renewed, "Makes a new key pair now and gets a certificate for it from rookery.mesh.", manage, errs(unavailable))

	// Services, ports and endpoints
	hostService := b.Struct(198, "HostService", "A service a plugin runs on the host, published as a facet of its own.",
		F("plugin", PluginId, "The plugin."),
		F("name", String, "The service's name within the plugin."),
		F("facet", String, "Its facet, host.<id>.svc.<plugin>-<name>."),
		O("description", String, "What it does."),
		F("up", Bool, "Whether the program that answers it is connected."),
		O("since", Time, "Since when it is up or down."))
	b.Service(11, "Services", "The services plugins run on the host.").
		Method(85, "list", Unit, List(hostService), "The services on the host and whether each is up. Call them at their own facets.", idem)

	listener := b.Struct(199, "Listener", "A socket listening on the host.",
		F("address", String, "The address it listens on."),
		F("port", Uint, "Its port."),
		F("protocol", Named(TProtocol), "tcp or udp."),
		O("process", String, "The program that listens."))
	portConnect := b.Struct(200, "PortConnect", "A TCP connection to the host's loopback.",
		F("port", Uint, "A port on 127.0.0.1, from 1 to 65535."),
		F("data", ByteStream(), "What the caller sends, until it ends the call."))
	endpointDial := b.Struct(201, "EndpointDial", "A TCP connection to an address on one of the host's networks.",
		F("address", String, "An IP address or a DNS name on a network of the host's own interfaces."),
		F("port", Uint, "A port, from 1 to 65535."),
		F("data", ByteStream(), "What the caller sends, until it ends the call."))
	b.Service(12, "Network", "Port forwards and endpoint dialing, as byte streams.").
		Method(90, "listeners", Unit, List(listener), "The sockets listening on the host, to forward ports to.", idem).
		Method(91, "connect", portConnect, ByteStream(), "A TCP connection to a port on the host's loopback. The port is dialed before the first byte.", errs(invalid, unavailable)).
		Method(92, "dial", endpointDial, ByteStream(), "A TCP connection to an address on the host's own networks, for Rookery to reach the endpoints of resources.", manage, errs(invalid, denied, unavailable))

	// Channel
	channelMsg := b.Struct(202, "ChannelMessage", "A message on the host's channel, from box or a plugin on the host.",
		F("id", Uint, "Its position on the channel."),
		F("topic", String, "Its topic, such as plugin/what."),
		F("at", Time, "When it was published."),
		F("from", String, "The account or the service that published it."),
		F("payload", ValueT, "What it says."),
		F("keep", Bool, "Whether the host keeps it until it is read."))
	channelQuery := b.Struct(203, "ChannelQuery", "Which messages.",
		O("topic", String, "Only topics that start with this."),
		O("after", Uint, "Messages after this id. Absent: only each topic's last kept message."),
		O("limit", Uint, "At most this many, for read."))
	channelPublish := b.Struct(204, "ChannelPublish", "A message to publish.",
		F("topic", String, "Its topic."),
		F("payload", ValueT, "What it says."),
		F("keep", Bool, "Keep it until it is read."))
	b.Service(13, "Channel", "The host's message channel: what box and plugins on the host tell the world.").
		Method(100, "read", channelQuery, List(channelMsg), "Kept messages after a position.", idem).
		Method(101, "listen", channelQuery, Stream(channelMsg), "Kept messages after a position, then each one as it is published.").
		Method(102, "publish", channelPublish, channelMsg, "Publishes a message on the host's channel.", errs(invalid))
}
