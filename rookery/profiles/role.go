package profiles

import (
	"context"
	"fmt"
	"slices"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	v "github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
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
		fd.Flags |= schema.FieldOptional
		if fd.Type.Kind != schema.RefOptional {
			fd.Type = schema.Optional(fd.Type)
		}
	}
	def.Types = append(def.Types, role.Types...)
	def.Types = append(def.Types,
		schema.TypeDef{ID: roleStateType, Name: "RoleState", Kind: schema.KindStruct, Fields: []schema.Field{
			{Tag: 0, Name: "type", Type: schema.Named(schema.TypeString)},
			{Tag: 1, Name: "revision", Type: schema.Named(schema.TypeUint)},
			{Tag: 2, Name: "settings", Type: schema.Named(settings.ID)},
		}},
		schema.TypeDef{ID: roleChangeType, Name: "RoleChange", Kind: schema.KindStruct, Fields: []schema.Field{
			{Tag: 0, Name: "host", Type: schema.Named(host)},
			{Tag: 1, Name: "base", Type: schema.Named(schema.TypeUint)},
			{Tag: 2, Name: "settings", Type: schema.Optional(schema.Named(settings.ID)), Flags: schema.FieldOptional},
		}})
	annotations := func(title, effect string) schema.Annotations {
		return schema.Annotations{"sparrow.title": cbor.AppendText(nil, title), "sparrow.effect": cbor.AppendText(nil, effect), "sparrow.level": put.Annotations["sparrow.level"]}
	}
	def.Services[0].Methods = append(def.Services[0].Methods,
		schema.Method{ID: getRoleMethod, Name: "getRole", Input: schema.Named(host), Output: schema.Named(roleStateType), Flags: schema.MethodIdempotent,
			Errors: slices.Clone(put.Errors), Annotations: annotations("Read role settings", "read")},
		schema.Method{ID: saveRoleMethod, Name: "saveRole", Input: schema.Named(roleChangeType), Output: schema.Named(schema.TypeUint),
			Errors: slices.Clone(put.Errors), Annotations: annotations("Save role settings", "update")})
	return roleView(host, settings)
}

// Build entries from the same fields that validate a profile. The read
// supplies the host type, the base revision and the values for this edit
// (rookery.clients.views.profile_role).
func roleView(hostType uint64, settings *schema.TypeDef) *v.View {
	host := v.Source{Tag: v.SourceInput, Input: []uint64{}}
	item := func(path ...uint64) v.Source { return v.Source{Tag: v.SourceItem, Item: path} }
	text := func(s string) v.Literal { return v.Literal{Tag: v.LiteralText, Text: s} }
	form := v.Form{
		Command: v.Command{
			Common: v.Common{ID: "edit-role"},
			Call: &v.Call{Method: saveRoleMethod, Set: []v.Assign{
				{To: []uint64{0}, From: host}, {To: []uint64{1}, From: item(1)},
			}},
			Label: "Role settings", Icon: "settings", Emphasis: v.EmphasisPrimary, Then: profileLink(host),
		},
		Present: v.PresentInline, Submit: "Save",
	}
	for _, fd := range settings.Fields {
		path := []uint64{2, fd.Tag}
		field := v.FormField{Path: path}
		if raw, ok := plugindef.Annotation(fd.Annotations, "rookery.hostTypes"); ok {
			field.When = &v.Condition{Tag: v.ConditionAny}
			for _, typ := range raw.([]any) {
				field.When.Any = append(field.When.Any, v.Condition{Tag: v.ConditionCompare, Compare: v.Comparison{Source: item(0), Op: v.OpEquals, Value: text(typ.(string))}})
			}
		}
		if raw, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.choices"); ok {
			for _, choice := range raw.([]any) {
				field.Choices = append(field.Choices, v.Choice{Value: text(choice.(string))})
			}
		}
		if def, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.default"); ok {
			switch def.(type) {
			case string, int64:
				field.Placeholder = fmt.Sprint(def)
			}
		}
		form.Fields = append(form.Fields, field)
		form.Initial = append(form.Initial, v.Assign{To: path, From: item(path...)})
	}
	read := v.Show{
		Call:    &v.Call{Method: getRoleMethod, Set: []v.Assign{{To: []uint64{}, From: host}}},
		Display: &v.Display{Each: []v.Element{v.El(form)}},
	}
	return &v.View{Title: form.Label, Icon: form.Icon, Input: hostType, Width: v.WidthMedium, Body: []v.Element{v.El(read)}}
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
	values, err := sval.StructFromPlain(f.t.Facet(), sval.TypeOf(f.t.Facet(), "Settings"), r.Profile.Settings, "settings")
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
