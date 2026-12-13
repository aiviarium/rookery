package profiles

import (
	"fmt"
	"slices"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	v "github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

// Both editors change a typed part of a profile using the revision they read.
type profileEditor struct {
	get, save, state, change                 uint64
	name, field, label, icon, confirm, empty string
	catalogue                                bool
}

// Keep the raw overrides editable alongside the catalogue picker.
func describePackages(fd *schema.Field) {
	if _, ok := fd.Annotations["rookery.ui.packages"]; !ok {
		return
	}
	title := plugindef.AnnotationText(fd.Annotations, "sparrow.title")
	if title == "" {
		title = fd.Name
	}
	fd.Annotations["sparrow.title"] = cbor.AppendText(nil, title+" (advanced)")
	fd.Annotations["sparrow.doc"] = cbor.AppendText(nil, "Use the Packages tab to pick from the catalogue. Here, add or remove full IDs such as apt:tree.")
}

func (e profileEditor) add(def *schema.Facet, host uint64, put *schema.Method, fields *schema.TypeDef) *v.View {
	def.Types = append(def.Types,
		schema.TypeDef{ID: e.state, Name: e.name + "State", Kind: schema.KindStruct, Fields: []schema.Field{
			{Tag: 0, Name: "type", Type: schema.Named(schema.TypeString)},
			{Tag: 1, Name: "revision", Type: schema.Named(schema.TypeUint)},
			{Tag: 2, Name: e.field, Type: schema.Named(fields.ID)},
		}},
		schema.TypeDef{ID: e.change, Name: e.name + "Change", Kind: schema.KindStruct, Fields: []schema.Field{
			{Tag: 0, Name: "host", Type: schema.Named(host)},
			{Tag: 1, Name: "base", Type: schema.Named(schema.TypeUint)},
			{Tag: 2, Name: e.field, Type: schema.Optional(schema.Named(fields.ID)), Flags: schema.FieldOptional},
		}})
	if e.catalogue {
		for _, id := range []uint64{e.state, e.change} {
			td := def.Type(id)
			td.Fields = append(td.Fields, schema.Field{Tag: 3, Name: "catalogue", Type: schema.Named(schema.TypeString)})
		}
	}
	annotations := func(title, effect string) schema.Annotations {
		return schema.Annotations{"sparrow.title": cbor.AppendText(nil, title), "sparrow.effect": cbor.AppendText(nil, effect), "sparrow.level": put.Annotations["sparrow.level"]}
	}
	def.Services[0].Methods = append(def.Services[0].Methods,
		schema.Method{ID: e.get, Name: "get" + e.name, Input: schema.Named(host), Output: schema.Named(e.state), Flags: schema.MethodIdempotent,
			Errors: slices.Clone(put.Errors), Annotations: annotations("Read "+e.field, "read")},
		schema.Method{ID: e.save, Name: "save" + e.name, Input: schema.Named(e.change), Output: schema.Named(schema.TypeUint),
			Errors: slices.Clone(put.Errors), Annotations: annotations("Save "+e.field, "update")})
	return e.view(host, fields)
}

// Build entries from the same fields that validate a profile. The read
// supplies the host type, the base revision and the values for this edit
// (rookery.clients.views.profile_role).
func (e profileEditor) view(hostType uint64, fields *schema.TypeDef) *v.View {
	host := v.Source{Tag: v.SourceInput, Input: []uint64{}}
	item := func(path ...uint64) v.Source { return v.Source{Tag: v.SourceItem, Item: path} }
	text := func(s string) v.Literal { return v.Literal{Tag: v.LiteralText, Text: s} }
	form := v.Form{
		Command: v.Command{
			Common: v.Common{ID: "edit-" + e.field},
			Call: &v.Call{Method: e.save, Set: []v.Assign{
				{To: []uint64{0}, From: host}, {To: []uint64{1}, From: item(1)},
			}},
			Label: e.label, Icon: e.icon, Confirm: e.confirm, Then: profileLink(host),
		},
		Present: v.PresentSheet, Submit: "Save",
	}
	if e.catalogue {
		form.Call.Set = append(form.Call.Set, v.Assign{To: []uint64{3}, From: item(3)})
	}
	for _, fd := range fields.Fields {
		path := []uint64{2, fd.Tag}
		field := v.FormField{Path: path, Label: plugindef.AnnotationText(fd.Annotations, "sparrow.title")}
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
	body := []v.Element{v.El(form)}
	if e.empty != "" {
		form.When = &v.Condition{Tag: v.ConditionAny}
		for _, field := range form.Fields {
			form.When.Any = append(form.When.Any, *field.When)
		}
		body = []v.Element{v.El(form), v.El(v.Text{Common: v.Common{ID: "unavailable", When: &v.Condition{Tag: v.ConditionNot, Not: form.When}}, Text: e.empty})}
	}
	read := v.Show{Common: v.Common{ID: "read-" + e.field},
		Call:    &v.Call{Method: e.get, Set: []v.Assign{{To: []uint64{}, From: host}}},
		Display: &v.Display{Each: body},
	}
	return &v.View{Title: form.Label, Icon: form.Icon, Input: hostType, Width: v.WidthMedium, Body: []v.Element{v.El(read)}}
}
