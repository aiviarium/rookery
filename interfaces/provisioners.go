package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.provisioners@1: the provisioners registered in Rookery, each a
// name with settings and secrets for one implementation of
// rookery.provisioner@1. Registering and changing them is for
// administrators; using one is checked on provisioner://<id>.
func provisionersDef(b *Builder) {
	provisioningLib(b)
	secretSet := b.Struct(128, "SecretSet", "Whether a provisioner's secret has a value.",
		F("name", String, "The secret."),
		F("set", Bool, "Whether a value is stored."))
	info := b.Struct(129, "ProvisionerInfo", "A registered provisioner.",
		F("id", ProvisionerId, "Its id."),
		F("name", String, "Its name, unique in the installation."),
		F("type", String, "Its engine, such as incus."),
		F("facet", String, "The facet that implements it."),
		O("node", HostId, "The node it is on, when a node offers it."),
		F("settings", ValueMap, "The values of its settings."),
		F("secrets", List(secretSet), "Its secrets, without values."),
		O("health", provHealth, "What its last check said."),
		F("resources", Uint, "How many resources it holds."),
		F("createdAt", Time, "When it was registered."),
		F("level", LevelT, "The caller's level on it."))
	ptype := b.Struct(130, "ProvisionerType", "An implementation of rookery.provisioner@1 that Rookery can reach.",
		F("type", String, "Its engine."),
		F("facet", String, "Its facet."),
		O("node", HostId, "The node that offers it."),
		F("description", provDescription, "What it says of itself."))
	register := b.Struct(131, "Register", "A provisioner to register.",
		F("name", String, "Its name."),
		F("facet", String, "The facet of the implementation, as types gives it."),
		F("settings", ValueMap, "The values of its settings."),
		F("secrets", Map(String, Bytes), "The values of its secrets."))
	update := b.Struct(132, "UpdateProvisioner", "Changes to a provisioner. Absent fields stay.",
		F("id", ProvisionerId, "The provisioner."),
		O("name", String, "A new name."),
		O("settings", ValueMap, "Settings to change; a null value takes one back to its default."),
		O("secrets", Map(String, Opt(Bytes)), "Secrets to change; a null value removes one."),
		O("node", HostId, "Make it the provisioner a node offers, for one registered by hand."))
	check := b.Struct(133, "CheckRequest", "A check of a provisioner.",
		F("id", ProvisionerId, "The provisioner."),
		F("settings", ValueMap, "Settings to try for this once, over the stored ones."))
	act := b.Struct(134, "ActRequest", "An action of a provisioner.",
		F("id", ProvisionerId, "The provisioner."),
		F("action", String, "The action."),
		F("arguments", ValueMap, "Its arguments."))
	collections := b.Struct(135, "CollectionsRequest", "Which collections of a provisioner.",
		F("id", ProvisionerId, "The provisioner."),
		O("collection", String, "Only this one."))
	b.Service(0, "Provisioners", "Registered provisioners.").
		Method(0, "types", Unit, List(ptype), "The implementations Rookery can reach: its own, those nodes offer and external ones.", idem).
		Method(1, "list", Unit, List(info), "The registered provisioners the caller may view.", idem).
		Method(2, "get", ProvisionerId, info, "One registered provisioner.", idem, errs(notFound)).
		Method(3, "register", register, info, "Registers a provisioner under a name of its own.", manage, errs(invalid, exists, notFound)).
		Method(4, "update", update, info, "Renames a provisioner or changes its settings, secrets or node.", manage, errs(notFound, invalid, exists)).
		Method(5, "remove", ProvisionerId, Unit, "Forgets a provisioner that holds no resources.", manage, idem, errs(precondition)).
		Method(6, "check", check, provHealth, "Asks the engine now whether the provisioner can be used.", idem, errs(notFound)).
		Method(7, "actions", ProvisionerId, List(ActionInfo), "The provisioner's actions, each with its level and whether it can run now.", idem, errs(notFound)).
		Method(8, "act", act, ActionResult, "Runs an action of a provisioner: one that changes something as a job.", errs(notFound, invalid, precondition, denied)).
		Method(9, "collections", collections, List(provItems), "The items of a provisioner's collections, such as its pools.", idem, errs(notFound))
}

