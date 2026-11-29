package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.provisioner@1: an engine adapter that makes machines. A node
// publishes one facet per provisioner type it offers,
// host.<id>.prov.<plugin>.<type>, such as host.<id>.prov.incus.vm. Rookery
// is its caller: it calls it inside its own jobs and keeps the records.
//
// A kind of thing it makes is a method the facet adds, create<Kind>: today
// createMachine. Its input is a struct of the facet's own with the fields
// token (UUID), name (String) and labels (Labels), and arguments: a struct
// of the facet's own whose fields are what making one takes, with
// rookery.ui.* annotations (label, help, default, choices). Callers read
// that struct from the facet's definition to draw a form or read K=V
// words. createMachine answers Stream(ProvisionEvent) and is idempotent
// by its token. What the facet can do beyond that is what its methods
// are; there is no list of capabilities.
//
// The engine is the node's own: a provisioner has no settings or secrets.
func provisionerDef(b *Builder) {
	provisioningLib(b)
	about := b.Struct(128, "About", "What a provisioner is.",
		F("label", String, "Its name for people."),
		O("description", String, "What it makes."),
		O("version", String, "Its version."))
	target := b.Struct(129, "Target", "One machine the provisioner made.",
		F("id", String, "The engine's id of it, as createMachine answered."))
	provisioned := b.Struct(130, "Provisioned", "Where a machine stands after some work.",
		F("id", String, "The engine's id of it."),
		F("state", machineState, "What it is doing."),
		O("address", String, "Where it is reached."),
		O("endpoints", List(Endpoint), "Its endpoints. Absent: unchanged. Present: replaces the list."))
	provEvent := b.Union(131, "ProvisionEvent", "One event of some work of a provisioner.",
		V("log", LogItem, "A line of its output."),
		V("progress", Progress, "How far it is."),
		V("done", provisioned, "It ended. Always the last event."))
	powerState := b.Enum(132, "PowerState", "Whether a machine should run.",
		E(128, "running", "Start it."),
		E(129, "stopped", "Stop it."))
	powerReq := b.Struct(133, "PowerRequest", "Starting or stopping a machine.",
		F("target", target, "The machine."),
		F("state", powerState, "What it should be."))
	status := b.Struct(134, "MachineStatus", "What a machine is doing, as the engine says.",
		F("id", String, "The engine's id of it."),
		F("state", machineState, "What it is doing. gone when the engine no longer has it."),
		O("address", String, "Where it is reached."),
		O("endpoints", List(Endpoint), "Its endpoints. Absent: unchanged."),
		F("details", List(provDetail), "What else the engine says of it."))
	listReq := b.Struct(135, "ListRequest", "Which machines to list.",
		F("labels", Labels, "Only those with all these labels."))
	listed := b.Struct(136, "Listed", "A machine the engine holds.",
		F("id", String, "The engine's id of it."),
		F("name", String, "Its name."),
		F("state", machineState, "What it is doing."),
		F("labels", Labels, "Its labels."))
	logsReq := b.Struct(137, "LogsRequest", "A machine's log.",
		F("target", target, "The machine."),
		F("tail", Uint, "Start with this many of the last lines."),
		F("follow", Bool, "Go on with what comes after them, until the caller ends the call."))
	execReq := b.Struct(138, "ExecRequest", "A command to run in a machine.",
		F("target", target, "The machine."),
		F("command", List(String), "The program and its arguments, never one line for a shell."),
		O("stdin", Bytes, "Its standard input."))
	execEvent := b.Union(139, "ExecEvent", "Output of a command, as it comes.",
		V("stdout", Bytes, "Bytes of its standard output."),
		V("stderr", Bytes, "Bytes of its standard error."),
		V("exit", Int, "Its exit status. Always the last event."))
	bootstrapReq := b.Struct(140, "BootstrapRequest", "First contact with a new machine through its engine, with no SSH.",
		F("target", target, "The machine."),
		O("binary", ByteStream(), "The rookery binary to push into it. Absent: the node pushes its own."),
		F("sha256", Bytes, "The binary's SHA-256, which the machine checks."),
		F("invite", String, "A host invite for this machine. A secret."),
		F("join", List(String), "Further arguments for rookery host join."))

	b.Service(0, "Provisioner", "Makes and looks after machines on the node's engine.").
		Method(0, "describe", Unit, about, "What the provisioner is.", idem).
		Method(1, "check", Unit, provHealth, "Whether the engine answers and can make machines.", idem).
		Method(2, "destroy", target, Stream(provEvent), "Destroys a machine. One that is gone already is a success.", idem, errs(precondition)).
		Method(3, "setPower", powerReq, Stream(provEvent), "Starts or stops a machine.", idem, errs(notFound, precondition)).
		Method(4, "status", target, status, "What a machine is doing now, with its address and endpoints.", idem).
		Method(5, "list", listReq, List(listed), "Every machine the engine holds with these labels.", idem).
		Method(6, "logs", logsReq, Stream(LogItem), "A machine's console or log: its last lines, then what follows.", errs(notFound, precondition)).
		Method(7, "exec", execReq, Stream(execEvent), "Runs a command in a machine and streams its output.", errs(notFound, precondition)).
		Method(8, "bootstrap", bootstrapReq, Stream(provEvent), "Pushes the rookery binary into a new machine through the engine and runs rookery host join.", errs(notFound, precondition, dataLoss))
}
