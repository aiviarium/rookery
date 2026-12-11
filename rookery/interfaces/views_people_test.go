package interfaces_test

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// The views of the people, access and platform facets, checked as values
// (rookery.clients.views.views_tested_as_values): each facet authors a main
// view and the views of its things; every link and reference leads to a view
// that exists and takes what the link gives; every method a derived view
// would draw can be reached from the main view, as the hub serves it to a
// caller who may use the facet and to one who may manage it; and a
// destructive command asks before it is made.

// platformViews is each of these facets' authored views, with the name of
// the type each takes as its input ("" for none).
var platformViews = map[string]map[string]string{
	"rookery.users":     {"": "", "user": "Principal"},
	"rookery.groups":    {"": "", "group": "Principal", "principal": "Principal"},
	"rookery.access":    {"": "", "resource": "Uri", "give": "Principal"},
	"rookery.accounts":  {"": ""},
	"rookery.secrets":   {"": ""},
	"rookery.settings":  {"": "", "namespace": "SettingsQuery", "setting": "SettingKey"},
	"rookery.audit":     {"": ""},
	"rookery.notify":    {"": ""},
	"rookery.spaces":    {"": "", "space": "SpaceId"},
	"rookery.documents": {"": "", "of": "Uri", "document": "DocumentId"},
	"rookery.messages":  {"": "", "new-channel": "SpaceId", "conversation": "ConversationId", "message": "MessageId", "thread": "MessageQuery"},
	"rookery.entities":  {"": ""},
	"rookery.blobs":     {"": "", "blob": "BlobId"},
	"rookery.events":    {"": ""},
	"rookery.data":      {"": "", "rows": "CollectionRef"},
}

// platformFacets are the interfaces those facets implement, by name.
func platformFacets() map[string]*interfaces.Def {
	out := map[string]*interfaces.Def{}
	for _, d := range interfaces.All() {
		if _, ok := platformViews[d.Name]; ok {
			out[d.Name] = d
		}
	}
	return out
}

// callerAt says which methods a caller of a level may call: those that need
// no more than the level.
func callerAt(level string) func(*schema.Method) bool {
	return func(m *schema.Method) bool {
		need := ""
		if raw, ok := m.Annotations[interfaces.LevelKey]; ok {
			v, _ := cbor.Decode(raw, cbor.Options{})
			need, _ = v.(string)
		}
		return level == "manage" || need != "manage"
	}
}

// authoredOf decodes the views a facet's annotation holds.
func authoredOf(t *testing.T, f *schema.Facet) map[string]*viewsiface.View {
	t.Helper()
	out := map[string]*viewsiface.View{}
	for name, raw := range viewsiface.Authored(f.Annotations) {
		v, err := viewsiface.Decode(raw)
		if err != nil {
			t.Fatalf("%s's view %q: %v", f.Name, name, err)
		}
		out[name] = v
	}
	return out
}

// walk calls the functions for what a view's elements hold: the calls they
// make, the links they lead through, and the commands they offer.
type walk struct {
	call    func(c viewsiface.Call)
	link    func(l viewsiface.ViewLink)
	command func(c viewsiface.Call, intent viewsiface.Intent, confirm string, label string)
	coll    func(c viewsiface.Collection)
}

func (w *walk) call_(c *viewsiface.Call) {
	if c != nil && w.call != nil {
		w.call(*c)
	}
}

func (w *walk) display(d *viewsiface.Display) {
	if d != nil {
		w.elements(d.Each)
	}
}

func (w *walk) action(a viewsiface.Action) {
	w.call_(&a.Call)
	if w.command != nil {
		w.command(a.Call, a.Intent, a.Confirm, a.Label)
	}
	w.display(a.Result)
	if a.Then != nil {
		w.link_(*a.Then)
	}
}

func (w *walk) link_(l viewsiface.ViewLink) {
	if w.link != nil {
		w.link(l)
	}
}

func (w *walk) collection(c viewsiface.Collection) {
	if w.coll != nil {
		w.coll(c)
	}
	w.call_(c.Call)
	if c.Open != nil {
		w.link_(*c.Open)
	}
	w.elements(c.Actions)
	if c.Add != nil {
		w.elements([]viewsiface.Element{{Tag: viewsiface.ElementForm, Form: *c.Add}})
	}
	for _, f := range c.Filters {
		if f.Options != nil {
			w.collection(*f.Options)
		}
	}
}

