package interfaces_test

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// The authored views are checked as values, with no browser
// (rookery.clients.views.views_tested_as_values): the views a facet's
// annotation holds, and for each the calls its elements lead to and what
// they set.
//
// A call is written "method(path, ...)": the parts of its input the view
// sets, from where, and for a stream the parts of an item its display keeps
// an entry by and removes one by.
type authoredView struct {
	input string   // the TypeId's name, "" for none
	calls []string // in the order the view writes its elements
}

type authoredFacet struct {
	def   *interfaces.Def
	views map[string]authoredView
}

func TestAuthoredViews(t *testing.T) {
	for _, a := range authoredFacets() {
		t.Run(a.def.Name, func(t *testing.T) {
			f := conform.Facet(a.def, "")
			raws := viewsiface.Authored(f.Annotations)
			var names []string
			for n := range raws {
				names = append(names, n)
			}
			sort.Strings(names)
			var want []string
			for n := range a.views {
				want = append(want, n)
			}
			sort.Strings(want)
			if !slices.Equal(names, want) {
				t.Fatalf("%s authors the views %q, want %q", a.def.Name, names, want)
			}
			if n := len(f.Annotations[viewsiface.Annotation]); n > 64<<10 {
				t.Errorf("the views of %s are %d bytes, over the 64 KiB a facet's annotation may hold", a.def.Name, n)
			}
			for name, w := range a.views {
				v, err := viewsiface.Decode(raws[name])
				if err != nil {
					t.Fatalf("view %q: %v", name, err)
				}
				c := newChecker(t, f, name, v)
				if w.input != "" {
					id := c.typeNamed(w.input)
					if v.Input != id {
						t.Fatalf("view %q takes the type %d, want %s (%d)", name, v.Input, w.input, id)
					}
				} else if v.Input != 0 {
					t.Fatalf("view %q takes the input type %d, want none", name, v.Input)
				}
				c.check(v)
				if !slices.Equal(c.calls, w.calls) {
					t.Errorf("view %q leads to the calls\n  %q\nwant\n  %q", name, c.calls, w.calls)
				}
				// A link opens a view of the facet that takes the input the
				// link builds.
				for target, in := range c.links {
					tv, ok := a.views[target]
					if !ok {
						t.Errorf("view %q links to the view %q, which the facet does not author", name, target)
					} else if tv.input != in {
						t.Errorf("view %q links to the view %q with %q, which takes %q", name, target, in, tv.input)
					}
				}
				for _, l := range c.cross {
					checkCrossLink(t, a.def.Name+" view "+strconv.Quote(name), l)
				}
			}
		})
	}
}

// The facets that author views are the ones that name them here and no other: every other facet leaves its
// view to the hub (rookery.clients.views.derived_by_default).
func TestOnlyTheseFacetsAuthorViews(t *testing.T) {
	want := map[string]bool{}
	for _, a := range authoredFacets() {
		want[a.def.Name] = true
	}
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		if got := len(viewsiface.Authored(f.Annotations)) > 0; got != (want[d.Name] || platformViews[d.Name] != nil) {
			t.Errorf("%s authors views: %v", d.Name, got)
		}
	}
}

// A facet describes itself and its definitions by sparrow.title,
// sparrow.icon and sparrow.doc, from its tree's facet block and the doc
// comments of its interface (rookery.clients.views.forms_from_types).
func TestFacetsDescribeThemselves(t *testing.T) {
	for _, d := range interfaces.All() {
		a := conform.Facet(d, "").Annotations
		if viewsiface.Title(a, "") == "" || viewsiface.IconName(a) == "" || viewsiface.Doc(a) == "" {
			t.Errorf("%s has the title %q, the icon %q and the doc %q", d.Name, viewsiface.Title(a, ""), viewsiface.IconName(a), viewsiface.Doc(a))
		}
	}
	f := conform.Facet(interfaces.Hosts, "")
	m, _ := f.Method(0)
	if m == nil || viewsiface.Doc(m.Annotations) == "" {
		t.Fatalf("the method list has no description: %v", m)
	}
	if _, old := m.Annotations[interfaces.DocKey]; old {
		t.Errorf("the method list keeps its doc under %q beside sparrow.doc", interfaces.DocKey)
	}
	if viewsiface.Doc(f.Type(130).Annotations) == "" { // HostInfo
		t.Errorf("HostInfo has no description")
	}
	// A state is drawn in its tone (rookery.clients.views.states_toned).
	if s := f.Sigil(129); s == nil || viewsiface.ToneName(s.Annotations) != "positive" { // HostState.online
		t.Errorf("HostState.online has no tone: %v", s)
	}
}

// checker walks a view's elements against the facet: every call names a
// method of the facet, every path leads through the type it starts from, and
// every state a view reads or writes is one it declares.
type checker struct {
	t     *testing.T
	f     *schema.Facet
	view  string
	calls []string
	// states are the view's state by name: the type of what each holds.
	states map[string]schema.TypeRef
	// links maps the view each link opens to the type name of its input.
	links map[string]string
	// cross are the links to another facet's view.
	cross []crossLink
	// platformCrossed are the links that open a view of another facet (views_people_test.go).
	platformCrossed []platformCross
}

// at is what a view's sources read: its input and the item at hand.
type at struct{ input, item *schema.TypeRef }

// crossLink is a link to a view of another facet: the facet's name where the view writes it, the view, and the
// type the one key it sets the view's input from has, after aliases.
type crossLink struct {
	facet string
	view  string
	key   uint64
	has   bool // whether the link sets an input
}

