package interfaces_test

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// A person who opens the main view of a facet can do everything the facet offers that a view can draw
// (rookery.clients.views.every_method_reachable): each method a client draws is named by the main view or by a
// view that can be reached from it by links, authored or derived, and an authored main view asks for what it
// leaves out with its rest.

// allowed is a caller who may call every method.
func allowed(*schema.Method) bool { return true }

// walk calls f for each element of es and of the elements it holds.
func walkElements(es []viewsiface.Element, f func(*viewsiface.Element)) {
	for i := range es {
		e := &es[i]
		f(e)
		switch e.Tag {
		case viewsiface.ElementShow:
			walkDisplay(e.Show.Display, f)
		case viewsiface.ElementForm:
			walkForm(&e.Form, f)
		case viewsiface.ElementAction:
			walkDisplay(e.Action.Result, f)
		case viewsiface.ElementSection:
			walkElements(e.Section.Body, f)
		case viewsiface.ElementTabs:
			for _, s := range e.Tabs {
				walkElements(s.Body, f)
			}
		case viewsiface.ElementCollection:
			walkCollection(&e.Collection, f)
		case viewsiface.ElementRecord:
			walkElements(e.Record.Actions, f)
		case viewsiface.ElementContent:
			walkElements(e.Content.Actions, f)
		case viewsiface.ElementEmbed:
			walkElements(e.Embed.Fallback, f)
		}
	}
}

func walkDisplay(d *viewsiface.Display, f func(*viewsiface.Element)) {
	if d != nil {
		walkElements(d.Each, f)
	}
}

func walkForm(x *viewsiface.Form, f func(*viewsiface.Element)) {
	walkDisplay(x.Result, f)
	for _, fd := range x.Fields {
		if fd.Options != nil {
			walkCollection(fd.Options, f)
		}
	}
}

func walkCollection(c *viewsiface.Collection, f func(*viewsiface.Element)) {
	walkElements(c.Actions, f)
	if c.Add != nil {
		walkForm(c.Add, f)
	}
	for _, fd := range c.Filters {
		if fd.Options != nil {
			walkCollection(fd.Options, f)
		}
	}
}

// reached is what a person can get to from the main view of one facet.
type reached struct {
	views   []string        // the views reached, as links name them
	methods map[string]bool // the methods the views name, by service.method
}

// facetViews draws the views of a facet as a hub serves them to a caller who may do everything.
type facetViews struct {
	f        *schema.Facet
	authored map[string]cbor.Raw
	derived  map[string]bool // the names of the views the hub derives for its things
}

func newFacetViews(t *testing.T, d *interfaces.Def) *facetViews {
	t.Helper()
	f := conform.Facet(d, "")
	raws := viewsiface.Authored(f.Annotations)
	fv := &facetViews{f: f, authored: raws, derived: map[string]bool{}}
	for _, n := range viewsiface.ThingViews(f, allowed) {
		fv.derived[n] = true
	}
	return fv
}

// view is what a caller gets for a link's view name: the authored view, served; else the one the hub derives.
func (fv *facetViews) view(name string) *viewsiface.View {
	if raw, ok := fv.authored[name]; ok {
		v, err := viewsiface.Decode(raw)
		if err != nil {
			return nil
		}
		return viewsiface.Served(fv.f, v, allowed)
	}
	if name == "" {
		names := make([]string, 0, len(fv.authored))
		for n := range fv.authored {
			names = append(names, n)
		}
		return viewsiface.Derive(fv.f, names, allowed)
	}
	if fv.derived[name] {
		return viewsiface.DeriveThing(fv.f, name, allowed)
	}
	return nil
}

// methodName is a method as service.method.
func (fv *facetViews) methodName(id uint64) string {
	for _, s := range fv.f.Services {
		for _, m := range s.Methods {
			if m.ID == id {
				return s.Name + "." + m.Name
			}
		}
	}
	return fmt.Sprint(id)
}

