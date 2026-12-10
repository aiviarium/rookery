package interfaces_test

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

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
var authored = []struct {
	def   *interfaces.Def
	views map[string]struct {
		input string   // the TypeId's name, "" for none
		calls []string // in the order the view writes its elements
	}
}{
	{interfaces.Hosts, map[string]struct {
		input string
		calls []string
	}{
		"": {"", []string{
			"watch() by changed.id, removing removed",
			"apply(host<-item[id], check<-false)",
		}},
		"host": {"HostId", []string{
			"get(<-input[])",
			"apply(host<-input[], check<-false)",
			"remove(id<-input[], destroyMachine<-false)",
			"update(id<-input[])",
			"runAction(host<-input[])",
		}},
	}},
	{interfaces.Machines, map[string]struct {
		input string
		calls []string
	}{
		"": {"", []string{
			"list()",
			"destroy(<-item[id])",
		}},
		"machine": {"MachineId", []string{
			"get(<-input[])",
			"logs(id<-input[], tail<-literal, follow<-true)",
			"retry(<-input[])",
			"refresh(<-input[])",
			"setPower(id<-input[])",
			"exec(id<-input[])",
		}},
	}},
	{interfaces.Jobs, map[string]struct {
		input string
		calls []string
	}{
		"": {"", []string{
			"list()",
		}},
		"job": {"JobId", []string{
			"watch(id<-input[], log<-true)",
			"cancel(<-input[])",
			"retry(<-input[])",
		}},
	}},
}

func TestAuthoredViews(t *testing.T) {
	for _, a := range authored {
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
			for name, w := range a.views {
				v, err := viewsiface.Decode(raws[name])
				if err != nil {
					t.Fatalf("view %q: %v", name, err)
				}
				c := &checker{t: t, f: f, view: name, links: map[string]string{}}
				if w.input != "" {
					id := c.typeNamed(w.input)
					if v.Input != id {
						t.Fatalf("view %q takes the type %d, want %s (%d)", name, v.Input, w.input, id)
					}
				} else if v.Input != 0 {
					t.Fatalf("view %q takes the input type %d, want none", name, v.Input)
				}
				var input *schema.TypeRef
				if v.Input != 0 {
					r := schema.Named(v.Input)
					input = &r
				}
				c.elements(v.Body, input, nil)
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
			}
		})
	}
}

