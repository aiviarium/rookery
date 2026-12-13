package profiles

import (
	"context"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	v "github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

const (
	getRoleMethod  = 2
	saveRoleMethod = 3
	roleStateType  = 1026
	roleChangeType = 1027
)

// The catalogue's role types occupy the range between the shared library
// and this facet's own types. Only explicit overrides are put in a profile,
// so the copy makes each top-level setting optional (rookery.applying.profiles.typed_role).
func addRole(def *schema.Facet, host uint64, put *schema.Method) *v.View {
	role := provision.RoleFacet().Clone()
	settings := sval.TypeOf(role, "Settings")
	for i := range settings.Fields {
		fd := &settings.Fields[i]
		describePackages(fd)
		fd.Flags |= schema.FieldOptional
		if fd.Type.Kind != schema.RefOptional {
			fd.Type = schema.Optional(fd.Type)
		}
	}
	def.Types = append(def.Types, role.Types...)
	return roleEditor.add(def, host, put, settings)
}

var roleEditor = profileEditor{
	get: getRoleMethod, save: saveRoleMethod, state: roleStateType, change: roleChangeType,
	name: "Role", field: "settings", label: "Role settings", icon: "settings",
}

func (f *configFacet) getRole(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	h, err := f.p.host(ctx, in)
	if err != nil {
		return nil, err
	}
	r, err := f.p.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	values, err := sval.StructFromPlain(f.t.Facet(), sval.TypeOf(f.t.Facet(), "Settings"), provision.MigrateSettings(r.Profile.Settings), "settings")
	if err != nil {
		return nil, err
	}
	return f.t.Struct("RoleState", map[string]any{"type": r.Profile.Type, "revision": r.Revision, "settings": values})
}

func (f *configFacet) saveRole(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	change, err := f.t.Fields("RoleChange", in)
	if err != nil {
		return nil, err
	}
	h, err := f.p.host(ctx, change["host"])
	if err != nil {
		return nil, err
	}
	d := f.p.d
	c := d.Caller(ctx, call)
	if d.HostLevel(ctx, h.ID, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "changing " + h.Name + "'s profile needs manage on it"}
	}
	cur, err := f.p.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	settings := sval.TypeOf(f.t.Facet(), "Settings")
	cur.Profile.Settings, _ = sval.ToPlain(f.t.Facet(), schema.Named(settings.ID), change["settings"]).(map[string]any)
	next, err := f.p.save(ctx, h, sval.Uint(change, "base"), cur.Profile, c, nil)
	if err != nil {
		return nil, err
	}
	return next.Revision, nil
}