// reach follows the links of the main view, as far as they stay in the facet.
func (fv *facetViews) reach(t *testing.T) reached {
	t.Helper()
	out := reached{methods: map[string]bool{}}
	seen := map[string]bool{}
	queue := []string{""}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		v := fv.view(name)
		if v == nil {
			t.Errorf("a link opens the view %q, which neither the facet authors nor the hub derives", name)
			continue
		}
		out.views = append(out.views, name)
		visit := func(e *viewsiface.Element) {
			var calls []*viewsiface.Call
			var links []*viewsiface.ViewLink
			switch e.Tag {
			case viewsiface.ElementShow:
				calls = append(calls, e.Show.Call)
			case viewsiface.ElementForm:
				calls = append(calls, &e.Form.Call, e.Form.Load)
				links = append(links, e.Form.Then)
				for _, fd := range e.Form.Fields {
					if fd.Options != nil {
						calls = append(calls, fd.Options.Call)
						links = append(links, fd.Options.Open)
					}
				}
			case viewsiface.ElementAction:
				calls = append(calls, &e.Action.Call)
				links = append(links, e.Action.Then)
			case viewsiface.ElementLink:
				links = append(links, &e.Link)
			case viewsiface.ElementCollection:
				calls = append(calls, e.Collection.Call)
				links = append(links, e.Collection.Open)
				if e.Collection.Add != nil {
					calls = append(calls, &e.Collection.Add.Call, e.Collection.Add.Load)
					links = append(links, e.Collection.Add.Then)
				}
				for _, fd := range e.Collection.Filters {
					if fd.Options != nil {
						calls = append(calls, fd.Options.Call)
						links = append(links, fd.Options.Open)
					}
				}
			case viewsiface.ElementRecord:
				calls = append(calls, e.Record.Call)
			case viewsiface.ElementContent:
				calls = append(calls, e.Content.Call)
			case viewsiface.ElementMetric:
				calls = append(calls, e.Metric.Call)
			}
			for _, c := range calls {
				if c != nil {
					out.methods[fv.methodName(c.Method)] = true
				}
			}
			for _, l := range links {
				if l != nil && l.Facet == nil {
					queue = append(queue, l.View)
				}
			}
		}
		walkElements(v.Actions, visit)
		walkElements(v.Body, visit)
	}
	sort.Strings(out.views)
	return out
}

// itemOf is what a reference on a list's field names: the type of its items, through optionals.
func itemOf(r schema.TypeRef) schema.TypeRef {
	for r.Kind == schema.RefOptional {
		r = *r.Elem
	}
	if r.Kind == schema.RefList {
		return *r.Elem
	}
	return r
}

// builtinOf is the built-in type a type settles to, through aliases and optionals: its TypeId.
func builtinOf(f *schema.Facet, r schema.TypeRef) uint64 {
	for {
		switch {
		case r.Kind == schema.RefOptional:
			r = *r.Elem
		case r.Kind == schema.RefNamed && f.Type(r.ID) != nil && f.Type(r.ID).Kind == schema.KindAlias:
			r = f.Type(r.ID).Target
		default:
			return r.ID
		}
	}
}

// target finds the view of a facet that a link or a reference names, and the type it takes (0 for none).
func target(t *testing.T, where, facet, view string) (input uint64, f *schema.Facet, ok bool) {
	t.Helper()
	var def *interfaces.Def
	for _, d := range interfaces.All() {
		if d.Name == facet {
			def = d
		}
	}
	if def == nil {
		t.Errorf("%s: names the facet %q, which Rookery has no interface of", where, facet)
		return 0, nil, false
	}
	fv := newFacetViews(t, def)
	v := fv.view(view)
	if v == nil {
		t.Errorf("%s: names the view %q of %s, which the facet neither authors nor derives", where, view, facet)
		return 0, nil, false
	}
	return v.Input, fv.f, true
}

// checkCrossLink checks a link to another facet's view: the facet exists, so does the view, and the view takes
// the one key the link sets, or none when the link sets none.
func checkCrossLink(t *testing.T, where string, l crossLink) {
	t.Helper()
	if l.facet == "" { // a facet the view names at run time, such as the facet of a host
		if l.view != "" || l.has {
			t.Errorf("%s: a link to a facet named at run time opens its main view with no input", where)
		}
		return
	}
	if l.facet == "rookery.featureconfig" { // made at run time from the installed plugins' features
		if l.view != "" || l.has {
			t.Errorf("%s: a link to %s opens its main view with no input", where, l.facet)
		}
		return
	}
	input, f, ok := target(t, where, l.facet, l.view)
	if !ok {
		return
	}
	switch {
	case l.has && input == 0:
		t.Errorf("%s: sets an input of the view %q of %s, which takes none", where, l.view, l.facet)
	case !l.has && input != 0:
		t.Errorf("%s: opens the view %q of %s with no input, which it takes", where, l.view, l.facet)
	case l.has && builtinOf(f, schema.Named(input)) != l.key:
		t.Errorf("%s: sets the view %q of %s, which takes %s, from another type of key", where, l.view, l.facet, f.Type(input).Name)
	}
}

