package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.services@1: Docker services Rookery hosts on hosts that have
// docker/engine applied, with their specs' revisions, and the volumes on
// those hosts. A service has an id that never changes and a name people
// can change. Each saved spec is a revision; deploying renders it to a
// Compose file and hands it to the host (rookery.host's Docker service).
// Rookery checks the caller's level on service://<id>, and whoever
// manages a service's host manages the service.
func servicesDef(b *Builder) {
	secretRef := b.Struct(400, "SecretRef", "A secret of rookery.secrets, global, in the namespace rookery.services. Its value is read only when deploying.",
		F("name", String, "The secret's name."))
	envValue := b.Union(401, "EnvValue", "A variable's value.",
		V("literal", String, "The value itself, kept in the spec."),
		V("secret", secretRef, "A secret's value. It never goes in the spec, the Compose file, a log or a command line."))
	envVar := b.Struct(402, "EnvVar", "A variable of the container's environment.",
		F("name", String, "Its name: letters, digits and _, not starting with a digit."),
		F("value", envValue, "Its value."))
	bind := b.Enum(403, "PortBind", "Where on the host a port is published.",
		E(400, "mesh", "The host's mesh address: only the mesh reaches it."),
		E(401, "local", "127.0.0.1: only the host itself."),
		E(402, "public", "0.0.0.0: every network of the host. Docker's rules bypass the host's firewall."))
	port := b.Struct(404, "PortSpec", "A container port published on the host.",
		F("container", Uint, "The port in the container."),
		O("host", Uint, "The port on the host; the container's by default."),
		O("protocol", Named(TProtocol), "tcp by default."),
		O("bind", bind, "mesh by default."))
	mountKind := b.Enum(405, "MountKind", "What a mount is.",
		E(403, "named", "A volume of the host's engine that Rookery manages (Volumes)."),
		E(404, "bind", "A folder or file of the host."),
		E(405, "tmpfs", "Memory, gone when the container stops."))
	mount := b.Struct(406, "MountSpec", "Something mounted in the container.",
		F("kind", mountKind, "What it is."),
		F("target", String, "Where in the container, an absolute path."),
		O("volume", String, "For named: the volume's name. It is made with the service's deploy when it is not there."),
		O("source", String, "For bind: the absolute path on the host."),
		F("readOnly", Bool, "Mount it read-only."),
		O("sizeBytes", Uint, "For tmpfs: its size. No limit by default."))
	file := b.Struct(407, "FileSpec", "A file put in the container, written beside the Compose file and mounted read-only.",
		F("path", String, "Where in the container, an absolute path."),
		F("content", String, "Its content."),
		O("mode", Uint, "Its mode; 0644 by default."))
	restart := b.Enum(408, "RestartPolicy", "When Docker restarts the container.",
		E(406, "no", "Never."),
		E(407, "onFailure", "When it exits with an error."),
		E(408, "unlessStopped", "Always, unless someone stopped it."),
		E(409, "always", "Always."))
	health := b.Struct(409, "HealthSpec", "A health check.",
		F("command", List(String), "What to run in the container: a program and its arguments, or one item that runs in a shell."),
		O("intervalMs", Uint, "How often; 30 s by default."),
		O("timeoutMs", Uint, "How long one check may take; 30 s by default."),
		O("retries", Uint, "How many failures in a row make it unhealthy; 3 by default."),
		O("startPeriodMs", Uint, "How long failures do not count after a start."))
	spec := b.Struct(410, "ServiceSpec", "What a service runs.",
		F("image", String, "The image, such as nginx:1.27."),
		O("digest", String, "Pin the image to this digest, sha256:<64 hex digits>."),
		F("command", List(String), "The command, replacing the image's. Empty: the image's."),
		F("entrypoint", List(String), "The entrypoint, replacing the image's. Empty: the image's."),
		F("env", List(envVar), "Its environment."),
		F("ports", List(port), "Ports published on the host."),
		F("mounts", List(mount), "Volumes, host folders and tmpfs mounts."),
		F("files", List(file), "Files put in the container."),
		O("restart", restart, "When Docker restarts it; unlessStopped by default."),
		O("health", health, "Its health check. Absent: the image's."),
		O("cpus", Float, "At most this many CPUs."),
		O("memoryBytes", Uint, "At most this much memory."),
		O("user", String, "Who the process runs as, user[:group] by name or id. The image's by default."),
		O("workdir", String, "The folder it starts in. The image's by default."),
		O("compose", String, "Compose YAML that replaces the file Rookery renders from the fields above. Advanced: secrets in env are still given to docker compose, as ${NAME}."))
	state := b.Enum(411, "ServiceState", "How a service is doing. Readers treat values they don't know as unknown.",
		E(410, "draft", "Never deployed."),
		E(411, "deploying", "A job is changing it."),
		E(412, "running", "Every container runs, and is healthy when it has a check."),
		E(413, "stopped", "Its containers are stopped."),
		E(414, "degraded", "Some containers run, or one is unhealthy or restarting."),
		E(415, "failed", "Its last deploy failed, or its containers exited with an error."),
		E(416, "unknown", "Its host does not answer."))
	deployed := b.Struct(412, "Deployed", "A service's last deploy.",
		F("revision", Uint, "The revision deployed."),
		F("at", Time, "When it ended."),
		F("ok", Bool, "Whether it succeeded."),
		O("job", JobId, "Its job."))
	service := b.Struct(413, "Service", "A service.",
		F("id", UUID, "Its id, which never changes."),
		F("name", String, "Its name, unique on its host. It can change."),
		F("host", HostId, "The host it runs on."),
		F("revision", Uint, "Its latest revision."),
		O("deployed", deployed, "Its last deploy. Absent before the first."),
		F("state", state, "How it is doing, as Rookery last saw it."),
		F("image", String, "The image of its latest revision."),
		F("createdAt", Time, "When it was made."),
		F("updatedAt", Time, "When its spec or name last changed."),
		F("level", LevelT, "The caller's level on it."),
		O("problem", Failure, "What went wrong last."))
	query := b.Struct(414, "ServiceQuery", "Which services.",
		O("host", HostId, "Only this host's."),
		O("text", String, "Only those whose name contains this."),
		pageLimit, pageAfter)
	page := b.Struct(415, "ServicePage", "A page of services, by name.",
		F("services", List(service), "The services the caller may view."),
		pageNext)
	create := b.Struct(416, "CreateService", "A service to make. It is not deployed until deploy.",
		F("name", String, "Its name: 1 to 63 lowercase letters, digits and -, starting with a letter or digit."),
		F("host", HostId, "The host. It needs docker/engine applied to deploy."),
		F("spec", spec, "Its first revision."))
	put := b.Struct(417, "PutSpec", "A new revision of a service's spec.",
		F("id", UUID, "The service."),
		F("base", Uint, "The revision this was edited from. The put is aborted when another came after it."),
		F("spec", spec, "The spec."),
		O("note", String, "What changed, for people."))
	revision := b.Struct(418, "Revision", "A service's spec at one revision.",
		F("service", UUID, "The service."),
		F("revision", Uint, "Its number, from 1."),
		F("spec", spec, "The spec."),
		F("at", Time, "When it was saved."),
		F("by", Principal, "Who saved it."),
		O("note", String, "What changed."))
	revAt := b.Struct(419, "RevisionAt", "One revision of a service.",
		F("id", UUID, "The service."),
		F("revision", Uint, "The revision."))
	revQuery := b.Struct(420, "RevisionQuery", "A service's revisions, newest first.",
		F("id", UUID, "The service."),
		O("before", Uint, "Only those before this revision."),
		O("limit", Uint, "At most this many; 100 by default."))
	update := b.Struct(421, "ServiceUpdate", "Changes to a service's record. Absent fields stay.",
		F("id", UUID, "The service."),
		O("name", String, "A new name."))
	deployReq := b.Struct(422, "DeployRequest", "A deploy of a service.",
		F("id", UUID, "The service."),
		O("revision", Uint, "The revision; the latest by default."),
		F("pull", Bool, "Pull the image even when the host has it."))
	rollback := b.Struct(423, "RollbackRequest", "Deploying an earlier revision.",
		F("id", UUID, "The service."),
		O("revision", Uint, "The revision; by default the one deployed before the current one."))
	remove := b.Struct(424, "RemoveService", "A service to remove.",
		F("id", UUID, "The service."),
		O("keepVolumes", Bool, "Keep the named volumes it mounts (true), or remove those no other service mounts (false). Absent: each volume's keep decides."))
	ctrState := b.Enum(425, "ContainerState", "What a container is doing. Readers treat values they don't know as unknown.",
		E(417, "created", "Made, never started."),
		E(418, "running", "Running."),
		E(419, "paused", "Paused."),
		E(420, "restarting", "Restarting."),
		E(421, "exited", "Its process ended."),
		E(422, "dead", "Broken."),
		E(423, "removing", "Being removed."),
		E(424, "unknown", "The engine said something else."))
	ctrHealth := b.Enum(426, "ContainerHealth", "A container's health check.",
		E(425, "none", "It has none."),
		E(426, "starting", "In its start period."),
		E(427, "healthy", "Passing."),
		E(428, "unhealthy", "Failing."))
	published := b.Struct(427, "PublishedPort", "A container port published on the host.",
		F("container", Uint, "The port in the container."),
		O("host", Uint, "The port on the host."),
		F("protocol", Named(TProtocol), "tcp or udp."),
		O("address", String, "The host address it is bound to."),
		O("reach", String, "Where to connect to it: the bound address, or the host's mesh address for a port bound to every address."))
	container := b.Struct(428, "Container", "A container of a service.",
		F("name", String, "Its name."),
		F("id", String, "The engine's id."),
		F("state", ctrState, "What it is doing."),
		F("health", ctrHealth, "Its health check."),
		F("status", String, "The engine's words for it, such as Up 2 minutes."),
		F("image", String, "Its image."),
		O("exitCode", Int, "How it ended, once it has."),
		F("ports", List(published), "Its published ports."))
	status := b.Struct(429, "ServiceStatus", "How a service is doing, read from its host now.",
		F("id", UUID, "The service."),
		F("state", state, "How it is doing."),
		F("containers", List(container), "Its containers."),
		O("deployedAt", Time, "When its host last wrote its Compose file."),
		F("at", Time, "When this was read."),
		O("problem", Failure, "Why the host could not say, when it could not."))
	logsReq := b.Struct(430, "ServiceLogs", "Which logs of a service.",
		F("id", UUID, "The service."),
		O("tail", Uint, "The last this many lines first; 100 by default."),
		F("follow", Bool, "Then each new line, until the caller ends the call."))
	termReq := b.Struct(431, "TerminalRequest", "A shell in a service's container.",
		F("id", UUID, "The service."),
		O("container", String, "The container; its first running one by default."))
	term := b.Struct(432, "TerminalTarget", "How to open a shell in a container: a session on its host.",
		F("host", HostId, "The host."),
		F("facet", String, "The host's facet, host.<32 hex digits>."),
		F("container", String, "The container."),
		F("command", List(String), "The command for Sessions.open as a terminal (the agent account may use Docker), or Sessions.openPrivileged as root. It runs bash when the container has it, else sh."))
	serviceHost := b.Struct(433, "ServiceHost", "A host that can run services.",
		F("host", HostId, "The host."),
		F("name", String, "Its name."),
		F("level", LevelT, "The caller's level on it."))
	b.Service(0, "Services", "Services and their revisions.").
		Method(0, "list", query, page, "The services the caller may view, by name.", idem).
		Method(1, "get", UUID, service, "One service.", idem, errs(notFound)).
		Method(2, "create", create, service, "Makes a service at revision 1, not deployed. Needs manage on rookery.services or on the host.", errs(invalid, exists, denied, notFound)).
		Method(3, "update", update, service, "Renames a service. Needs manage on it.", errs(invalid, exists, denied, notFound)).
		Method(4, "put", put, revision, "Saves a new revision of a service's spec. It is not deployed until deploy. Needs manage on it.", errs(invalid, aborted, denied, notFound)).
		Method(5, "revision", revAt, revision, "One revision.", idem, errs(notFound)).
		Method(6, "revisions", revQuery, List(revision), "A service's revisions, newest first.", idem, errs(notFound)).
		Method(8, "hosts", Unit, List(serviceHost), "The hosts whose profile holds docker/engine, online or not, that the caller may make services on.", idem).
		Method(7, "remove", remove, JobRef, "Takes a service down on its host and forgets it with its revisions, as a job. Needs manage on it.", errs(notFound, denied, precondition))
	b.Service(1, "Deploys", "Deploying and running services. Each is a job; one runs at a time per service.").
		Method(20, "deploy", deployReq, JobRef, "Renders a revision to a Compose file, resolves its secrets and brings it up on the host, as a job. Needs manage on it, and docker/engine on the host.", errs(notFound, denied, precondition, invalid)).
		Method(21, "rollback", rollback, JobRef, "Deploys an earlier revision, as a job. Needs manage on it.", errs(notFound, denied, precondition)).
		Method(22, "start", UUID, JobRef, "Starts a service's containers, as a job. Needs manage on it.", errs(notFound, denied, precondition)).
		Method(23, "stop", UUID, JobRef, "Stops a service's containers, as a job. Needs manage on it.", errs(notFound, denied, precondition)).
		Method(24, "restart", UUID, JobRef, "Restarts a service's containers, as a job. Needs manage on it.", errs(notFound, denied, precondition)).
		Method(25, "status", UUID, status, "How a service is doing, read from its host now.", idem, errs(notFound)).
		Method(26, "logs", logsReq, Stream(LogItem), "A service's container logs, then new lines with follow. Each item's fields hold its container's name under container. Needs use on it.", errs(notFound, denied, precondition)).
		Method(27, "terminal", termReq, term, "Where and how to open a shell in a service's container. Needs manage on it.", idem, errs(notFound, denied, precondition))

	volume := b.Struct(440, "Volume", "A volume on a host's Docker engine.",
		F("host", HostId, "The host."),
		F("name", String, "Its name, unique on the host."),
		F("driver", String, "Its driver, such as local."),
		F("labels", Labels, "Its labels. rookery.volume=<name> marks Rookery's."),
		F("managed", Bool, "Whether it is Rookery's."),
		O("owner", String, "The uid:gid it was made for."),
		O("sizeBytes", Uint, "How much it holds, when measured."),
		F("services", List(UUID), "The services whose deployed revision mounts it."),
		F("containers", List(String), "The containers that mount it now."),
		F("keep", Bool, "Keep it when a service that mounts it is removed."),
		O("createdAt", Time, "When it was made."))
	volQuery := b.Struct(441, "VolumeQuery", "Which volumes of a host.",
		F("host", HostId, "The host."),
		F("all", Bool, "Every volume of its engine, not only Rookery's."),
		F("sizes", Bool, "Measure how much each holds, which takes longer."))
	volRef := b.Struct(442, "VolumeRef", "A volume.",
		F("host", HostId, "The host."),
		F("name", String, "Its name."))
	volCreate := b.Struct(443, "CreateVolume", "A volume to make.",
		F("host", HostId, "The host."),
		F("name", String, "Its name: letters, digits, _, . and -, starting with a letter or digit."),
		O("owner", String, "uid:gid to give its root folder, for images that do not run as root."),
		F("labels", Labels, "More labels."),
		O("keep", Bool, "Keep it when a service that mounts it is removed; true by default."))
	volUpdate := b.Struct(444, "VolumeUpdate", "Changes to a volume's record. Absent fields stay.",
		F("host", HostId, "The host."),
		F("name", String, "The volume."),
		O("keep", Bool, "Keep it when a service that mounts it is removed."))
	prune := b.Struct(445, "PruneVolumes", "Removing a host's orphaned volumes.",
		F("host", HostId, "The host."),
		F("dryRun", Bool, "Only say which would go."))
	b.Service(2, "Volumes", "Volumes on the hosts' Docker engines. Needs manage on the host to change them.").
		Method(40, "list", volQuery, List(volume), "A host's volumes, by name.", idem, errs(notFound, precondition)).
		Method(41, "get", volRef, volume, "One volume, measured.", idem, errs(notFound, precondition)).
		Method(42, "create", volCreate, volume, "Makes a volume labelled as Rookery's on a host.", errs(invalid, exists, denied, notFound, precondition)).
		Method(43, "update", volUpdate, volume, "Changes whether a volume is kept.", errs(notFound, denied)).
		Method(44, "remove", volRef, Unit, "Removes a volume. Refused while a container or a service's deployed revision mounts it.", errs(notFound, denied, precondition)).
		Method(45, "prune", prune, List(String), "Removes Rookery's volumes on a host that nothing mounts and no service's deployed revision names, and answers their names.", errs(notFound, denied, precondition))
}