func newChecker(t *testing.T, f *schema.Facet, name string, v *viewsiface.View) *checker {
	c := &checker{t: t, f: f, view: name, links: map[string]string{}, states: map[string]schema.TypeRef{}}
	for _, s := range v.State {
		if _, dup := c.states[s.Name]; dup {
			t.Errorf("view %q declares the state %q twice", name, s.Name)
		}
		c.states[s.Name] = schema.Named(s.Type)
	}
	return c
}

// check walks a view: its actions and its body.
func (c *checker) check(v *viewsiface.View) {
	var in *schema.TypeRef
	if v.Input != 0 {
		r := schema.Named(v.Input)
		in = &r
	}
	a := at{input: in}
	c.elements(v.Actions, a)
	c.elements(v.Body, a)
}

func (c *checker) typeNamed(name string) uint64 {
	c.t.Helper()
	for _, td := range c.f.Types {
		if td.Name == name {
			return td.ID
		}
	}
	c.t.Fatalf("the facet has no type %s", name)
	return 0
}

func (c *checker) typeName(id uint64) string {
	if td := c.f.Type(id); td != nil {
		return td.Name
	}
	return fmt.Sprintf("type %d", id)
}

// follow resolves a path of tags from a type, through aliases and
// optionals, a struct's fields and a union's variants.
func (c *checker) follow(from schema.TypeRef, path []uint64, what string) schema.TypeRef {
	c.t.Helper()
	cur := from
	for _, tag := range path {
		cur = c.settle(cur)
		td := c.f.Type(cur.ID)
		if cur.Kind != schema.RefNamed || td == nil || (td.Kind != schema.KindStruct && td.Kind != schema.KindUnion) {
			c.t.Fatalf("view %q, %s: the tag %d leads from something that has no members", c.view, what, tag)
		}
		fl := td.Field(tag)
		if fl == nil || fl.Removed() {
			c.t.Fatalf("view %q, %s: %s has no member with the tag %d", c.view, what, td.Name, tag)
		}
		cur = fl.Type
	}
	return cur
}

// settle passes through aliases and optionals.
func (c *checker) settle(r schema.TypeRef) schema.TypeRef {
	for {
		switch {
		case r.Kind == schema.RefOptional:
			r = *r.Elem
		case r.Kind == schema.RefNamed && c.f.Type(r.ID) != nil && c.f.Type(r.ID).Kind == schema.KindAlias:
			r = c.f.Type(r.ID).Target
		default:
			return r
		}
	}
}

// call checks a call and writes the call it leads to: the method, and each
// part of its input the view sets, from where.
func (c *checker) call(call viewsiface.Call, a at) *schema.Method {
	c.t.Helper()
	m, _ := c.f.Method(call.Method)
	if m == nil {
		c.t.Fatalf("view %q calls the method %d, which the facet does not have", c.view, call.Method)
	}
	var sets []string
	for _, x := range call.Set {
		c.follow(m.Input, x.To, m.Name+"'s input")
		sets = append(sets, fmt.Sprintf("%s<-%s", c.names(m.Input, x.To), c.source(x.From, a)))
	}
	c.calls = append(c.calls, m.Name+"("+strings.Join(sets, ", ")+")")
	return m
}

// names writes a path as the field names it follows.
func (c *checker) names(from schema.TypeRef, path []uint64) string {
	var out []string
	cur := from
	for _, tag := range path {
		cur = c.settle(cur)
		fl := c.f.Type(cur.ID).Field(tag)
		out = append(out, fl.Name)
		cur = fl.Type
	}
	return strings.Join(out, ".")
}

// typeOf is the type of what a source reads, and how it is written.
func (c *checker) typeOf(s viewsiface.Source, a at) (schema.TypeRef, string) {
	c.t.Helper()
	switch s.Tag {
	case viewsiface.SourceItem:
		if a.item == nil {
			c.t.Fatalf("view %q uses an item where there is none", c.view)
		}
		return c.follow(*a.item, s.Item, "an item"), "item[" + c.names(*a.item, s.Item) + "]"
	case viewsiface.SourceInput:
		if a.input == nil {
			c.t.Fatalf("view %q uses an input where it takes none", c.view)
		}
		return c.follow(*a.input, s.Input, "the input"), "input[" + c.names(*a.input, s.Input) + "]"
	case viewsiface.SourceState:
		st, ok := c.states[s.State.Name]
		if !ok {
			c.t.Fatalf("view %q reads the state %q, which it does not declare", c.view, s.State.Name)
		}
		name := s.State.Name
		if p := c.names(st, s.State.Path); p != "" {
			name += "." + p
		}
		return c.follow(st, s.State.Path, "the state "+s.State.Name), "state[" + name + "]"
	}
	switch s.Value.Tag {
	case viewsiface.LiteralBool:
		return schema.Named(schema.TypeBool), fmt.Sprint(s.Value.Bool)
	case viewsiface.LiteralInt:
		return schema.Named(schema.TypeInt), "literal"
	}
	return schema.Named(schema.TypeString), "literal"
}

func (c *checker) source(s viewsiface.Source, a at) string {
	c.t.Helper()
	_, text := c.typeOf(s, a)
	return text
}

// state checks that a view declares the state a command or a selection writes.
func (c *checker) state(name string) {
	c.t.Helper()
	if _, ok := c.states[name]; !ok {
		c.t.Fatalf("view %q writes the state %q, which it does not declare", c.view, name)
	}
}

