// Package conform helps a facet implement a Rookery interface: it derives
// the facet definition from the interface, binds handlers to it by method
// name, and checks in one line that a facet implements an interface, with
// Sparrow's own check (core 6.5).
package conform

import (
	"fmt"
	"maps"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"weak"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/viewsiface"
)

// Facet returns a facet definition that implements an interface: its
// types, services and sigils, the core error-detail types its errors carry,
// and implements set to the interface hash. An empty name means the
// interface's name. The facet ID is left 0 for the node to choose.
//
// The facet describes itself as Sparrow's renderers read it: each doc
// comment of the interface is the definition's sparrow.doc, and the facet's
// own title, icon, doc and category are those its tree writes, for each
// instance of the interface. A facet of the interface's own name also carries the views
// its tree authors, which name that facet's own calls (Titled gives an
// instance its own title).
func Facet(d *interfaces.Def, name string) *schema.Facet {
	iface := d.Interface()
	if name == "" {
		name = iface.Name
	}
	f := &schema.Facet{
		Name: name, Version: iface.Version,
		Types: iface.Types, Services: iface.Services, Sigils: iface.Sigils,
		Implements: d.Hash(), Retired: d.Retired(), Annotations: schema.Annotations{},
	}
	described, err := d.Described()
	if err != nil {
		panic(err)
	}
	if described != nil {
		for k, v := range described.Annotations {
			if name == d.Name || k == viewsiface.AnnotationTitle || k == viewsiface.AnnotationIcon || k == viewsiface.AnnotationDoc || k == viewsiface.AnnotationCategory {
				f.Annotations[k] = v
			}
		}
		describeFrom(f, described)
	} else if d.Title != "" {
		Titled(f, d.Title, "")
		f.Annotations[viewsiface.AnnotationDoc] = cbor.AppendText(nil, d.Summary)
	}
	ts, ss := interfaces.ErrorDetailTypes()
	for _, t := range ts {
		if f.Type(t.ID) == nil {
			f.Types = append(f.Types, t)
		}
	}
	for _, s := range ss {
		if f.Sigil(s.ID) == nil {
			f.Sigils = append(f.Sigils, s)
		}
	}
	describe(f)
	return f.Canonical()
}

// Titled gives a facet the title, and optionally the icon, of one instance of
// its interface, such as the name of the host whose facet it is, so that
// the facets of several hosts are told apart in any client's list
// (rookery.clients.views.instances_titled).
func Titled(f *schema.Facet, title, icon string) {
	if f.Annotations == nil {
		f.Annotations = schema.Annotations{}
	}
	f.Annotations[viewsiface.AnnotationTitle] = cbor.AppendText(nil, title)
	if icon != "" {
		f.Annotations[viewsiface.AnnotationIcon] = cbor.AppendText(nil, icon)
	}
}

// describeFrom gives each type, field, variant, service, method and sigil
// of f the descriptions its tree writes on the same definition, by id: its
// title, icon, constraints, role, tone, unit, media type and effect
// (rookery.clients.views.forms_from_types).
func describeFrom(f, tree *schema.Facet) {
	put := func(to *schema.Annotations, from schema.Annotations) {
		if len(from) == 0 {
			return
		}
		if *to == nil {
			*to = schema.Annotations{}
		}
		maps.Copy(*to, from)
	}
	for _, t := range tree.Types {
		ft := f.Type(t.ID)
		if ft == nil {
			continue
		}
		put(&ft.Annotations, t.Annotations)
		for _, x := range t.Fields {
			if fx := ft.Field(x.Tag); fx != nil {
				put(&fx.Annotations, x.Annotations)
			}
		}
	}
	for _, svc := range tree.Services {
		for i := range f.Services {
			if f.Services[i].ID != svc.ID {
				continue
			}
			for _, m := range svc.Methods {
				for j := range f.Services[i].Methods {
					if f.Services[i].Methods[j].ID == m.ID {
						put(&f.Services[i].Methods[j].Annotations, m.Annotations)
					}
				}
			}
		}
	}
	for _, s := range tree.Sigils {
		if fs := f.Sigil(s.ID); fs != nil {
			put(&fs.Annotations, s.Annotations)
		}
	}
}

// describe turns the doc comments the interfaces carry as `doc` into the
// description annotation renderers read, sparrow.doc.
func describe(f *schema.Facet) {
	move := func(a schema.Annotations) {
		if v, ok := a[interfaces.DocKey]; ok {
			delete(a, interfaces.DocKey)
			a[descriptionKey] = v
		}
	}
	for i := range f.Types {
		move(f.Types[i].Annotations)
		for j := range f.Types[i].Fields {
			move(f.Types[i].Fields[j].Annotations)
		}
	}
	for i := range f.Services {
		move(f.Services[i].Annotations)
		for j := range f.Services[i].Methods {
			move(f.Services[i].Methods[j].Annotations)
		}
	}
	for i := range f.Sigils {
		move(f.Sigils[i].Annotations)
	}
}

