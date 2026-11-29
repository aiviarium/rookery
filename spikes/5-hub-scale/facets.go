package scale

import (
	"context"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
)

func nop(context.Context, *session.ServerCall) (any, error) { return nil, nil }

var (
	levelUse    = cbor.AppendText(nil, "use")
	levelManage = cbor.AppendText(nil, "manage")
)

// hostFacets are the facets a rookeryd publishes: host.<id> with the shape
// of rookery.host@1 as plan section 11 lists it (status, actions, sessions,
// files, units, logs, secrets, registry logins, apply, mesh renewal,
// services), and two service facets, host.<id>.svc.<plugin>-<name>.
func hostFacets(id string) []*node.Facet {
	name := "host." + id
	b := node.NewFacet(name, "1.0.0").Annotation("rookery.host.id", cbor.AppendText(nil, id))
	state, _ := b.Enum("HostState", "ready", "applying", "degraded", "offline")
	status := b.Struct("Status",
		node.Field("state", state), node.Field("hostname", node.String), node.Field("os", node.String),
		node.Field("kernel", node.String), node.Field("arch", node.String), node.Field("uptimeS", node.Uint),
		node.Field("load", node.List(node.Float64)), node.Field("memTotal", node.Uint), node.Field("memFree", node.Uint),
		node.Field("diskTotal", node.Uint), node.Field("diskFree", node.Uint), node.Field("rookeryd", node.String),
		node.OptionalField("lastApply", node.Timestamp), node.Field("features", node.List(node.String)))
	action := b.Struct("Action", node.Field("name", node.String), node.Field("title", node.String),
		node.OptionalField("description", node.String), node.Field("params", node.Map(node.String, node.String)), node.Field("level", node.String))
	runIn := b.Struct("RunAction", node.Field("name", node.String), node.Field("args", node.Map(node.String, node.Dynamic)))
	jobRef := b.Struct("JobRef", node.Field("job", node.String))
	size := b.Struct("Size", node.Field("rows", node.Uint), node.Field("cols", node.Uint))
	open := b.Struct("OpenSession", node.OptionalField("command", node.List(node.String)), node.OptionalField("user", node.String),
		node.Field("size", size), node.Field("env", node.Map(node.String, node.String)), node.Field("io", node.ByteStream()))
	sessInfo := b.Struct("SessionInfo", node.Field("id", node.String), node.Field("user", node.String),
		node.Field("command", node.List(node.String)), node.Field("started", node.Timestamp), node.Field("attached", node.Uint))
	resize := b.Struct("Resize", node.Field("id", node.String), node.Field("size", size))
	attach := b.Struct("Attach", node.Field("id", node.String), node.Field("io", node.ByteStream()))
	path := b.Struct("Path", node.Field("path", node.String))
	entry := b.Struct("DirEntry", node.Field("name", node.String), node.Field("size", node.Uint), node.Field("mode", node.Uint),
		node.Field("mtime", node.Timestamp), node.Field("dir", node.Bool), node.OptionalField("link", node.String))
	write := b.Struct("WriteFile", node.Field("path", node.String), node.Field("mode", node.Uint), node.Field("data", node.ByteStream()))
	unit := b.Struct("Unit", node.Field("name", node.String), node.Field("active", node.String), node.Field("sub", node.String),
		node.Field("description", node.String))
	unitOp, _ := b.Enum("UnitOp", "start", "stop", "restart", "reload", "enable", "disable")
	unitCtl := b.Struct("UnitControl", node.Field("name", node.String), node.Field("op", unitOp))
	logQ := b.Struct("LogQuery", node.OptionalField("unit", node.String), node.OptionalField("since", node.Timestamp),
		node.OptionalField("lines", node.Uint), node.Field("follow", node.Bool), node.OptionalField("grep", node.String))
	logLine := b.Struct("LogLine", node.Field("time", node.Timestamp), node.Field("unit", node.String), node.Field("priority", node.Uint),
		node.Field("message", node.String))
	secret := b.Struct("SecretPut", node.Field("name", node.String), node.Field("value", node.Bytes), node.OptionalField("owner", node.String))
	reg := b.Struct("RegistryLogin", node.Field("registry", node.String), node.Field("user", node.String), node.Field("password", node.Bytes))
	apply := b.Struct("Apply", node.Field("job", node.String), node.Field("profile", node.String), node.Field("bundle", node.ByteStream()),
		node.Field("check", node.Bool))
	applyEv := b.Struct("ApplyEvent", node.Field("time", node.Timestamp), node.Field("task", node.String), node.Field("host", node.String),
		node.Field("status", node.String), node.OptionalField("output", node.String))
	renew := b.Struct("MeshRenew", node.Field("publicKey", node.Bytes))
	cert := b.Struct("MeshCert", node.Field("cert", node.Bytes), node.Field("cas", node.List(node.Bytes)), node.Field("expires", node.Timestamp))
	svcInfo := b.Struct("Service", node.Field("facet", node.String), node.Field("plugin", node.String), node.Field("name", node.String),
		node.Field("state", node.String))
	use := node.Annotate("sparrow.level", levelUse)
	manage := node.Annotate("sparrow.level", levelManage)
	s := b.Service("Host")
	s.Method("status", node.Unit, status, nop, node.Idempotent(), use)
	s.Method("watchStatus", node.Unit, node.Stream(status), nop, use)
	s.Method("actions", node.Unit, node.List(action), nop, node.Idempotent(), use)
	s.Method("run", runIn, jobRef, nop, manage)
	s.Method("open", open, node.ByteStream(), nop, manage)
	s.Method("openAgent", open, node.ByteStream(), nop, use)
	s.Method("sessions", node.Unit, node.List(sessInfo), nop, use)
	s.Method("resize", resize, node.Unit, nop, use)
	s.Method("attach", attach, node.ByteStream(), nop, manage)
	s.Method("list", path, node.List(entry), nop, use)
	s.Method("stat", path, entry, nop, use)
	s.Method("read", path, node.ByteStream(), nop, manage)
	s.Method("write", write, node.Unit, nop, manage)
	s.Method("remove", path, node.Unit, nop, manage)
	s.Method("units", node.Unit, node.List(unit), nop, use)
	s.Method("control", unitCtl, node.Unit, nop, manage)
	s.Method("logs", logQ, node.Stream(logLine), nop, use)
	s.Method("putSecret", secret, node.Unit, nop, manage)
	s.Method("deleteSecret", path, node.Unit, nop, manage)
	s.Method("registryLogin", reg, node.Unit, nop, manage)
	s.Method("apply", apply, node.Stream(applyEv), nop, manage)
	s.Method("renew", renew, cert, nop, manage)
	s.Method("services", node.Unit, node.List(svcInfo), nop, use)
	out := []*node.Facet{b.MustBuild()}
	for _, svc := range []string{"postgres-main", "caddy-web"} {
		sb := node.NewFacet(name+".svc."+svc, "1.0.0").Annotation("rookery.host.id", cbor.AppendText(nil, id))
		st := sb.Struct("ServiceStatus", node.Field("state", node.String), node.Field("version", node.String),
			node.Field("since", node.Timestamp), node.Field("endpoints", node.List(node.String)))
		q := sb.Struct("Query", node.Field("text", node.String), node.Field("params", node.List(node.Dynamic)))
		rows := sb.Struct("Rows", node.Field("columns", node.List(node.String)), node.Field("rows", node.List(node.List(node.Dynamic))))
		ss := sb.Service("Service")
		ss.Method("status", node.Unit, st, nop, node.Idempotent(), use)
		ss.Method("restart", node.Unit, node.Unit, nop, manage)
		ss.Method("logs", node.Unit, node.Stream(node.String), nop, use)
		ss.Method("query", q, rows, nop, use)
		ss.Method("connect", node.Unit, node.ByteStream(), nop, manage)
		out = append(out, sb.MustBuild())
	}
	return out
}