// condition checks the sources a condition tests.
func (c *checker) condition(x *viewsiface.Condition, a at) {
	c.t.Helper()
	if x == nil {
		return
	}
	switch x.Tag {
	case viewsiface.ConditionHolds:
		c.source(x.Holds, a)
	case viewsiface.ConditionCompare:
		c.source(x.Compare.Source, a)
	case viewsiface.ConditionNot:
		c.condition(x.Not, a)
	case viewsiface.ConditionAll:
		for i := range x.All {
			c.condition(&x.All[i], a)
		}
	case viewsiface.ConditionAny:
		for i := range x.Any {
			c.condition(&x.Any[i], a)
		}
	}
}

func (c *checker) elements(body []viewsiface.Element, a at) {
	for i := range body {
		e := &body[i]
		if cm := e.Common(); cm != nil {
			c.condition(cm.When, a)
		}
		switch e.Tag {
		case viewsiface.ElementText, viewsiface.ElementDivider, viewsiface.ElementIcon:
		case viewsiface.ElementNotice:
			c.elements(e.Notice.Actions, a)
		case viewsiface.ElementShow:
			c.show(e.Show, a)
		case viewsiface.ElementForm:
			c.form(e.Form, a)
		case viewsiface.ElementAction:
			c.action(e.Action, a)
		case viewsiface.ElementLink:
			c.link(e.Link, a)
		case viewsiface.ElementSection:
			c.elements(e.Section.Actions, a)
			c.elements(e.Section.Body, a)
		case viewsiface.ElementTabs:
			if e.Tabs.State != "" {
				c.state(e.Tabs.State)
			}
			for _, s := range e.Tabs.Tabs {
				c.elements(s.Actions, a)
				c.elements(s.Body, a)
			}
		case viewsiface.ElementEmbed:
			// What a client that runs no code draws, and the asset it runs where it does.
			if e.Embed.Web != hostassets.DesktopAsset && e.Embed.Web != hostassets.TerminalAsset {
				c.t.Errorf("view %q embeds the asset %q, which the host facet does not bring", c.view, e.Embed.Web)
			}
			c.elements(e.Embed.Fallback, a)
		case viewsiface.ElementStack:
			c.elements(e.Stack.Body, a)
		case viewsiface.ElementGrid:
			c.elements(e.Grid.Body, a)
		case viewsiface.ElementCard:
			c.elements(e.Card.Actions, a)
			if e.Card.Open != nil {
				c.link(*e.Card.Open, a)
			}
			c.elements(e.Card.Body, a)
		case viewsiface.ElementSplit:
			for _, p := range e.Split.Panes {
				c.condition(p.When, a)
				c.elements(p.Body, a)
			}
		case viewsiface.ElementMenu:
			c.elements(e.Menu.Items, a)
		case viewsiface.ElementInput:
			c.state(e.Input.State)
			if e.Input.Options != nil {
				c.collection(*e.Input.Options, a)
			}
		case viewsiface.ElementMedia:
			c.source(e.Media.URL, a)
		case viewsiface.ElementCollection:
			c.collection(e.Collection, a)
		case viewsiface.ElementRecord:
			r := e.Record
			thing := c.thing(r.Call, r.Path, a, "a record")
			for _, g := range r.Groups {
				for _, p := range g.Fields {
					c.follow(thing, p, "a record's field")
				}
			}
			c.item(r.Item, thing)
			c.elements(r.Actions, at{a.input, &thing})
		case viewsiface.ElementContent:
			x := e.Content
			body := c.thing(x.Call, x.Path, a, "a content")
			c.elements(x.Actions, at{a.input, &body})
		case viewsiface.ElementMetric:
			thing := c.thing(e.Metric.Call, nil, a, "a metric")
			c.follow(thing, e.Metric.Path, "a metric")
			if e.Metric.Of != nil {
				c.follow(thing, e.Metric.Of, "a metric's total")
			}
		default:
			c.t.Fatalf("view %q has an element of the unknown variant %d", c.view, e.Tag)
		}
	}
}

// item checks the parts of a thing an item names.
func (c *checker) item(i *viewsiface.Item, thing schema.TypeRef) {
	if i == nil {
		return
	}
	for _, p := range append([][]uint64{i.Title, i.Subtitle, i.Summary, i.Status, i.Time, i.Person, i.Image}, i.Badges...) {
		if p != nil {
			c.follow(thing, p, "an item's part")
		}
	}
}

// thing is the value an element draws: the part its path reaches of its
// call's result, or of the item at hand, through a stream's items.
func (c *checker) thing(call *viewsiface.Call, path []uint64, a at, what string) schema.TypeRef {
	c.t.Helper()
	cur := a.item
	if call != nil {
		out := c.call(*call, a).Output
		if out.Kind == schema.RefStream {
			out = *out.Elem
		}
		cur = &out
	}
	if cur == nil {
		c.t.Fatalf("view %q has %s with neither a call nor an item at hand", c.view, what)
	}
	return c.follow(*cur, path, what)
}

// command checks what an action and a form share: the call it makes, what it
// writes to the view's state and the view it opens with the result at hand,
// and what its result shows.
func (c *checker) command(x viewsiface.Command, a at) *schema.Method {
	c.t.Helper()
	m := c.call(*x.Call, a)
	if x.Enabled != nil {
		c.condition(x.Enabled, a)
	}
	done := at{a.input, &m.Output}
	if x.Result != nil {
		c.display(*x.Result, m.Output, a)
	}
	if x.Then != nil {
		c.link(*x.Then, done)
	}
	for _, w := range x.Write {
		c.state(w.State)
		if w.From != nil {
			c.source(*w.From, done)
		}
	}
	return m
}