// rookery.resources@1: what provisioners made, such as machines for hosts
// and Compose projects. Rookery keeps the records and runs the work as
// jobs; the provisioner does it.
func resourcesDef(b *Builder) {
	provisioningLib(b)
	hostTypesLib(b)
	binding := b.Struct(128, "SecretBinding", "A secret a resource is given, as a variable of its program.",
		F("secret", String, "The secret's name in rookery.secrets, namespace rookery."),
		F("variable", String, "The variable it becomes."))
	resource := b.Struct(129, "Resource", "Something a provisioner made.",
		F("id", ResourceId, "Its id."),
		F("name", String, "Its name."),
		F("kind", String, "Its kind, such as machine."),
		F("provisioner", ProvisionerId, "Its provisioner."),
		O("host", HostId, "The host it is the machine of."),
		O("externalId", String, "The engine's id of it."),
		F("state", resourceState, "What it was doing when last checked."),
		O("address", String, "Where it is reached."),
		F("endpoints", List(Endpoint), "Its endpoints, which connect dials."),
		F("arguments", ValueMap, "The values of its arguments."),
		O("spec", String, "Its specification."),
		F("secrets", List(binding), "The secrets it is given."),
		F("createdAt", Time, "When it was made."),
		O("checkedAt", Time, "When its state was last asked."),
		O("problem", Failure, "What went wrong last, until it is fixed."),
		F("level", LevelT, "The caller's level on it."))
	query := b.Struct(130, "ResourceQuery", "Which resources.",
		O("provisioner", ProvisionerId, "Only this provisioner's."),
		O("host", HostId, "Only this host's machine."),
		O("kind", String, "Only this kind."),
		pageLimit, pageAfter)
	page := b.Struct(131, "ResourcePage", "A page of resources, by name.",
		F("resources", List(resource), "The resources the caller may view."),
		pageNext)
	newHost := b.Struct(132, "NewHost", "The host a new machine becomes.",
		F("name", String, "Its name."),
		F("type", hostType, "Its type."),
		F("features", List(String), "Plugin features for its profile."),
		F("labels", Labels, "Its labels."))
	create := b.Struct(133, "CreateResource", "A resource to make.",
		F("name", String, "Its name."),
		F("kind", String, "Its kind."),
		F("provisioner", ProvisionerId, "The provisioner."),
		F("arguments", ValueMap, "The values of the kind's arguments."),
		O("spec", String, "Its specification."),
		F("secrets", List(binding), "Secrets to give it."),
		O("host", newHost, "For a machine: the host it becomes, which joins and is applied when it runs."))
	created := b.Struct(134, "Created", "A resource being made.",
		F("resource", ResourceId, "Its id."),
		O("host", HostId, "The host it becomes."),
		F("job", JobRef, "The job that makes it."))
	change := b.Struct(135, "ChangeResource", "Changes to a resource. Absent fields stay.",
		F("id", ResourceId, "The resource."),
		O("arguments", ValueMap, "Arguments to change."),
		O("spec", String, "A new specification."),
		O("secrets", List(binding), "New secrets, replacing the old."))
	powerState := b.Enum(136, "PowerState", "Whether a resource should run.",
		E(128, "running", "Start it."),
		E(129, "stopped", "Stop it."))
	setPower := b.Struct(137, "SetPower", "Starting or stopping a resource.",
		F("id", ResourceId, "The resource."),
		F("state", powerState, "What it should be."))
	act := b.Struct(138, "ActRequest", "An action of a resource.",
		F("id", ResourceId, "The resource."),
		F("action", String, "The action."),
		F("arguments", ValueMap, "Its arguments."))
	logs := b.Struct(139, "LogsRequest", "A resource's log.",
		F("id", ResourceId, "The resource."),
		F("tail", Uint, "Start with this many of the last lines."),
		F("follow", Bool, "Go on with what follows."))
	connect := b.Struct(140, "ConnectRequest", "A connection to a resource's endpoint.",
		F("id", ResourceId, "The resource."),
		F("endpoint", String, "The endpoint's name, or its port."),
		F("data", ByteStream(), "What the caller sends, until it ends the call."))
	b.Service(0, "Resources", "What provisioners made.").
		Method(0, "list", query, page, "The resources the caller may view.", idem).
		Method(1, "get", ResourceId, resource, "One resource.", idem, errs(notFound)).
		Method(2, "plan", create, provPlan, "What making a resource would do, changing nothing.", idem, errs(invalid, notFound)).
		Method(3, "create", create, created, "Makes a resource with a provisioner, as a job. Needs use on the provisioner.", errs(invalid, notFound, exists, denied)).
		Method(4, "change", change, JobRef, "Changes a resource's arguments, specification or secrets, as a job. Needs manage on it.", errs(invalid, notFound, precondition, denied)).
		Method(5, "destroy", ResourceId, JobRef, "Destroys a resource and forgets it, as a job. Needs manage on it.", errs(notFound, denied)).
		Method(6, "setPower", setPower, JobRef, "Starts or stops a resource, as a job. Needs use on it.", errs(notFound, precondition, denied)).
		Method(7, "refresh", ResourceId, resource, "Asks the provisioner now what the resource is doing, and stores it.", errs(notFound)).
		Method(8, "actions", ResourceId, List(ActionInfo), "What can be done to a resource.", idem, errs(notFound)).
		Method(9, "act", act, ActionResult, "Runs an action of a resource's kind, such as exec.", errs(notFound, invalid, precondition, denied)).
		Method(10, "logs", logs, Stream(LogItem), "A resource's console or log: its last lines, then what follows.", errs(notFound, precondition)).
		Method(11, "connect", connect, ByteStream(), "A byte stream to one of a resource's endpoints, dialed from its node. Needs use on it.", errs(notFound, denied, unavailable))
}
