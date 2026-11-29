package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.connections@1: accounts at outside services. A connection has a
// type, a plain config and named secrets, sealed together. Secrets go in
// by name and never come back out, except to the plugin that declares the
// connection's type, through Credentials.resolve, for the person the call
// serves. Rookery declares the types registry and http; plugins declare
// more, named <plugin>.<type>.
func connectionsDef(b *Builder) {
	connId := b.Alias(128, "ConnectionId", "A connection's id, a UUIDv7.", UUID)
	scope := b.Enum(129, "ConnectionScope", "Whose a connection is.",
		E(128, "global", "The installation's, made by an administrator."),
		E(129, "space", "A space's, made by those who manage it."),
		E(130, "user", "One person's own."))
	secretDecl := b.Struct(130, "SecretField", "A secret a type of connection holds.",
		F("name", String, "Its name, such as token or password."),
		F("required", Bool, "Whether a connection must have it."),
		O("label", String, "Its name for people."))
	kind := b.Struct(131, "ConnectionType", "A type of connection.",
		F("id", String, "Its id: registry, http, or <plugin>.<type>."),
		F("label", String, "Its name for people."),
		O("plugin", PluginId, "The plugin that declares it. Absent: Rookery's own."),
		F("config", Bytes, "Its plain config's type: a Sparrow facet document whose struct type Config it is, with rookery.ui.* annotations."),
		F("secrets", List(secretDecl), "The secrets it holds."),
		F("scopes", List(scope), "The scopes it may be made in. Empty: all."),
		F("testable", Bool, "Whether test can check it."))
	info := b.Struct(132, "Connection", "A connection, without its secrets.",
		F("id", connId, "Its id."),
		F("type", String, "Its type."),
		F("name", String, "Its name, unique for its type in its scope."),
		F("scope", scope, "Whose it is."),
		O("space", SpaceId, "The space, for scope space."),
		O("owner", UserId, "The person, for scope user."),
		F("config", ValueMap, "Its plain config."),
		F("secrets", List(String), "The names of the secrets it has set. Their values never come back."),
		F("createdBy", Principal, "Who made it."),
		F("updatedAt", Time, "When it last changed."))
	query := b.Struct(133, "ConnectionQuery", "Which connections: the global ones, the caller's own, and a space's.",
		O("type", String, "Only this type. A plugin's host half sees only the types it declares."),
		O("space", SpaceId, "Also this space's, which the caller may view."))
	create := b.Struct(134, "CreateConnection", "A connection to make.",
		F("type", String, "Its type."),
		F("name", String, "Its name."),
		F("scope", scope, "Whose: global needs an administrator, space needs manage on the space, user is the caller's own."),
		O("space", SpaceId, "The space, for scope space."),
		F("config", ValueMap, "Its plain config, which the type's schema checks. Secrets are not allowed in it."),
		F("secrets", Map(String, Bytes), "Its secrets by name, which must include the type's required ones."))
	update := b.Struct(135, "UpdateConnection", "Changes to a connection. Its type and scope stay.",
		F("id", connId, "The connection."),
		O("name", String, "A new name."),
		O("config", ValueMap, "A new config, in place of the old."),
		F("setSecrets", Map(String, Bytes), "Secrets to set or replace, by name."),
		F("clearSecrets", List(String), "Secrets to take away. A required one cannot be."))
	tested := b.Struct(136, "ConnectionTested", "What the service answered.",
		F("ok", Bool, "Whether it accepted the connection's secrets."),
		F("message", String, "What happened, such as the HTTP status."),
		O("status", Uint, "The HTTP status, when there was one."))
	target := b.Struct(137, "NamedConnection", "A connection by type and name.",
		F("type", String, "Its type."),
		F("name", String, "Its name."),
		O("space", SpaceId, "The space the invocation is in, so a space's connection can be found."))
	ref := b.Union(138, "ConnectionRef", "Which connection to resolve.",
		V("id", connId, "By id."),
		V("named", target, "By type and name: the person's own first, then the space's, then the global one."))
	credential := b.Struct(139, "Credential", "A connection with its secrets.",
		F("connection", info, "The connection."),
		F("secrets", Map(String, Bytes), "Its secrets, by name."))
	b.Service(0, "Connections", "Connections, without their secrets.").
		Method(0, "types", Unit, List(kind), "The types of connection and what each holds.", idem).
		Method(1, "list", query, List(info), "The connections the caller may see, without secrets.", idem, errs(notFound, denied)).
		Method(2, "get", connId, info, "One connection, without its secrets.", idem, errs(notFound)).
		Method(3, "create", create, info, "Makes a connection in the global scope, a space or the caller's own.", errs(invalid, exists, denied, notFound)).
		Method(4, "update", update, info, "Renames a connection, replaces its config, or sets and clears its secrets.", errs(notFound, invalid, exists, denied)).
		Method(5, "remove", connId, Unit, "Removes a connection and its secrets.", idem, errs(denied)).
		Method(6, "test", connId, tested, "Asks the service, or the declaring plugin, whether it accepts the connection's secrets.", errs(notFound, denied, unavailable))
	b.Service(1, "Credentials", "Secrets for the plugin that declares a connection's type.").
		Method(10, "resolve", ref, credential, "A connection of a type the calling plugin declares, with its secrets, as the person the call serves may reach it.", errs(notFound, denied, invalid))
}