// action checks a button, and the call that undoes it.
func (c *checker) action(x viewsiface.Action, a at) {
	c.command(x.Command, a)
	if x.Undo != nil {
		c.call(*x.Undo, a)
		c.calls[len(c.calls)-1] = "undo " + c.calls[len(c.calls)-1]
	}
}

// display checks what a result shows: the parts of the value it reaches and the elements it draws for each.
func (c *checker) display(d viewsiface.Display, of schema.TypeRef, a at) {
	c.t.Helper()
	if of.Kind == schema.RefStream {
		of = *of.Elem
	}
	shown := c.follow(of, d.Path, "a result")
	if c.settle(shown).Kind == schema.RefList {
		shown = *c.settle(shown).Elem
	}
	for _, p := range d.Fields {
		c.follow(shown, p, "a result's field")
	}
	c.elements(d.Each, at{a.input, &shown})
}

// fields checks the entries of a form or of a collection's filters, and the options they offer.
func (c *checker) fields(fs []viewsiface.FormField, m *schema.Method, a at) {
	for _, x := range fs {
		c.follow(m.Input, x.Path, m.Name+"'s input")
		if x.Options != nil {
			c.collection(*x.Options, a)
		}
		if x.State != "" {
			c.state(x.State)
		}
		c.condition(x.When, a)
	}
}

// form checks a form: its load, made first, whose result its initial values
// are set from, then its call.
func (c *checker) form(f viewsiface.Form, a at) {
	start := a.item
	if f.Load != nil {
		out := c.call(*f.Load, a).Output
		start = &out
	}
	var initial []string
	m, _ := c.f.Method(f.Call.Method)
	if m == nil {
		c.t.Fatalf("view %q calls the method %d, which the facet does not have", c.view, f.Call.Method)
	}
	for _, x := range f.Initial {
		c.follow(m.Input, x.To, m.Name+"'s input")
		initial = append(initial, c.source(x.From, at{a.input, start}))
	}
	c.fields(f.Fields, m, a)
	for _, s := range f.Steps {
		c.fields(s.Fields, m, a)
	}
	c.command(f.Command, a)
	if len(initial) > 0 {
		c.calls[len(c.calls)-1] += " starting " + strings.Join(initial, ", ")
	}
}

// collection checks a collection's things and what it draws and offers for
// each, and writes the key and the remove of a stream after its call.
func (c *checker) collection(x viewsiface.Collection, a at) {
	c.t.Helper()
	cur := a.item
	stream := false
	if x.Call != nil {
		out := c.call(*x.Call, a).Output
		if stream = out.Kind == schema.RefStream; stream {
			out = *out.Elem
		}
		cur = &out
	}
	if cur == nil {
		c.t.Fatalf("view %q has a collection with neither a call nor an item at hand", c.view)
	}
	thing := c.settle(c.follow(*cur, x.Path, "a collection"))
	if thing.Kind == schema.RefList {
		thing = *thing.Elem
	}
	paths := append([][]uint64{x.Key, x.Parent, x.Group}, x.Columns...)
	for _, s := range x.Sort {
		paths = append(paths, s.Path)
	}
	for _, p := range paths {
		if p != nil {
			c.follow(thing, p, "a collection's part")
		}
	}
	c.item(x.Item, thing)
	if x.Select != nil {
		c.state(x.Select.State)
	}
	if stream {
		c.keys(x, *cur)
	}
	if x.Call != nil {
		m, _ := c.f.Method(x.Call.Method)
		if h := x.Follow; h != nil {
			if !stream || x.Layout != viewsiface.LayoutLog || viewsiface.EffectOf(m) != viewsiface.EffectRead {
				c.t.Fatal("only a stream of log entries read from the facet can be followed")
			}
			c.follow(m.Input, h.After, "a log's sequence input")
			for _, p := range [][]uint64{h.Done, h.Total, h.Note} {
				c.follow(*cur, p, "a log's progress")
			}
			c.calls[len(c.calls)-1] += fmt.Sprintf(" by %s after %s with %s, %s, %s",
				c.names(thing, x.Key), c.names(m.Input, h.After), c.names(*cur, h.Done), c.names(*cur, h.Total), c.names(*cur, h.Note))
		}
		if x.Query != nil {
			c.follow(m.Input, x.Query, "a collection's query")
		}
		if x.Page != nil {
			c.follow(m.Input, x.Page.Token, "a collection's page token")
			c.follow(m.Output, x.Page.Next, "a collection's next page")
		}
		c.fields(x.Filters, m, a)
	}
	in := at{a.input, &thing}
	if x.Open != nil {
		c.link(*x.Open, in)
	}
	c.elements(x.Actions, in)
	c.elements(x.Bulk, in)
	c.elements(x.GroupActions, in)
	c.elements(x.Commands, a)
	c.elements(x.Each, in)
	if x.Add != nil {
		c.form(*x.Add, a)
	}
}

// show checks what a Show draws and, for each item, its fields and the
// elements it holds.
func (c *checker) show(s viewsiface.Show, a at) {
	var cur *schema.TypeRef
	switch {
	case s.Call != nil:
		out := c.call(*s.Call, a).Output
		if out.Kind == schema.RefStream {
			out = *out.Elem
		}
		cur = &out
	case s.From != nil:
		r, _ := c.typeOf(*s.From, a)
		cur = &r
	default:
		cur = a.item
	}
	if cur == nil || s.Display == nil {
		return
	}
	shown := c.follow(*cur, s.Display.Path, "a display")
	if c.settle(shown).Kind == schema.RefList {
		shown = *c.settle(shown).Elem
	}
	for _, p := range s.Display.Fields {
		c.follow(shown, p, "a field shown")
	}
	c.elements(s.Display.Each, at{a.input, &shown})
}

