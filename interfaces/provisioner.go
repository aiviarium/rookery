package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.provisioner@1: an engine adapter that makes things, such as
// machines or Compose projects. Incus and Docker are the reference
// implementations; an external one is a node ext.<id>. Rookery is its
// caller: it calls it inside its own jobs and keeps the records.
//
// A provisioner facet is stateless towards Rookery. Every call carries the
// settings and secrets of the registered provisioner it is for, so one
// facet serves every provisioner registered of its type, and engines not
// yet known fit by declaring their kinds, arguments and capabilities in
// describe.
//
// Work that takes time streams its progress and ends with its result.
// create is idempotent by its token: calling it again after a lost stream
// gives the same resource, so Rookery can resume after a restart.
func provisionerDef(b *Builder) {
	provisioningLib(b)
	config := b.Struct(128, "Config", "The settings and secrets of the registered provisioner a call is for.",
		F("settings", ValueMap, "The values of its settings, as describe declares them."),
		F("secrets", Map(String, Bytes), "The values of its secrets, by name."))
	target := b.Struct(129, "Target", "One resource the provisioner made.",
		F("config", config, "The registered provisioner."),
		F("kind", String, "Its kind."),
		F("id", String, "The engine's id of it, as create answered."))
	seed := b.Struct(130, "Seed", "A cloud-init seed for a machine.",
		F("userData", String, "The user data."),
		F("metaData", String, "The meta data."))
	createReq := b.Struct(131, "CreateRequest", "A resource to make.",
		F("config", config, "The registered provisioner."),
		F("token", UUID, "Rookery's id of the resource. Calling create again with the same token gives the same resource."),
		F("kind", String, "Its kind, such as machine."),
		F("name", String, "Its name. A machine's is its host's name."),
		F("labels", Labels, "Labels to put on it, which list gives back, such as rookery-resource."),
		F("arguments", ValueMap, "The values of the kind's arguments."),
		O("spec", String, "The specification, for a kind that takes one."),
		F("environment", Map(String, Bytes), "Secret values for the program in it, by variable. Never log them."),
		O("seed", seed, "A cloud-init seed, for a kind with the capability seed."))
	provisioned := b.Struct(132, "Provisioned", "Where a resource stands after some work.",
		F("id", String, "The engine's id of it."),
		F("state", resourceState, "What it is doing."),
		O("address", String, "Where it is reached, such as a machine's address."),
		O("endpoints", List(Endpoint), "Its endpoints. Absent: unchanged. Present: replaces the list."))
	provEvent := b.Union(133, "ProvisionEvent", "One event of some work of a provisioner.",
		V("log", LogItem, "A line of its output."),
		V("progress", Progress, "How far it is."),
		V("done", provisioned, "It ended. Always the last event."))
	changeReq := b.Struct(134, "ChangeRequest", "New arguments or a new specification for a resource.",
		F("target", target, "The resource."),
		F("arguments", ValueMap, "Every argument's value, new and old."),
		F("changed", List(String), "The arguments whose value is new."),
		O("spec", String, "The specification, new or as it was."),
		F("environment", Map(String, Bytes), "Secret values for the program in it."))
	powerState := b.Enum(135, "PowerState", "Whether a resource should run.",
		E(128, "running", "Start it."),
		E(129, "stopped", "Stop it."))
	powerReq := b.Struct(136, "PowerRequest", "Starting or stopping a resource.",
		F("target", target, "The resource."),
		F("state", powerState, "What it should be."))
	status := b.Struct(137, "ResourceStatus", "What a resource is doing, as the engine says.",
		F("id", String, "The engine's id of it."),
		F("state", resourceState, "What it is doing. gone when the engine no longer has it."),
		O("address", String, "Where it is reached."),
		O("endpoints", List(Endpoint), "Its endpoints. Absent: unchanged."),
		F("details", List(provDetail), "What else the engine says of it."))
	listReq := b.Struct(138, "ListRequest", "Which resources to list.",
		F("config", config, "The registered provisioner."),
		F("labels", Labels, "Only those with all these labels."))
	listed := b.Struct(139, "Listed", "A resource the engine holds.",
		F("id", String, "The engine's id of it."),
		F("kind", String, "Its kind."),
		F("name", String, "Its name."),
		F("state", resourceState, "What it is doing."),
		F("labels", Labels, "Its labels."))
	logsReq := b.Struct(140, "LogsRequest", "A resource's log.",
		F("target", target, "The resource."),
		F("tail", Uint, "Start with this many of the last lines."),
		F("follow", Bool, "Go on with what comes after them, until the caller ends the call."))
	execReq := b.Struct(141, "ExecRequest", "A command to run in a resource.",
		F("target", target, "The resource."),
		F("command", List(String), "The program and its arguments, never one line for a shell."),
		O("stdin", Bytes, "Its standard input."))
	execEvent := b.Union(142, "ExecEvent", "Output of a command, as it comes.",
		V("stdout", Bytes, "Bytes of its standard output."),
		V("stderr", Bytes, "Bytes of its standard error."),
		V("exit", Int, "Its exit status. Always the last event."))
	bootstrapReq := b.Struct(143, "BootstrapRequest", "First contact with a new machine through its engine, with no SSH.",
		F("target", target, "The machine."),
		O("binary", ByteStream(), "The rookery binary to push into it. Absent when its image has it."),
		F("sha256", Bytes, "The binary's SHA-256, which the machine checks."),
		F("invite", String, "A host invite for this machine. A secret."),
		F("join", List(String), "Further arguments for rookery host join."))
	actReq := b.Struct(144, "ActRequest", "An action of the provisioner, or of one of its resources.",
		F("config", config, "The registered provisioner."),
		F("action", String, "The action's name."),
		O("target", target, "The resource, for an action of a kind."),
		F("arguments", ValueMap, "Its arguments."))
	actDone := b.Struct(145, "ActDone", "How an action ended.",
		O("message", String, "What it says."),
		F("details", List(provDetail), "Rows to show as they are."),
		O("value", ValueT, "A value for programs."))
	actEvent := b.Union(146, "ActEvent", "One event of an action.",
		V("log", LogItem, "A line of its output."),
		V("progress", Progress, "How far it is."),
		V("done", actDone, "It ended. Always the last event."))
	planReq := b.Struct(147, "PlanRequest", "What making or changing a resource would do.",
		F("config", config, "The registered provisioner."),
		F("kind", String, "Its kind."),
		F("name", String, "Its name."),
		F("arguments", ValueMap, "The values of its arguments."),
		O("spec", String, "The specification."),
		O("id", String, "The engine's id, to plan a change of a resource that exists."))
	collectionsReq := b.Struct(148, "CollectionsRequest", "Which collections to list.",
		F("config", config, "The registered provisioner."),
		O("collection", String, "Only this one."))

	b.Service(0, "Provisioner", "Makes and looks after things on one engine.").
		Method(0, "describe", Unit, provDescription, "What the provisioner is: its settings, secrets, kinds, capabilities and actions.", idem).
		Method(1, "check", config, provHealth, "Whether the engine answers with these settings, and the values its arguments take there.", idem).
		Method(2, "plan", planReq, provPlan, "What making or changing a resource would do, changing nothing.", idem, errs(invalid)).
		Method(3, "create", createReq, Stream(provEvent), "Makes a resource and streams the work until it runs, or fails.", errs(invalid, precondition, exhausted, aborted)).
		Method(4, "destroy", target, Stream(provEvent), "Destroys a resource. One that is gone already is a success.", idem, errs(precondition)).
		Method(5, "change", changeReq, Stream(provEvent), "Applies new arguments or a new specification to a resource in place.", errs(invalid, notFound, precondition)).
		Method(6, "setPower", powerReq, Stream(provEvent), "Starts or stops a resource.", idem, errs(notFound, precondition)).
		Method(7, "status", target, status, "What a resource is doing now, with its address and endpoints.", idem).
		Method(8, "endpoints", target, List(Endpoint), "Where a resource is reached, as the machine that dials sees it.", idem, errs(notFound)).
		Method(9, "list", listReq, List(listed), "Every resource the engine holds with these labels, of every kind.", idem).
		Method(10, "logs", logsReq, Stream(LogItem), "A resource's console or log: its last lines, then what follows.", errs(notFound, precondition)).
		Method(11, "exec", execReq, Stream(execEvent), "Runs a command in a resource and streams its output.", errs(notFound, precondition)).
		Method(12, "bootstrap", bootstrapReq, Stream(provEvent), "Pushes the rookery binary into a new machine through the engine and runs rookery host join.", errs(notFound, precondition, dataLoss)).
		Method(13, "act", actReq, Stream(actEvent), "Runs an action of the provisioner or of a resource's kind.", errs(notFound, invalid, precondition)).
		Method(14, "collections", collectionsReq, List(provItems), "The items of the provisioner's collections, such as its pools.", idem, errs(notFound))
}