func (w *walk) elements(es []viewsiface.Element) {
	for _, e := range es {
		switch e.Tag {
		case viewsiface.ElementShow:
			w.call_(e.Show.Call)
			w.display(e.Show.Display)
		case viewsiface.ElementForm:
			w.action(e.Form.Action)
			w.call_(e.Form.Load)
			for _, f := range e.Form.Fields {
				if f.Options != nil {
					w.collection(*f.Options)
				}
			}
		case viewsiface.ElementAction:
			w.action(e.Action)
		case viewsiface.ElementLink:
			w.link_(e.Link)
		case viewsiface.ElementSection:
			w.elements(e.Section.Body)
		case viewsiface.ElementTabs:
			for _, s := range e.Tabs {
				w.elements(s.Body)
			}
		case viewsiface.ElementCollection:
			w.collection(e.Collection)
		case viewsiface.ElementRecord:
			w.call_(e.Record.Call)
			w.elements(e.Record.Actions)
		case viewsiface.ElementContent:
			w.call_(e.Content.Call)
			w.elements(e.Content.Actions)
		case viewsiface.ElementMetric:
			w.call_(e.Metric.Call)
		}
	}
}

func (w *walk) view(v *viewsiface.View) {
	w.elements(v.Actions)
	w.elements(v.Body)
}

// the types of a facet by id.
func typesOf(f *schema.Facet) map[uint64]*schema.TypeDef {
	out := map[uint64]*schema.TypeDef{}
	for i := range f.Types {
		out[f.Types[i].ID] = &f.Types[i]
	}
	return out
}

// builtin is the built-in type a reference is after its aliases and
// optionals, or 0 for any other.
func builtin(types map[uint64]*schema.TypeDef, r schema.TypeRef) uint64 {
	for i := 0; i < 16; i++ {
		switch {
		case r.Kind == schema.RefOptional:
			r = *r.Elem
		case r.Kind == schema.RefNamed && types[r.ID] != nil && types[r.ID].Kind == schema.KindAlias:
			r = types[r.ID].Target
		case r.Kind == schema.RefNamed && types[r.ID] == nil:
			return r.ID
		default:
			return 0
		}
	}
	return 0
}

func TestPlatformViewsAreAuthored(t *testing.T) {
	for name, want := range platformViews {
		def := platformFacets()[name]
		if def == nil {
			t.Errorf("%s is no interface", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			f := conform.Facet(def, "")
			got := authoredOf(t, f)
			var names, wantNames []string
			for n := range got {
				names = append(names, n)
			}
			for n := range want {
				wantNames = append(wantNames, n)
			}
			sort.Strings(names)
			sort.Strings(wantNames)
			if !slices.Equal(names, wantNames) {
				t.Fatalf("%s authors the views %q, want %q", name, names, wantNames)
			}
			types := typesOf(f)
			for n, v := range got {
				in := ""
				if v.Input != 0 {
					in = types[v.Input].Name
				}
				if in != want[n] {
					t.Errorf("view %q takes %q, want %q", n, in, want[n])
				}
				if v.Title == "" {
					t.Errorf("view %q has no title", n)
				}
			}
			main := got[""]
			if main.Summary == "" || main.Rest != "More" {
				t.Errorf("the main view has the summary %q and the rest %q: it says what it is for, and leaves no method unreachable", main.Summary, main.Rest)
			}
		})
	}
}

// platformCross is a link to a view of another facet: the facet and the view it
// names, as text where it is written so, and the built-in type of the key it
// opens the view with, 0 where it opens it with none.
type platformCross struct {
	facet, view string
	key         uint64
}

// platformCrossOf reads a link to another facet's view: the type of the one value
// it sets the view's input from.
func (c *checker) platformCrossOf(l viewsiface.ViewLink, input, item *schema.TypeRef) platformCross {
	out := platformCross{view: l.View}
	if l.Facet.Tag == viewsiface.SourceValue && l.Facet.Value.Tag == viewsiface.LiteralText {
		out.facet = l.Facet.Value.Text
	}
	if l.Input == nil {
		return out
	}
	for _, a := range l.Input.Set {
		from := item
		if a.From.Tag == viewsiface.SourceInput {
			from = input
		}
		switch {
		case a.From.Tag == viewsiface.SourceValue:
			out.key = schema.TypeString
		case from == nil:
			c.t.Fatalf("view %q has a link with a value at hand where there is none", c.view)
		default:
			out.key = builtin(typesOf(c.f), c.follow(*from, a.From.Path, "a link's key"))
		}
	}
	return out
}