// keys writes the remove of a collection of a stream after its call, and
// holds a watch of things, whose items end the things there are with a
// synced marker, to dropping removed things
// (sparrow.views.rendering.collections.collection_keys).
func (c *checker) keys(x viewsiface.Collection, item schema.TypeRef) {
	c.t.Helper()
	if x.Remove != nil {
		c.follow(item, x.Remove, "a collection's remove")
		c.calls[len(c.calls)-1] += " removing " + c.names(item, x.Remove)
		return
	}
	td := c.f.Type(c.settle(item).ID)
	if td == nil || td.Kind != schema.KindUnion {
		return
	}
	for _, v := range td.Fields {
		if v.Name == "removed" {
			c.t.Errorf("view %q keeps the watch %s without dropping removed things: its collection needs a remove", c.view, td.Name)
		}
	}
}

// link checks a link's input: the type its view takes, set from values at
// hand.
func (c *checker) link(l viewsiface.ViewLink, a at) {
	c.condition(l.When, a)
	if l.URL != nil {
		c.source(*l.URL, a)
	}
	if l.Facet != nil {
		x := crossLink{view: l.View}
		if l.Facet.Tag == viewsiface.SourceValue {
			x.facet = l.Facet.Value.Text
		} else {
			c.source(*l.Facet, a)
			// A HostInfo's facet implements the host interface. Check its
			// named views just like a link that names a fixed facet.
			if c.f.Name == interfaces.Hosts.Name && l.Facet.Tag == viewsiface.SourceItem && a.item != nil && c.names(*a.item, l.Facet.Item) == "facet" {
				x.facet = interfaces.Host.Name
			}
		}
		if l.Input != nil {
			if l.Input.Type != 0 || len(l.Input.Set) != 1 || len(l.Input.Set[0].To) != 0 {
				c.t.Fatalf("view %q links to another facet's view with more than one key", c.view)
			}
			from := l.Input.Set[0].From
			key, _ := c.typeOf(from, a)
			x.has = true
			switch from.Tag {
			case viewsiface.SourceItem, viewsiface.SourceInput, viewsiface.SourceState:
				x.key = c.settle(key).ID
			default:
				c.t.Fatalf("view %q links to another facet's view with a literal key", c.view)
			}
		}
		c.cross = append(c.cross, x)
		c.platformCrossed = append(c.platformCrossed, c.platformCrossOf(l, a))
		return
	}
	in := ""
	if l.Input != nil {
		in = c.typeName(l.Input.Type)
		target := schema.Named(l.Input.Type)
		for _, x := range l.Input.Set {
			c.follow(target, x.To, "a link's input")
			c.source(x.From, a)
		}
	}
	c.links[l.View] = in
}