// descriptionKey is the annotation of a definition's description
// (sparrow.views.descriptions).
const descriptionKey = "sparrow.doc"

// Implements reports why a facet does not implement an interface: it must
// claim the interface's hash, and conform to it.
func Implements(f *schema.Facet, d *interfaces.Def) error {
	if err := d.Err(); err != nil {
		return err
	}
	if f.Implements == nil {
		return fmt.Errorf("conform: facet %q claims no interface; it should claim %s %x", f.Name, d.ID(), d.Hash())
	}
	if err := schema.VerifyImplements(f, d.Interface()); err != nil {
		return fmt.Errorf("conform: facet %q and %s: %w", f.Name, d.ID(), err)
	}
	return nil
}

// AssertImplements fails the test unless a facet implements an interface.
// The facet is a *schema.Facet, a schema.Facet or a *node.Facet. A
// *node.Facet that Bind built must also have a handler for every method
// the interface declares.
func AssertImplements(t testing.TB, facet any, d *interfaces.Def) {
	t.Helper()
	var f *schema.Facet
	switch v := facet.(type) {
	case *schema.Facet:
		f = v
	case schema.Facet:
		f = &v
	case *node.Facet:
		f = &v.Def
		if m := Unbound(v); len(m) > 0 {
			t.Fatalf("conform: facet %q declares methods of %s that have no handler: %s", v.Def.Name, d.ID(), strings.Join(m, ", "))
		}
	default:
		t.Fatalf("conform: %T is not a facet", facet)
		return
	}
	if err := Implements(f, d); err != nil {
		t.Fatal(err)
	}
}

// unbound holds, for each facet Bind built with methods left without a
// handler, those methods. Its keys are weak, so a facet that is dropped
// takes its entry with it.
var unbound sync.Map // weak.Pointer[node.Facet] -> []string

// Unbound returns the methods of a facet that Bind left without a
// handler, which answer unimplemented, as "Service.method".
func Unbound(f *node.Facet) []string {
	if v, ok := unbound.Load(weak.Make(f)); ok {
		return append([]string(nil), v.([]string)...)
	}
	return nil
}

// Bind builds a node facet that implements an interface, with handlers by
// method name, "Service.method". Methods without a handler answer
// unimplemented, and AssertImplements reports them. A name the interface
// does not have is an error.
//
// Sparrow's node.FacetBuilder assigns type IDs itself and cannot start from
// an interface, so Bind registers the handlers by method ID on a stand-in
// facet and then replaces its definition with Facet(d, name).
func Bind(d *interfaces.Def, name string, handlers map[string]session.Handler) (*node.Facet, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	return BindDef(d, Facet(d, name), handlers)
}

// BindDef is Bind for a facet definition that implements d and adds
// types and methods of its own, such as a provisioner's createMachine:
// handlers may name any method of def.
func BindDef(d *interfaces.Def, def *schema.Facet, handlers map[string]session.Handler) (*node.Facet, error) {
	if err := Implements(def, d); err != nil {
		return nil, err
	}
	ids := map[string]uint64{}
	for _, s := range def.Services {
		for _, m := range s.Methods {
			ids[s.Name+"."+m.Name] = m.ID
		}
	}
	var unknown []string
	for n := range handlers {
		if _, ok := ids[n]; !ok {
			unknown = append(unknown, n)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("conform: %s has no method %s", d.ID(), strings.Join(unknown, ", "))
	}
	b := node.NewFacet(def.Name, def.Version)
	svc := b.Service("bind")
	names := make([]string, 0, len(handlers))
	for n := range handlers {
		names = append(names, n)
	}
	sort.Strings(names)
	t := sval.New(def)
	for _, n := range names {
		svc.RawMethod(n, schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit), Detailed(t, handlers[n]), node.MethodID(ids[n]))
	}
	nf, err := b.Build()
	if err != nil {
		return nil, err
	}
	nf.Def = *def
	// The node lists the document in sparrow.interfaceDocuments, so the
	// hub can check the facet's claim without holding it.
	nf.Interface = d.Interface()
	if m := Missing(d, handlers); len(m) > 0 {
		key := weak.Make(nf)
		unbound.Store(key, m)
		runtime.AddCleanup(nf, func(k weak.Pointer[node.Facet]) { unbound.Delete(k) }, key)
	}
	return nf, nil
}

// Missing returns the methods of an interface that have no handler, as
// "Service.method", in the interface's order.
func Missing(d *interfaces.Def, handlers map[string]session.Handler) []string {
	var out []string
	for _, s := range d.Interface().Services {
		for _, m := range s.Methods {
			if _, ok := handlers[s.Name+"."+m.Name]; !ok {
				out = append(out, s.Name+"."+m.Name)
			}
		}
	}
	return out
}