// Each reference leads to a view that takes the key and lists what a person may choose from
// (sparrow.views.descriptions.references).
func TestReferencesLeadToViews(t *testing.T) {
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		types := map[uint64]*schema.TypeDef{}
		for i := range f.Types {
			types[f.Types[i].ID] = &f.Types[i]
		}
		check := func(what string, ref *viewsiface.Ref, carrier schema.TypeRef) {
			where := d.Name + " " + what
			input, tf, ok := target(t, where, ref.Facet, ref.View)
			if !ok {
				return
			}
			if input == 0 {
				t.Errorf("%s: the view %q of %s takes no key", where, ref.View, ref.Facet)
			} else if builtinOf(tf, schema.Named(input)) != builtinOf(f, carrier) {
				t.Errorf("%s: the key is not the type the view %q of %s takes", where, ref.View, ref.Facet)
			}
			// What a person may choose from: the first collection of the facet's main view that opens the view.
			var def *interfaces.Def
			for _, x := range interfaces.All() {
				if x.Name == ref.Facet {
					def = x
				}
			}
			fv := newFacetViews(t, def)
			var offers *viewsiface.Collection
			walkElements(fv.view("").Body, func(e *viewsiface.Element) {
				if e.Tag == viewsiface.ElementCollection && offers == nil && e.Collection.Open != nil &&
					e.Collection.Open.View == ref.View && e.Collection.Open.Facet == nil {
					offers = &e.Collection
				}
			})
			if offers == nil {
				t.Errorf("%s: the main view of %s has no collection whose entries open %q, so no key can be chosen", where, ref.Facet, ref.View)
			} else if offers.Call != nil && needsInput(tf, offers.Call) {
				t.Errorf("%s: the collection of %s that opens %q needs a filter first", where, ref.Facet, ref.View)
			}
		}
		for i := range f.Types {
			td := &f.Types[i]
			switch td.Kind {
			case schema.KindAlias:
				for _, r := range viewsiface.RefsOf(td.Annotations) {
					check("alias "+td.Name, &r, schema.Named(td.ID))
				}
			case schema.KindStruct:
				for i := range td.Fields {
					fl := &td.Fields[i]
					for _, r := range viewsiface.FieldRefs(types, fl) {
						check(td.Name+"."+fl.Name, &r, itemOf(fl.Type))
					}
				}
			}
		}
	}
}

// needsInput reports whether a call can't be made until a person fills in a part of its input: a required part
// that is no list, no map and no part the call sets.
func needsInput(f *schema.Facet, c *viewsiface.Call) bool {
	m, _ := f.Method(c.Method)
	if m == nil {
		return false
	}
	in := m.Input
	for in.Kind == schema.RefNamed && f.Type(in.ID) != nil && f.Type(in.ID).Kind == schema.KindAlias {
		in = f.Type(in.ID).Target
	}
	td := f.Type(in.ID)
	if td == nil || td.Kind != schema.KindStruct {
		return in.Kind == schema.RefNamed && in.ID != schema.TypeUnit
	}
	set := map[uint64]bool{}
	for _, a := range c.Set {
		if len(a.To) > 0 {
			set[a.To[0]] = true
		}
	}
	for _, fl := range td.Fields {
		if fl.Removed() || set[fl.Tag] || fl.Optional() {
			continue
		}
		if fl.Type.Kind == schema.RefList || fl.Type.Kind == schema.RefMap {
			continue
		}
		return true
	}
	return false
}

// reachedFacets are the facets whose views must lead to every method a client draws.
func reachedFacets() []*interfaces.Def {
	return []*interfaces.Def{
		interfaces.Host, interfaces.Hosts, interfaces.Machines, interfaces.Provisioners, interfaces.Provisioner,
		interfaces.Profiles, interfaces.Feature, interfaces.Plugins, interfaces.Catalogue, interfaces.Packages,
		interfaces.Services, interfaces.Apps, interfaces.Jobs, interfaces.Server, interfaces.Release,
		interfaces.Local, interfaces.Storage,
	}
}

// undrawn are the methods a client cannot draw, by facet, and why: each is a stream that goes both ways.
var undrawn = map[string][]string{
	"rookery.host": {
		"Sessions.attach", // a terminal's two streams: the terminal asset draws them
	},
}