// A space is a workspace in the navigation a client receives, including
// the pages other facets attach to it (rookery.clients.views.workspaces).
func TestSpaceWorkspace(t *testing.T) {
	var facets []viewsiface.NavFacet
	byName := map[string]*schema.Facet{}
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		byName[f.Name] = f
		facets = append(facets, viewsiface.NavFacet{Facet: f, Allowed: allowed})
	}
	nav := viewsiface.Merge(facets)
	spaces := byName["rookery.spaces"]
	var home, list *viewsiface.NavNode
	for i := range nav.Nodes {
		n := &nav.Nodes[i]
		if n.Facet == spaces.Name && n.In == nil && n.For == nil {
			if n.Purpose == viewsiface.PurposeHome {
				home = n
			}
			if n.ID == "spaces" {
				list = n
			}
		}
	}
	if home == nil || home.Open == nil || home.Open.View != "home" {
		t.Fatal("the hub does not open Home")
	}
	if list == nil || list.Destination != "project" || list.Kind != viewsiface.NodeCollection || list.Collection == nil || list.Collection.Call == nil {
		t.Fatal("no collection of spaces in the navigation")
	}
	c := newChecker(t, spaces, "Spaces", &viewsiface.View{})
	c.collection(*list.Collection, at{})
	m, _ := spaces.Method(list.Collection.Call.Method)
	if m.Name != "list" || m.Output.Kind != schema.RefList || c.links["space"] != "SpaceId" {
		t.Fatal("Spaces must list and open a space by id")
	}
	entry := *m.Output.Elem
	if len(list.Files) != 1 {
		t.Fatal("a space must open exactly its own documents folder")
	}
	root := list.Files[0]
	if root.Facet == nil || root.Facet.Value.Text != "rookery.documents.files" || root.Path == nil || root.Path.Tag != viewsiface.SourceItem || c.names(entry, root.Path.Item) != "filesPath" {
		t.Fatal("a space must open its filesPath on rookery.documents.files")
	}
	kind := viewsiface.ThingViewName(spaces.Type(entry.ID).Name)
	var pages []string
	for _, n := range nav.Nodes {
		if n.For == nil || n.For.Kind != kind || cmp.Or(n.For.Facet, n.Facet) != spaces.Name {
			continue
		}
		if n.Open == nil || n.Open.Input == nil || len(n.Open.Input.Set) != 1 {
			t.Fatalf("page %q does not open on the space", n.ID)
		}
		set := n.Open.Input.Set[0]
		target := n.Facet
		if to := n.Open.Facet; to != nil {
			if to.Tag != viewsiface.SourceValue || n.Open.Input.Type != 0 {
				t.Fatalf("page %q does not link by key to a named facet", n.ID)
			}
			target = to.Value.Text
		}
		f := byName[target]
		if f == nil {
			t.Fatalf("page %q opens an unknown facet %q", n.ID, target)
		}
		v := authoredOf(t, f)[n.Open.View]
		if v == nil || v.Input == 0 || f.Type(v.Input).Name != "SpaceId" || len(set.To) != 0 || set.From.Tag != viewsiface.SourceItem || len(set.From.Item) != 0 {
			t.Errorf("page %q does not pass the space id to its view", n.ID)
		}
		if role := map[string]string{"space-hosts": "resource", "space-machines": "resource", "space-messages": "channel", "jobs": "job"}[n.ID]; role != "" {
			if n.Destination != role || n.Entries == "" {
				t.Fatalf("missing destination on %s", n.ID)
			}
			find := func(allow func(*schema.Method) bool) *viewsiface.Collection {
				page := viewsiface.Served(f, authoredOf(t, f)[n.Open.View], allow)
				for _, col := range collectionsOf(page) {
					if col.ID == n.Entries {
						return &col
					}
				}
				return nil
			}
			col := find(allowed)
			if col == nil || col.Call == nil || len(col.Key) == 0 || !slices.ContainsFunc(col.Call.Set, func(a viewsiface.Assign) bool {
				return a.From.Tag == viewsiface.SourceInput && len(a.From.Input) == 0
			}) {
				t.Fatalf("%s needs keyed entries bound to the space", n.ID)
			}
			if (role == "resource" || role == "job") && (col.Page == nil || col.Open == nil) || role == "channel" && col.Select == nil {
				t.Fatalf("missing paging, open or selection on %s", n.ID)
			}
			if find(func(m *schema.Method) bool { return m.ID != col.Call.Method }) != nil {
				t.Fatalf("%s still lists after losing access", n.ID)
			}
			if role == "job" {
				restricted := find(func(m *schema.Method) bool { return m.Name != "retry" && m.Name != "cancel" })
				if target != "rookery.jobs" || len(col.Actions) != 2 || restricted == nil || len(restricted.Actions) != 0 {
					t.Fatal("job actions must follow the caller's permissions on the target facet")
				}
				for _, e := range col.Actions {
					if e.Tag != viewsiface.ElementAction || e.Action.Confirm == "" || e.Action.When == nil {
						t.Fatal("a job action needs a condition and confirmation")
					}
				}
			}
			if n.ID == "space-hosts" {
				restricted := find(func(m *schema.Method) bool { return m.Name != "apply" })
				apply := func(e viewsiface.Element) bool { return e.Tag == viewsiface.ElementAction && e.Action.ID == "apply" }
				if !slices.ContainsFunc(col.Actions, apply) || restricted == nil || slices.ContainsFunc(restricted.Actions, apply) {
					t.Fatal("host actions must follow the caller's permission to apply")
				}
			}
		}
		pages = append(pages, n.Title)
	}
	sort.Strings(pages)
	want := []string{"Activity", "Channels", "Documents", "Hosts", "Jobs", "Links", "Machines", "Members", "Overview", "Settings"}
	if !slices.Equal(pages, want) {
		t.Errorf("the space has pages %q, want %q", pages, want)
	}
}

// The record remains readable when a host is offline. All ways to start
// an apply, including bulk commands, use the same per-host conditions.
func TestHostActions(t *testing.T) {
	f := conform.Facet(interfaces.Hosts, "")
	views := authoredOf(t, f)
	for _, name := range []string{"", "of-space", "host"} {
		v := views[name]
		c := newChecker(t, f, name, v)
		host := schema.Named(c.typeNamed("HostInfo"))
		is := func(w viewsiface.Condition, field, value string) bool {
			s := w.Compare.Source
			return w.Tag == viewsiface.ConditionCompare && s.Tag == viewsiface.SourceItem && c.names(host, s.Item) == field &&
				w.Compare.Value.Text == value && (w.Compare.Op == 0 || w.Compare.Op == viewsiface.OpEquals)
		}
		count := 0
		conform.Each(v, func(a *viewsiface.Command) {
			if a.Call == nil {
				return
			}
			m, _ := f.Method(a.Call.Method)
			if m.Name != "apply" && m.Name != "runAction" {
				return
			}
			count++
			if a.When == nil || a.When.Tag != viewsiface.ConditionAll || len(a.When.All) != 2 || !is(a.When.All[0], "state", "online") {
				t.Fatalf("%s/%s must need an online host", name, a.ID)
			}
			level := a.When.All[1]
			if m.Name == "apply" && !is(level, "level", "manage") {
				t.Errorf("%s/%s must need manage", name, a.ID)
			}
			if m.Name == "runAction" && (len(level.Any) != 2 || !is(level.Any[0], "level", "use") || !is(level.Any[1], "level", "manage")) {
				t.Errorf("%s/%s must need use or manage", name, a.ID)
			}
		})
		if count == 0 {
			t.Errorf("%s: expected live commands", name)
		}
	}
}