// Only the three facets author views; every other facet leaves its view to
// the hub (rookery.clients.views.derived_by_default).
func TestOnlyThreeFacetsAuthorViews(t *testing.T) {
	want := map[string]bool{"rookery.hosts": true, "rookery.machines": true, "rookery.jobs": true}
	for _, d := range interfaces.All() {
		f := conform.Facet(d, "")
		if got := len(viewsiface.Authored(f.Annotations)) > 0; got != want[d.Name] {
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
		if viewsiface.Title(a, "") == "" || viewsiface.Icon(a) == "" || viewsiface.Doc(a) == "" {
			t.Errorf("%s has the title %q, the icon %q and the doc %q", d.Name, viewsiface.Title(a, ""), viewsiface.Icon(a), viewsiface.Doc(a))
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
}

// checker walks a view's elements against the facet: every call names a
// method of the facet, every path leads through the type it starts from.
type checker struct {
	t     *testing.T
	f     *schema.Facet
	view  string
	calls []string
	// links maps the view each link opens to the type name of its input.
	links map[string]string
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
func (c *checker) call(call viewsiface.Call, input, item *schema.TypeRef) *schema.Method {
	c.t.Helper()
	m, _ := c.f.Method(call.Method)
	if m == nil {
		c.t.Fatalf("view %q calls the method %d, which the facet does not have", c.view, call.Method)
	}
	var sets []string
	for _, a := range call.Set {
		c.follow(m.Input, a.To, m.Name+"'s input")
		sets = append(sets, fmt.Sprintf("%s<-%s", c.names(m.Input, a.To), c.source(a.From, input, item)))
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

func (c *checker) source(s viewsiface.Source, input, item *schema.TypeRef) string {
	switch s.Tag {
	case viewsiface.SourceItem:
		if item == nil {
			c.t.Fatalf("view %q uses an item where there is none", c.view)
		}
		c.follow(*item, s.Path, "an item")
		return "item[" + c.names(*item, s.Path) + "]"
	case viewsiface.SourceInput:
		if input == nil {
			c.t.Fatalf("view %q uses an input where it takes none", c.view)
		}
		c.follow(*input, s.Path, "the input")
		return "input[" + c.names(*input, s.Path) + "]"
	}
	if s.Value.Tag == viewsiface.LiteralBool {
		return fmt.Sprint(s.Value.Bool)
	}
	return "literal"
}

func (c *checker) elements(body []viewsiface.Element, input, item *schema.TypeRef) {
	for _, e := range body {
		switch e.Tag {
		case viewsiface.ElementText:
		case viewsiface.ElementShow:
			c.show(e.Show, input, item)
		case viewsiface.ElementForm, viewsiface.ElementAction:
			c.call(e.Form.Call, input, item)
			if e.Form.Then != nil {
				c.link(*e.Form.Then, input, item)
			}
		case viewsiface.ElementLink:
			c.link(e.Link, input, item)
		case viewsiface.ElementGroup:
			c.elements(e.Group.Body, input, item)
		default:
			c.t.Fatalf("view %q has an element of the unknown variant %d", c.view, e.Tag)
		}
	}
}

// show checks what a Show draws and, for each item, its fields and the
// elements it holds.
func (c *checker) show(s viewsiface.Show, input, item *schema.TypeRef) {
	cur := item
	if s.Call != nil {
		m := c.call(*s.Call, input, item)
		out := m.Output
		if out.Kind == schema.RefStream {
			out = *out.Elem
			c.keys(s.Display, out)
		}
		cur = &out
	}
	if cur == nil || s.Display == nil {
		return
	}
	shown := *cur
	if s.Display.Path != nil {
		shown = c.follow(shown, s.Display.Path, "a display")
	}
	if shown.Kind == schema.RefList {
		shown = *shown.Elem
	}
	for _, p := range s.Display.Fields {
		c.follow(shown, p, "a field shown")
	}
	c.elements(s.Display.Each, input, &shown)
}

// keys writes the key and the remove of a display of a stream after its
// call, and holds a watch of things, whose items end the things there are
// with a synced marker, to one entry for each thing
// (sparrow.views.rendering.watched).
func (c *checker) keys(d *viewsiface.Display, item schema.TypeRef) {
	c.t.Helper()
	var by []string
	if d != nil && d.Key != nil {
		c.follow(item, d.Key, "a display's key")
		by = append(by, "by "+c.names(item, d.Key))
	}
	if d != nil && d.Remove != nil {
		c.follow(item, d.Remove, "a display's remove")
		by = append(by, "removing "+c.names(item, d.Remove))
	}
	if len(by) > 0 {
		c.calls[len(c.calls)-1] += " " + strings.Join(by, ", ")
		return
	}
	td := c.f.Type(c.settle(item).ID)
	if td == nil || td.Kind != schema.KindUnion {
		return
	}
	for _, v := range td.Fields {
		if v.Name == "synced" {
			c.t.Errorf("view %q shows the watch %s item by item: its display needs a key and a remove", c.view, td.Name)
		}
	}
}

// link checks a link's input: the type its view takes, set from values at
// hand.
func (c *checker) link(l viewsiface.ViewLink, input, item *schema.TypeRef) {
	in := ""
	if l.Input != nil {
		in = c.typeName(l.Input.Type)
		target := schema.Named(l.Input.Type)
		for _, a := range l.Input.Set {
			c.follow(target, a.To, "a link's input")
			c.source(a.From, input, item)
		}
	}
	c.links[l.View] = in
}