// Every link of an authored view opens a view that exists, with the input
// that view takes, and every reference a key carries leads to a view of the
// facet it names (sparrow.views.model.view_inputs,
// sparrow.views.descriptions.references).
func TestPlatformViewLinksLeadSomewhere(t *testing.T) {
	facets := map[string]*schema.Facet{}
	views := map[string]map[string]*viewsiface.View{}
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		facets[d.Name] = f
		views[d.Name] = authoredOf(t, f)
	}
	// target checks that a facet authors a view that takes a key of a
	// built-in type.
	target := func(what, facet, view string, key uint64) {
		t.Helper()
		f := facets[facet]
		if f == nil {
			t.Errorf("%s names the facet %q, which Rookery does not publish", what, facet)
			return
		}
		v := views[facet][view]
		switch {
		case v == nil && view == "":
			t.Errorf("%s opens the main view of %s, which it does not author", what, facet)
		case v == nil:
			t.Errorf("%s opens the view %q of %s, which it does not author", what, view, facet)
		case v.Input == 0 && key != 0:
			t.Errorf("%s opens the view %q of %s with a key, and it takes none", what, view, facet)
		case v.Input != 0 && builtin(typesOf(f), schema.Named(v.Input)) != key:
			t.Errorf("%s opens the view %q of %s with a value of the built-in type %d, and it takes one of %d", what, view, facet, key, builtin(typesOf(f), schema.Named(v.Input)))
		}
	}
	for _, d := range platformFacets() {
		f := facets[d.Name]
		for _, name := range slices.Sorted(maps.Keys(views[d.Name])) {
			v := views[d.Name][name]
			c := &checker{t: t, f: f, view: name, links: map[string]string{}}
			var input *schema.TypeRef
			if v.Input != 0 {
				r := schema.Named(v.Input)
				input = &r
			}
			c.elements(v.Body, input, nil)
			c.elements(v.Actions, input, nil)
			for to, in := range c.links {
				own := views[d.Name][to]
				switch {
				case own == nil:
					t.Errorf("%s's view %q links to its own view %q, which it does not author", d.Name, name, to)
				case own.Input != 0 && in != typesOf(f)[own.Input].Name || own.Input == 0 && in != "":
					t.Errorf("%s's view %q links to %q with %q, which takes %d", d.Name, name, to, in, own.Input)
				}
			}
			for _, x := range c.platformCrossed {
				if x.facet == "" {
					continue
				}
				target(fmt.Sprintf("%s's view %q links to %s and", d.Name, name, x.facet), x.facet, x.view, x.key)
			}
		}
	}
	// A reference names a facet and a view that exist. A type's alias takes the
	// view's own key; a field offers the things of the facet's main view that
	// open the view, and takes their key, so it may be a principal where the
	// view takes an id as long as nothing draws it (sparrow.views.rendering
	// .calls.key_options, sparrow.views.descriptions.references).
	for _, d := range platformFacets() {
		f := facets[d.Name]
		types := typesOf(f)
		shown := shownTypes(f)
		for _, td := range f.Types {
			for _, r := range viewsiface.RefsOf(td.Annotations) {
				if td.Kind == schema.KindAlias {
					target(d.Name+"'s "+td.Name+" refers to "+r.Facet+" "+r.View+" and", r.Facet, r.View, builtin(types, schema.Named(td.ID)))
				}
			}
			for _, fl := range td.Fields {
				for _, r := range viewsiface.RefsOf(fl.Annotations) {
					what := d.Name + "'s " + td.Name + "." + fl.Name + " refers to " + r.Facet + " " + r.View
					key, ok := pickerKey(t, facets[r.Facet], views[r.Facet][""], r.View)
					switch {
					case !ok:
						t.Errorf("%s, and the main view of %s has no collection that opens it to pick from", what, r.Facet)
					case key != 0 && key != builtin(types, itemOf(fl.Type)):
						t.Errorf("%s, and the things it offers are keyed by the built-in type %d, not %d", what, key, builtin(types, itemOf(fl.Type)))
					}
					if shown[td.ID] {
						target(what+" and", r.Facet, r.View, builtin(types, itemOf(fl.Type)))
					} else if views[r.Facet][r.View] == nil {
						t.Errorf("%s, which it does not author", what)
					}
				}
			}
		}
	}
}

// shownTypes are the types a method of the facet answers with, and those they
// hold: the ones whose values a renderer draws.
func shownTypes(f *schema.Facet) map[uint64]bool {
	out := map[uint64]bool{}
	var add func(r schema.TypeRef)
	add = func(r schema.TypeRef) {
		if r.Elem != nil {
			add(*r.Elem)
		}
		if r.Key != nil {
			add(*r.Key)
		}
		if r.Kind != schema.RefNamed || out[r.ID] {
			return
		}
		out[r.ID] = true
		if td := f.Type(r.ID); td != nil {
			add(td.Target)
			for _, fl := range td.Fields {
				add(fl.Type)
			}
		}
	}
	for _, s := range f.Services {
		for _, m := range s.Methods {
			add(m.Output)
		}
	}
	return out
}