// A client with no project can open the inventories directly. Create
// stays on the project page too, subject to the same method filter
// (rookery.clients.views.workspaces and rookery.clients.views.machine_creation).
func TestResourceDestinations(t *testing.T) {
	for _, d := range []*interfaces.Def{interfaces.Machines, interfaces.Hosts, interfaces.Provisioners} {
		f := conform.Facet(d, "")
		nav := viewsiface.Merge([]viewsiface.NavFacet{{Facet: f, Allowed: allowed}})
		i := slices.IndexFunc(nav.Nodes, func(n viewsiface.NavNode) bool {
			return n.For == nil && n.In == nil && n.Destination == "resource"
		})
		if i < 0 {
			t.Fatalf("%s has no global resource destination", f.Name)
		}
		n := nav.Nodes[i]
		if n.Open == nil || n.Open.View != "" || n.Entries == "" {
			t.Fatalf("%s needs the collection of its main view", f.Name)
		}
		views := authoredOf(t, f)
		entries := collectionsOf(viewsiface.Served(f, views[""], allowed))
		j := slices.IndexFunc(entries, func(c viewsiface.Collection) bool { return c.ID == n.Entries })
		if j < 0 || entries[j].Call == nil || len(entries[j].Key) == 0 || entries[j].Open == nil {
			t.Fatalf("%s needs keyed entries that open", f.Name)
		}
		m, _ := f.Method(entries[j].Call.Method)
		if m.Flags&schema.MethodIdempotent == 0 || viewsiface.EffectOf(m) != viewsiface.EffectRead {
			t.Fatalf("%s inventory needs an idempotent read", f.Name)
		}
		if d != interfaces.Machines {
			continue
		}
		for _, name := range []string{"", "of-space"} {
			hasCreate := func(allow func(*schema.Method) bool) bool {
				v := viewsiface.Served(f, views[name], allow)
				return slices.ContainsFunc(v.Actions, func(e viewsiface.Element) bool {
					return e.Tag == viewsiface.ElementForm && e.Form.Label == "Create machine" && e.Form.Emphasis == viewsiface.EmphasisPrimary && e.Form.Then != nil && e.Form.Then.View == "created"
				})
			}
			if !hasCreate(allowed) || hasCreate(func(m *schema.Method) bool { return m.Name != "create" }) {
				t.Fatalf("the create action in %q must follow permission to create", name)
			}
		}
	}
}

// Sections that replace a hub list use the same group in a project.
// Each named inventory must resolve to one permitted read
// (rookery.clients.views.navigation_groups).
func TestNavigationGroups(t *testing.T) {
	var facets []viewsiface.NavFacet
	byName := map[string]*schema.Facet{}
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		if len(viewsiface.AuthoredNodes(f.Annotations)) == 0 {
			continue
		}
		byName[f.Name] = f
		facets = append(facets, viewsiface.NavFacet{Facet: f, Allowed: allowed})
	}
	groups := map[string][]string{}
	for _, n := range viewsiface.Merge(facets).Nodes {
		if n.In != nil || n.Group == "" {
			continue
		}
		key := n.Group
		if n.For != nil {
			key = "space/" + key
		}
		groups[key] = append(groups[key], n.Title)
		if n.Entries == "" {
			continue
		}
		f := byName[n.Facet]
		if n.Open == nil {
			t.Fatalf("%s has entries and no page", n.ID)
		}
		if n.Open.Facet != nil {
			f = byName[n.Open.Facet.Value.Text]
		}
		v := viewsiface.Served(f, authoredOf(t, f)[n.Open.View], allowed)
		// A derived section in Rest can share the collection's id. Renderers
		// discard ambiguous ids, so count every element in the served view.
		count := 0
		conform.Each(v, func(e *viewsiface.Common) {
			if e.ID == n.Entries {
				count++
			}
		})
		cols := collectionsOf(v)
		i := slices.IndexFunc(cols, func(col viewsiface.Collection) bool { return col.ID == n.Entries })
		if count != 1 || i < 0 || cols[i].Call == nil || len(cols[i].Key) == 0 {
			t.Fatalf("%s needs one keyed collection named %q", n.ID, n.Entries)
		}
		m, _ := f.Method(cols[i].Call.Method)
		if m.Flags&schema.MethodIdempotent == 0 || viewsiface.EffectOf(m) != viewsiface.EffectRead {
			t.Fatalf("%s entries must use an idempotent read", n.ID)
		}
	}
	for name, want := range map[string][]string{
		"Projects":             {"Documents", "Home", "Spaces"},
		"space/Projects":       {"Activity", "Documents", "Links", "Members", "Overview", "Settings"},
		"Infrastructure":       {"Hosts", "Machines", "Profiles", "Provisioners", "Services"},
		"space/Infrastructure": {"Hosts", "Machines"},
		"Conversations":        {"Channels", "Direct conversations", "Group conversations"},
		"space/Conversations":  {"Channels"},
		"Jobs":                 {"Jobs"},
		"space/Jobs":           {"Jobs"},
	} {
		got := groups[name]
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s has %q, want %q", name, got, want)
		}
	}
}

