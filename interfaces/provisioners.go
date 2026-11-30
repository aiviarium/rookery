package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.provisioners@1: the provisioner facets at the hub, those that
// implement rookery.provisioner@1. It keeps nothing: a nest offers a
// provisioner once a feature that offers it is applied, and using one needs
// use on its facet, which a grant on the nest gives.
func provisionersDef(b *Builder) {
	provisioningLib(b)
	info := b.Struct(128, "ProvisionerInfo", "A provisioner at the hub.",
		F("facet", String, "Its facet, host.<id>.prov.<plugin>.<type>."),
		F("type", String, "Its type, plugin/type, such as incus/vm."),
		O("node", HostId, "The host whose node offers it."),
		F("label", String, "Its name for people, as it describes itself."),
		O("description", String, "What it makes."),
		F("machines", Uint, "How many machines Rookery holds that it made."),
		F("level", LevelT, "The caller's level on it."))
	b.Service(0, "Provisioners", "The provisioners at the hub.").
		Method(0, "list", Unit, List(info), "The provisioner facets at the hub the caller may view.", idem).
		Method(1, "check", String, provHealth, "Asks a provisioner, by facet, whether its engine can be used now.", idem, errs(notFound))
}

// rookery.machines@1: the machines provisioners made. Rookery keeps the
// records, each with the provisioner facet that holds it, and runs the
// work as jobs; the provisioner does it.
func machinesDef(b *Builder) {
	provisioningLib(b)
	hostTypesLib(b)
	machine := b.Struct(128, "Machine", "A machine a provisioner made.",
		F("id", MachineId, "Its id."),
		F("name", String, "Its name."),
		F("provisioner", String, "The provisioner facet that holds it."),
		O("host", HostId, "The host it is the machine of."),
		O("externalId", String, "The engine's id of it."),
		F("state", machineState, "What it was doing when last checked."),
		O("address", String, "Where it is reached."),
		F("endpoints", List(Endpoint), "Its endpoints, which connect dials."),
		F("arguments", ValueMap, "The values of its provisioner's createMachine arguments, by field name."),
		F("createdAt", Time, "When it was made."),
		O("checkedAt", Time, "When its state was last asked."),
		O("problem", Failure, "What went wrong last, until it is fixed."),
		F("level", LevelT, "The caller's level on it."))
	query := b.Struct(129, "MachineQuery", "Which machines.",
		O("provisioner", String, "Only this provisioner facet's."),
		O("host", HostId, "Only this host's machine."),
		pageLimit, pageAfter)
	page := b.Struct(130, "MachinePage", "A page of machines, by name.",
		F("machines", List(machine), "The machines the caller may view."),
		pageNext)
	featureUse := b.Struct(140, "FeatureUse", "A plugin feature for a new host's profile, as rookery.profiles has it.",
		F("feature", String, "The feature, as plugin/feature."),
		F("config", ValueMap, "Its config: a value of the feature's Config, by field name. A field left out takes its rookery.ui.default."))
	newHost := b.Struct(131, "NewHost", "The host a new machine becomes.",
		F("name", String, "Its name."),
		F("type", hostType, "Its type."),
		F("features", List(String), "Plugin features for its profile, as plugin/feature, with their default config."),
		F("labels", Labels, "Its labels."),
		O("featureUses", List(featureUse), "Plugin features with their config, applied after features, in this order."))
	create := b.Struct(132, "CreateMachine", "A machine to make.",
		F("name", String, "Its name."),
		F("provisioner", String, "The provisioner facet."),
		F("arguments", ValueMap, "Values of the fields of its createMachine arguments struct, by name; the hub converts each to the field's type."),
		O("host", newHost, "The host it becomes, which joins and is applied when it runs."))
	created := b.Struct(133, "Created", "A machine being made.",
		F("machine", MachineId, "Its id."),
		O("host", HostId, "The host it becomes."),
		F("job", JobRef, "The job that makes it."))
	powerState := b.Enum(134, "PowerState", "Whether a machine should run.",
		E(128, "running", "Start it."),
		E(129, "stopped", "Stop it."))
	setPower := b.Struct(135, "SetPower", "Starting or stopping a machine.",
		F("id", MachineId, "The machine."),
		F("state", powerState, "What it should be."))
	logs := b.Struct(136, "LogsRequest", "A machine's log.",
		F("id", MachineId, "The machine."),
		F("tail", Uint, "Start with this many of the last lines."),
		F("follow", Bool, "Go on with what follows."))
	connect := b.Struct(137, "ConnectRequest", "A connection to a machine's endpoint.",
		F("id", MachineId, "The machine."),
		F("endpoint", String, "The endpoint's name, or its port."),
		F("data", ByteStream(), "What the caller sends, until it ends the call."))
	execReq := b.Struct(138, "ExecRequest", "A command to run in a machine, through its engine.",
		F("id", MachineId, "The machine."),
		F("command", List(String), "The program and its arguments."))
	execResult := b.Struct(139, "ExecResult", "How a command ended.",
		F("exit", Int, "Its exit status."),
		F("stdout", Bytes, "Its standard output, at most 1 MiB."),
		F("stderr", Bytes, "Its standard error, at most 1 MiB."))
	b.Service(0, "Machines", "What provisioners made.").
		Method(0, "list", query, page, "The machines the caller may view.", idem).
		Method(1, "get", MachineId, machine, "One machine.", idem, errs(notFound)).
		Method(2, "create", create, created, "Makes a machine with a provisioner, as a job. Needs use on the provisioner's facet.", errs(invalid, notFound, exists, denied, unavailable)).
		Method(3, "destroy", MachineId, JobRef, "Destroys a machine and forgets it, with its host, as a job. Needs manage on it.", errs(notFound, denied)).
		Method(4, "setPower", setPower, JobRef, "Starts or stops a machine, as a job. Needs use on it.", errs(notFound, precondition, denied)).
		Method(5, "refresh", MachineId, machine, "Asks the provisioner now what the machine is doing, and stores it.", errs(notFound)).
		Method(6, "exec", execReq, execResult, "Runs a command in a machine as root through its engine, for at most two minutes. Needs manage on it.", errs(notFound, invalid, precondition, denied)).
		Method(7, "logs", logs, Stream(LogItem), "A machine's console or log: its last lines, then what follows.", errs(notFound, precondition)).
		Method(8, "connect", connect, ByteStream(), "A byte stream to one of a machine's endpoints, dialed from its nest. Needs use on it.", errs(notFound, denied, unavailable))
}
