package plugindef

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/interfaces"
)

// desc is a type of a feature's facet as a definition declares it, before
// it has an id: a feature's Config, an action's input, and what they reach.
type desc struct {
	kind   string // bool, int, float, string, value, list, map, optional, struct, enum
	of     *desc
	name   string
	fields []fieldDesc
	values []string
}

type fieldDesc struct {
	name string
	d    *desc
	ann  map[string]any
}

var (
	descBool   = &desc{kind: "bool"}
	descInt    = &desc{kind: "int"}
	descFloat  = &desc{kind: "float"}
	descString = &desc{kind: "string"}
	descValue  = &desc{kind: "value"}
)

func listOf(d *desc) *desc { return &desc{kind: "list", of: d} }

// resultDescs are the types of an action's result kinds: status, table and
// link.
var resultDescs = func() map[string]*desc {
	state := &desc{kind: "enum", name: "StatusState", values: []string{"ok", "warning", "error", "off"}}
	detail := &desc{kind: "struct", name: "StatusDetail", fields: []fieldDesc{{name: "label", d: descString}, {name: "value", d: descString}}}
	return map[string]*desc{
		"status": {kind: "struct", name: "StatusResult", fields: []fieldDesc{
			{name: "state", d: state}, {name: "summary", d: descString}, {name: "details", d: listOf(detail)}}},
		"table": {kind: "struct", name: "TableResult", fields: []fieldDesc{
			{name: "columns", d: listOf(descString)}, {name: "rows", d: listOf(listOf(descString))}}},
		"link": {kind: "struct", name: "LinkResult", fields: []fieldDesc{{name: "url", d: descString}, {name: "label", d: descString}}},
	}
}()

// methodDesc is an action as its method.
type methodDesc struct {
	name          string
	input, output *desc
	stream, bytes bool
	level         string
	doc           string
	ann           map[string]any
}

const (
	typeValue       = 79
	typeValueMap    = 80
	typeErrorDetail = 82
	firstOwn        = 128
)

var (
	coreOnce   sync.Once
	coreTypes  []schema.TypeDef
	coreSigils []schema.Sigil
)

// core are the library types a feature's facet carries: Value, ValueMap
// and ErrorDetail, with what they reach.
func core() ([]schema.TypeDef, []schema.Sigil) {
	coreOnce.Do(func() {
		types := map[uint64]schema.TypeDef{}
		sigils := map[uint64]schema.Sigil{}
		for _, d := range interfaces.Rookery() {
			i := d.Interface()
			for _, t := range i.Types {
				if t.ID < firstOwn {
					types[t.ID] = t
				}
			}
			for _, s := range i.Sigils {
				if s.ID < firstOwn {
					sigils[s.ID] = s
				}
			}
		}
		seen := map[uint64]bool{}
		var walk func(r schema.TypeRef)
		walk = func(r schema.TypeRef) {
			if r.Key != nil {
				walk(*r.Key)
			}
			if r.Elem != nil {
				walk(*r.Elem)
			}
			if r.Kind != schema.RefNamed || r.ID <= schema.MaxBuiltinType || seen[r.ID] {
				return
			}
			seen[r.ID] = true
			t, ok := types[r.ID]
			if !ok {
				panic(fmt.Sprintf("plugindef: no interface defines the library type %d", r.ID))
			}
			coreTypes = append(coreTypes, t)
			for _, f := range t.Fields {
				walk(f.Type)
			}
			if t.Kind == schema.KindAlias {
				walk(t.Target)
			}
			for _, v := range t.Values {
				coreSigils = append(coreSigils, sigils[v])
			}
		}
		for _, id := range []uint64{typeValue, typeValueMap, typeErrorDetail} {
			walk(schema.Named(id))
		}
	})
	return coreTypes, coreSigils
}

var (
	typeName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)
	methodName = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)
)

// pascal joins the words of s, each with its first letter upper case.
func pascal(s string) string {
	var b strings.Builder
	for _, w := range regexp.MustCompile(`[^A-Za-z0-9]+`).Split(s, -1) {
		if w == "" {
			continue
		}
		b.WriteString(strings.ToUpper(w[:1]) + w[1:])
	}
	return b.String()
}

func annotations(m map[string]any) (schema.Annotations, error) {
	out := schema.Annotations{}
	for k, v := range m {
		b, err := cbor.AppendValue(nil, v)
		if err != nil {
			return nil, fmt.Errorf("the annotation %s: %w", k, err)
		}
		out[k] = b
	}
	return out, nil
}