// pickerKey is the built-in type of the key of the things a facet offers
// where a reference to its view is entered: of the first collection of its
// main view that opens the view, 0 where it does not name a key, and whether
// there is one.
func pickerKey(t *testing.T, f *schema.Facet, main *viewsiface.View, view string) (uint64, bool) {
	t.Helper()
	if f == nil || main == nil {
		return 0, false
	}
	var found *viewsiface.Collection
	w := walk{coll: func(c viewsiface.Collection) {
		if found == nil && c.Open != nil && c.Open.Facet == nil && c.Open.View == view {
			found = &c
		}
	}}
	w.elements(main.Body)
	if found == nil {
		return 0, false
	}
	if found.Key == nil || found.Call == nil {
		return 0, true
	}
	c := &checker{t: t, f: f, view: ""}
	thing := c.settle(c.follow(c.call(*found.Call, nil, nil).Output, found.Path, "a picker"))
	if thing.Kind == schema.RefList {
		thing = *thing.Elem
	}
	return builtin(typesOf(f), c.follow(thing, found.Key, "a picker's key")), true
}

// reachable is every method the views a caller is served lead to from the
// main view: its elements, those it links to in the same facet, and, where
// the facet derives the view of a thing, that view's.
func reachable(t *testing.T, f *schema.Facet, level string) map[uint64]bool {
	t.Helper()
	allowed := callerAt(level)
	authored := authoredOf(t, f)
	things := map[string]bool{}
	for _, n := range viewsiface.ThingViews(f, allowed) {
		things[n] = true
	}
	out := map[uint64]bool{}
	seen := map[string]bool{}
	var open func(name string)
	open = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		var v *viewsiface.View
		switch a := authored[name]; {
		case a != nil:
			v = viewsiface.Served(f, a, allowed)
		case name != "" && things[name]:
			v = viewsiface.DeriveThing(f, name, allowed)
		case name == "":
			v = viewsiface.Derive(f, slices.Sorted(maps.Keys(authored)), allowed)
		}
		if v == nil {
			return
		}
		w := walk{call: func(c viewsiface.Call) { out[c.Method] = true }}
		w.link = func(l viewsiface.ViewLink) {
			if l.Facet == nil {
				open(l.View)
			}
		}
		w.view(v)
	}
	open("")
	return out
}

// drawn is every method a derived view of the facet has an element for, for a
// caller of a level: those of the main view and those of each thing's view.
func drawn(f *schema.Facet, level string) map[uint64]bool {
	allowed := callerAt(level)
	out := map[uint64]bool{}
	w := walk{call: func(c viewsiface.Call) { out[c.Method] = true }}
	w.view(viewsiface.Derive(f, nil, allowed))
	for _, n := range viewsiface.ThingViews(f, allowed) {
		w.view(viewsiface.DeriveThing(f, n, allowed))
	}
	return out
}

func TestPlatformViewsReachEveryMethod(t *testing.T) {
	for _, d := range platformFacets() {
		for _, level := range []string{"use", "manage"} {
			t.Run(d.Name+" "+level, func(t *testing.T) {
				f := conform.Facet(d, "")
				have := reachable(t, f, level)
				var missing []string
				for id := range drawn(f, level) {
					if !have[id] {
						m, _ := f.Method(id)
						missing = append(missing, m.Name)
					}
				}
				sort.Strings(missing)
				if len(missing) > 0 {
					t.Errorf("a caller who may %s %s reaches no view with %s", level, d.Name, strings.Join(missing, ", "))
				}
				// A caller who may only use the facet is served nothing that
				// needs more (sparrow.views.serving.authored_served).
				allowed := callerAt("use")
				for _, a := range authoredOf(t, f) {
					if level != "use" {
						continue
					}
					w := walk{call: func(c viewsiface.Call) {
						if m, _ := f.Method(c.Method); m != nil && !allowed(m) {
							t.Errorf("a caller who may use %s is served the call %s, which needs manage", d.Name, m.Name)
						}
					}}
					w.view(viewsiface.Served(f, copyView(t, a), allowed))
				}
			})
		}
	}
}

// copyView is a view by itself, as Served changes its argument.
func copyView(t *testing.T, v *viewsiface.View) *viewsiface.View {
	t.Helper()
	raw, err := viewsiface.Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	c, err := viewsiface.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A command that destroys something, or that the view makes destructive,
// asks first, and each says plainly what it does.
func TestPlatformViewsConfirmWhatTheyDestroy(t *testing.T) {
	for _, d := range platformFacets() {
		f := conform.Facet(d, "")
		for name, v := range authoredOf(t, f) {
			w := walk{}
			w.command = func(c viewsiface.Call, intent viewsiface.Intent, confirm, label string) {
				m, _ := f.Method(c.Method)
				destroys := viewsiface.EffectOf(m) == viewsiface.EffectDelete
				if (destroys || intent == viewsiface.IntentDestructive) && confirm == "" {
					t.Errorf("%s's view %q makes the call %s, which destroys, without asking", d.Name, name, m.Name)
				}
				if intent == viewsiface.IntentDestructive && !strings.Contains(confirm, "?") {
					t.Errorf("%s's view %q asks %q, which is no question", d.Name, name, confirm)
				}
			}
			w.view(v)
		}
	}
}