// The three entry points offer the same initial profile and open the
// returned job (rookery.clients.views.machine_creation and machine_setup).
func TestMachineSetup(t *testing.T) {
	f := conform.Facet(interfaces.Machines, "")
	views := authoredOf(t, f)
	for _, name := range []string{"", "of-space", "create"} {
		v := views[name]
		c := newChecker(t, f, name, v)
		var found bool
		conform.Each(v, func(form *viewsiface.Form) {
			if form.ID != "make" {
				return
			}
			found = true
			next := form.Then
			if next == nil || next.View != "created" || next.Input == nil || next.Input.Type != views["created"].Input ||
				len(next.Input.Set) != 1 || next.Input.Set[0].From.Tag != viewsiface.SourceItem ||
				len(next.Input.Set[0].From.Item) != 0 || len(next.Input.Set[0].To) != 0 {
				t.Errorf("%q must open setup with the whole creation result", name)
			}
			method, _ := f.Method(form.Call.Method)
			profile := slices.IndexFunc(form.Fields, func(field viewsiface.FormField) bool {
				return c.names(method.Input, field.Path) == "profile"
			})
			config := slices.IndexFunc(form.Fields, func(field viewsiface.FormField) bool {
				p := field.Parameters
				return c.names(method.Input, field.Path) == "configuration" && p != nil && c.names(method.Input, p.Facet) == "profile" &&
					p.Variants == "rookery.featureconfig" && p.Method == 6 && len(p.Input) == 0
			})
			args := slices.IndexFunc(form.Fields, func(field viewsiface.FormField) bool {
				p := field.Parameters
				return c.names(method.Input, field.Path) == "arguments" && p != nil && c.names(method.Input, p.Facet) == "provisioner" && p.Method == 100 && slices.Equal(p.Input, []uint64{3})
			})
			if args < 0 {
				t.Errorf("%q does not ask for the selected provisioner's arguments", name)
			}
			if profile < 0 || config <= profile || config >= args {
				t.Errorf("%q needs the profile and its catalogue fields before the machine resources", name)
			}
		})
		if !found {
			t.Errorf("%q has no creation form", name)
		}
	}
	detail := views["machine"]
	if !slices.ContainsFunc(detail.Actions, func(e viewsiface.Element) bool {
		return e.Tag == viewsiface.ElementForm && e.Form.ID == "exec" && e.Form.Emphasis == viewsiface.EmphasisSecondary && !e.Form.Menu
	}) {
		t.Error("Run a command must be available directly on a machine")
	}
	record := newChecker(t, f, "machine", detail)
	for view, path := range map[string]string{"resource": "uri", "connections": "host"} {
		if !slices.ContainsFunc(linksOf(detail), func(link viewsiface.ViewLink) bool {
			if link.View != view || link.Present != viewsiface.PresentInline || link.Input == nil || len(link.Input.Set) != 1 || link.When == nil || link.When.Tag != viewsiface.ConditionHolds {
				return false
			}
			from := link.Input.Set[0].From
			return from.Tag == viewsiface.SourceItem && record.names(schema.Named(record.typeNamed("Machine")), from.Item) == path && slices.Equal(link.When.Holds.Item, from.Item)
		}) {
			t.Errorf("missing machine link to %s from %s", view, path)
		}
	}
	v := views["created"]
	c := newChecker(t, f, "created", v)
	for view, path := range map[string]string{"machine": "machine", "host": "host", "job": "job.id"} {
		if !slices.ContainsFunc(linksOf(v), func(link viewsiface.ViewLink) bool {
			if link.View != view || link.Input == nil || len(link.Input.Set) != 1 {
				return false
			}
			from := link.Input.Set[0].From
			return from.Tag == viewsiface.SourceInput && c.names(schema.Named(v.Input), from.Input) == path && (view != "job" || link.Present == viewsiface.PresentInline) && (view != "host" || link.When != nil)
		}) {
			t.Errorf("missing setup link to %s from %s", view, path)
		}
	}
}

// The entry and the record must use the live host signal, not the
// machine's power state (rookery.clients.views.host_connections).
func TestConnectionLinks(t *testing.T) {
	f := conform.Facet(interfaces.Hosts, "")
	views := authoredOf(t, f)
	for _, name := range []string{"", "of-space", "host", "connections"} {
		v := views[name]
		c := newChecker(t, f, name, v)
		info := schema.Named(c.typeNamed("HostInfo"))
		for _, view := range []string{"terminal", "desktop"} {
			if !slices.ContainsFunc(linksOf(v), func(link viewsiface.ViewLink) bool {
				if link.View != view || link.Facet == nil || link.Facet.Tag != viewsiface.SourceItem || c.names(info, link.Facet.Item) != "facet" || link.When == nil || link.When.Tag != viewsiface.ConditionCompare {
					return false
				}
				test := link.When.Compare
				return test.Source.Tag == viewsiface.SourceItem && c.names(info, test.Source.Item) == view+"Ready" && test.Value.Bool
			}) {
				t.Errorf("%q must bind %s to its host when ready", name, view)
			}
		}
	}
}

// A host invitation can set every first-boot option of the request
// (rookery.clients.views.host_invitation).
func TestHostInvitationFields(t *testing.T) {
	f := conform.Facet(interfaces.Hosts, "")
	v := authoredOf(t, f)[""]
	offered := map[uint64]bool{}
	conform.Each(v, func(form *viewsiface.Form) {
		if form.ID != "invite" {
			return
		}
		conform.Each(form, func(field *viewsiface.FormField) {
			if len(field.Path) == 1 {
				offered[field.Path[0]] = true
			}
		})
	})
	c := newChecker(t, f, "", v)
	for _, field := range f.Type(c.typeNamed("HostInviteRequest")).Fields {
		if !field.Removed() && !offered[field.Tag] {
			t.Errorf("invite omits %s", field.Name)
		}
	}
}

func TestAddSourceFields(t *testing.T) {
	f := conform.Facet(interfaces.Plugins, "")
	v := authoredOf(t, f)[""]
	c := newChecker(t, f, "", v)
	input := schema.Named(c.typeNamed("AddSource"))
	offered := map[string]bool{}
	var kinds []string
	conform.Each(v, func(form *viewsiface.Form) {
		if form.ID != "add" {
			return
		}
		for _, field := range form.Fields {
			name := c.names(input, field.Path)
			offered[name] = true
			if name == "kind" {
				for _, choice := range field.Choices {
					kinds = append(kinds, choice.Value.Text)
				}
			}
		}
	})
	if !slices.Equal(kinds, []string{"folder", "git", "release"}) {
		t.Errorf("add source offers %v", kinds)
	}
	for _, field := range f.Type(c.typeNamed("AddSource")).Fields {
		if !field.Removed() && !offered[field.Name] {
			t.Errorf("add source omits %s", field.Name)
		}
	}
}