// notOffered are the methods a client draws as a form that no view offers, by facet, and why.
var notOffered = map[string][]string{
	"rookery.machines": {
		"Machines.connect", // a stream to an endpoint of a machine: the command line and the VS Code module carry its bytes, a form cannot
	},
}

// drawnBy is the methods a client draws for a facet, by service.method: those of the derived main view and of the
// views the hub derives for its things.
func drawnBy(t *testing.T, fv *facetViews) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	visit := func(e *viewsiface.Element) {
		var calls []*viewsiface.Call
		switch e.Tag {
		case viewsiface.ElementShow:
			calls = append(calls, e.Show.Call)
		case viewsiface.ElementForm:
			calls = append(calls, &e.Form.Call, e.Form.Load)
		case viewsiface.ElementAction:
			calls = append(calls, &e.Action.Call)
		case viewsiface.ElementCollection:
			calls = append(calls, e.Collection.Call)
			if e.Collection.Add != nil {
				calls = append(calls, &e.Collection.Add.Call)
			}
		case viewsiface.ElementRecord:
			calls = append(calls, e.Record.Call)
		}
		for _, c := range calls {
			if c != nil {
				out[fv.methodName(c.Method)] = true
			}
		}
	}
	main := viewsiface.Derive(fv.f, nil, allowed)
	walkElements(main.Body, visit)
	for _, n := range viewsiface.ThingViews(fv.f, allowed) {
		v := viewsiface.DeriveThing(fv.f, n, allowed)
		walkElements(v.Actions, visit)
		walkElements(v.Body, visit)
	}
	return out
}

func TestEveryDrawnMethodIsReachable(t *testing.T) {
	for _, d := range reachedFacets() {
		t.Run(d.Name, func(t *testing.T) {
			fv := newFacetViews(t, d)
			reach := fv.reach(t)
			drawn := drawnBy(t, fv)
			var missing []string
			for m := range drawn {
				if !reach.methods[m] && !slices.Contains(notOffered[d.Name], m) {
					missing = append(missing, m)
				}
			}
			sort.Strings(missing)
			for _, m := range notOffered[d.Name] {
				if reach.methods[m] {
					t.Errorf("%s offers %s, which this test lists as not offered", d.Name, m)
				}
			}
			if len(missing) > 0 {
				t.Errorf("no view of %s that its main view leads to names %s", d.Name, strings.Join(missing, ", "))
			}
			// Every view the facet authors can be reached.
			for n := range fv.authored {
				if !slices.Contains(reach.views, n) && !crossTargets()[d.Name+" "+n] {
					t.Errorf("the view %q of %s is linked from no view that its main view leads to, nor from another facet's", n, d.Name)
				}
			}
			// What a client cannot draw is what this file says, no more and no less.
			var left []string
			for _, s := range fv.f.Services {
				for _, m := range s.Methods {
					if name := s.Name + "." + m.Name; !drawn[name] {
						left = append(left, name)
					}
				}
			}
			sort.Strings(left)
			want := slices.Clone(undrawn[d.Name])
			sort.Strings(want)
			if !slices.Equal(left, want) {
				t.Errorf("%s has the methods no client draws\n  %q\nwant\n  %q", d.Name, left, want)
			}
		})
	}
}

// crossTargets are the views, as "facet view", that a view of another facet links to.
var crossTargets = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, a := range authoredFacets() {
		for _, raw := range viewsiface.Authored(conform.Facet(a.def, "").Annotations) {
			v, err := viewsiface.Decode(raw)
			if err != nil {
				continue
			}
			visit := func(e *viewsiface.Element) {
				var links []*viewsiface.ViewLink
				switch e.Tag {
				case viewsiface.ElementLink:
					links = append(links, &e.Link)
				case viewsiface.ElementAction:
					links = append(links, e.Action.Then)
				case viewsiface.ElementForm:
					links = append(links, e.Form.Then)
				case viewsiface.ElementCollection:
					links = append(links, e.Collection.Open)
				}
				for _, l := range links {
					if l != nil && l.Facet != nil && l.Facet.Tag == viewsiface.SourceValue {
						out[l.Facet.Value.Text+" "+l.View] = true
					}
				}
			}
			walkElements(v.Actions, visit)
			walkElements(v.Body, visit)
		}
	}
	return out
})