// compileFacet is a feature's facet: the struct Config, and its actions as
// the methods of the service Actions, with the library types they reach.
func compileFacet(name, version string, config *desc, methods []methodDesc) (*schema.Facet, error) {
	ct, cs := core()
	f := &schema.Facet{Name: name, Version: version, Annotations: schema.Annotations{}}
	for _, t := range ct {
		f.Types = append(f.Types, cloneType(t))
	}
	f.Sigils = append(f.Sigils, cs...)
	names := map[string]bool{}
	for _, t := range f.Types {
		names[t.Name] = true
	}
	ids := map[*desc]uint64{}
	nextType, nextSigil := uint64(firstOwn), uint64(firstOwn)
	named := func(d *desc, hint string) (uint64, string, error) {
		n := d.name
		if n == "" {
			n = hint
		}
		if !typeName.MatchString(n) {
			return 0, "", fmt.Errorf("%q is not a type name", n)
		}
		if names[n] {
			return 0, "", fmt.Errorf("facet %s: two types are named %s", name, n)
		}
		names[n] = true
		id := nextType
		nextType++
		ids[d] = id
		return id, n, nil
	}
	var ref func(d *desc, hint string) (schema.TypeRef, error)
	ref = func(d *desc, hint string) (schema.TypeRef, error) {
		switch d.kind {
		case "bool":
			return schema.Named(schema.TypeBool), nil
		case "int":
			return schema.Named(schema.TypeInt), nil
		case "float":
			return schema.Named(schema.TypeFloat64), nil
		case "string":
			return schema.Named(schema.TypeString), nil
		case "value":
			return schema.Named(typeValue), nil
		case "list":
			e, err := ref(d.of, hint+"Item")
			return schema.List(e), err
		case "map":
			e, err := ref(d.of, hint+"Value")
			return schema.MapOf(schema.Named(schema.TypeString), e), err
		case "optional":
			e, err := ref(d.of, hint)
			return schema.Optional(e), err
		}
		if id, ok := ids[d]; ok {
			return schema.Named(id), nil
		}
		id, tn, err := named(d, hint)
		if err != nil {
			return schema.TypeRef{}, err
		}
		switch d.kind {
		case "struct":
			td := schema.TypeDef{Kind: schema.KindStruct, ID: id, Name: tn, Annotations: schema.Annotations{}}
			for tag, fd := range d.fields {
				target, flags := fd.d, uint64(0)
				if target.kind == "optional" {
					target, flags = target.of, schema.FieldOptional
				}
				t, err := ref(target, tn+pascal(fd.name))
				if err != nil {
					return schema.TypeRef{}, err
				}
				a, err := annotations(fd.ann)
				if err != nil {
					return schema.TypeRef{}, err
				}
				td.Fields = append(td.Fields, schema.Field{Tag: uint64(tag), Name: fd.name, Type: t, Flags: flags, Annotations: a})
			}
			f.Types = append(f.Types, td)
		case "enum":
			td := schema.TypeDef{Kind: schema.KindEnum, ID: id, Name: tn, Annotations: schema.Annotations{}}
			for _, v := range d.values {
				f.Sigils = append(f.Sigils, schema.Sigil{ID: nextSigil, Name: tn + "." + v, Kind: schema.SigilEnumValue, Annotations: schema.Annotations{}})
				td.Values = append(td.Values, nextSigil)
				nextSigil++
			}
			f.Types = append(f.Types, td)
		default:
			return schema.TypeRef{}, fmt.Errorf("facet %s: no type %s", name, d.kind)
		}
		return schema.Named(id), nil
	}
	if _, err := ref(config, "Config"); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ms []schema.Method
	for i, m := range methods {
		if !methodName.MatchString(m.name) {
			return nil, fmt.Errorf("facet %s: %q is not a method name (lowerCamelCase)", name, m.name)
		}
		if seen[m.name] {
			return nil, fmt.Errorf("facet %s: method %s is declared twice", name, m.name)
		}
		seen[m.name] = true
		base := pascal(m.name)
		in, err := ref(m.input, base+"Input")
		if err != nil {
			return nil, err
		}
		out, err := ref(m.output, base+"Output")
		if err != nil {
			return nil, err
		}
		ann := map[string]any{"sparrow.level": m.level}
		if m.doc != "" {
			ann["doc"] = m.doc
		}
		for k, v := range m.ann {
			ann[k] = v
		}
		a, err := annotations(ann)
		if err != nil {
			return nil, err
		}
		switch {
		case m.bytes:
			out = schema.ByteStream()
		case m.stream:
			out = schema.Stream(out)
		}
		ms = append(ms, schema.Method{ID: uint64(i), Name: m.name, Input: in, Output: out, Errors: []uint64{}, Annotations: a})
	}
	if len(ms) > 0 {
		f.Services = []schema.Service{{ID: 0, Name: "Actions", Methods: ms, Annotations: schema.Annotations{}}}
	}
	index := f.TypeIndex()
	for i := range ms {
		if schema.NeedsEnd(ms[i].Input, index) {
			ms[i].Flags |= schema.MethodInputEnd
		}
		if schema.NeedsEnd(ms[i].Output, index) {
			ms[i].Flags |= schema.MethodOutputEnd
		}
	}
	c := f.Canonical()
	v := c.Clone()
	v.ID = schema.FirstFreeFacetID
	if err := v.Validate(); err != nil {
		return nil, fmt.Errorf("facet %s: %w", name, err)
	}
	return c, nil
}

func cloneType(t schema.TypeDef) schema.TypeDef {
	t.Fields = append([]schema.Field(nil), t.Fields...)
	t.Values = append([]uint64(nil), t.Values...)
	return t
}
