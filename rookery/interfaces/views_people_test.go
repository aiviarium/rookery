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
	"rookery.audit":     {"": "", "recent": "", "of-subject": "Uri"},
	"rookery.notify":    {"": ""},
	"rookery.spaces":    {"": "", "home": "", "space": "SpaceId", "access": "SpaceId", "activity": "SpaceId", "documents": "SpaceId", "jobs": "SpaceId", "links": "SpaceId", "link": "Uri", "settings": "SpaceId"},
	"rookery.documents": {"": "", "of": "Uri", "document": "DocumentId"},
	"rookery.messages":  {"": "", "channels": "", "direct": "", "groups": "", "channel": "ChannelQuery", "new-channel": "SpaceId", "of-space": "SpaceId", "conversation": "ConversationId", "message": "MessageId", "thread": "MessageQuery"},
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

// callsOf is every call a view makes: of its elements, its forms' loads, its options and its undos.
func callsOf(v *viewsiface.View) []viewsiface.Call {
	var out []viewsiface.Call
	conform.Each(v, func(c *viewsiface.Call) { out = append(out, *c) })
	return out
}

// linksOf is every link a view leads through: those it writes, a collection's open, a card's open and a command's then.
func linksOf(v *viewsiface.View) []viewsiface.ViewLink {
	var out []viewsiface.ViewLink
	conform.Each(v, func(l *viewsiface.ViewLink) { out = append(out, *l) })
	return out
}

// commandsOf is every command a view offers, as buttons and as forms.
func commandsOf(v *viewsiface.View) []viewsiface.Command {
	var out []viewsiface.Command
	conform.Each(v, func(c *viewsiface.Command) { out = append(out, *c) })
	return out
}

// collectionsOf is every collection a view draws, those of its options too.
func collectionsOf(v *viewsiface.View) []viewsiface.Collection {
	var out []viewsiface.Collection
	conform.Each(v, func(c *viewsiface.Collection) { out = append(out, *c) })
	return out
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
			if main.Summary == "" {
				t.Error("the main view has no summary")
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
func (c *checker) platformCrossOf(l viewsiface.ViewLink, a at) platformCross {
	out := platformCross{view: l.View}
	if l.Facet.Tag == viewsiface.SourceValue && l.Facet.Value.Tag == viewsiface.LiteralText {
		out.facet = l.Facet.Value.Text
	}
	if l.Input == nil {
		return out
	}
	for _, x := range l.Input.Set {
		key, _ := c.typeOf(x.From, a)
		if x.From.Tag == viewsiface.SourceValue {
			out.key = schema.TypeString
		} else {
			out.key = builtin(typesOf(c.f), key)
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
			c := newChecker(t, f, name, v)
			c.check(v)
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
	for _, c := range collectionsOf(main) {
		if found == nil && c.Open != nil && c.Open.Facet == nil && c.Open.View == view {
			found = &c
		}
	}
	if found == nil {
		return 0, false
	}
	if found.Key == nil || found.Call == nil {
		return 0, true
	}
	c := newChecker(t, f, "", main)
	thing := c.settle(c.follow(c.call(*found.Call, at{}).Output, found.Path, "a picker"))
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
		for _, c := range callsOf(v) {
			out[c.Method] = true
		}
		for _, l := range linksOf(v) {
			if l.Facet == nil {
				open(l.View)
			}
		}
	}
	open("")
	return out
}

// drawn is every method a derived view of the facet has an element for, for a
// caller of a level: those of the main view and those of each thing's view.
func drawn(f *schema.Facet, level string) map[uint64]bool {
	allowed := callerAt(level)
	out := map[uint64]bool{}
	add := func(v *viewsiface.View) {
		for _, c := range callsOf(v) {
			out[c.Method] = true
		}
	}
	add(viewsiface.Derive(f, nil, allowed))
	for _, n := range viewsiface.ThingViews(f, allowed) {
		add(viewsiface.DeriveThing(f, n, allowed))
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
						// Only the server's local socket can recover an installation invite.
						if d.Name == "rookery.accounts" && m.Name == "firstAdmin" {
							continue
						}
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
					for _, c := range callsOf(viewsiface.Served(f, copyView(t, a), allowed)) {
						if m, _ := f.Method(c.Method); m != nil && !allowed(m) {
							t.Errorf("a caller who may use %s is served the call %s, which needs manage", d.Name, m.Name)
						}
					}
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
			for _, x := range commandsOf(v) {
				m, _ := f.Method(x.Call.Method)
				danger := x.Emphasis == viewsiface.EmphasisDanger
				destroys := viewsiface.EffectOf(m) == viewsiface.EffectDelete
				if (destroys || danger) && x.Confirm == "" {
					t.Errorf("%s's view %q makes the call %s, which destroys, without asking", d.Name, name, m.Name)
				}
				if danger && x.Confirm != "" && !strings.Contains(x.Confirm, "?") {
					t.Errorf("%s's view %q asks %q, which is no question", d.Name, name, x.Confirm)
				}
			}
		}
	}
}

// The list, the selected conversation and an explicit acknowledgement
// share the same keys (rookery.clients.views.space_channels).
func TestSpaceChannels(t *testing.T) {
	f := conform.Facet(interfaces.Messages, "")
	views := authoredOf(t, f)
	list := views["of-space"]
	c := newChecker(t, f, "of-space", list)
	c.check(list)
	want := []string{
		"channelAccess(space<-input[])", "createChannel(space<-input[])",
		"conversations(spaces<-input[], archived<-false)", "channelAccess(space<-input[], picked<-state[picked])",
	}
	if !slices.Equal(c.calls, want) {
		t.Fatalf("the space must not open the inbox or mark anything read: %v", c.calls)
	}
	cols := collectionsOf(list)
	if len(cols) != 1 || cols[0].Select == nil || cols[0].Select.Many {
		t.Fatal("a space selects one channel")
	}
	selected := cols[0].Select.State
	open := cols[0].Open
	if list.Title != "Channels" || open == nil || open.View != "channel" || open.Input == nil ||
		open.Input.Type != c.typeNamed("ChannelQuery") || len(open.Input.Set) != 2 {
		t.Fatal("a direct link carries the space and channel")
	}
	query := schema.Named(open.Input.Type)
	space, picked := open.Input.Set[0], open.Input.Set[1]
	if c.names(query, space.To) != "space" || space.From.Tag != viewsiface.SourceInput || len(space.From.Input) != 0 ||
		c.names(query, picked.To) != "picked" || picked.From.Tag != viewsiface.SourceItem ||
		c.names(schema.Named(c.typeNamed("Conversation")), picked.From.Item) != "id" {
		t.Fatal("a direct link must use the current space and the chosen id")
	}
	direct := views["channel"]
	check := newChecker(t, f, "channel", direct)
	check.check(direct)
	if !slices.Equal(check.calls, []string{"channelAccess(<-input[])"}) {
		t.Fatalf("direct open must first check access: %v", check.calls)
	}
	for _, v := range []*viewsiface.View{list, direct} {
		links := linksOf(v)
		i := slices.IndexFunc(links, func(l viewsiface.ViewLink) bool { return l.View == "conversation" })
		if i < 0 || links[i].Input == nil || links[i].Input.Type != c.states[selected].ID || len(links[i].Input.Set) != 1 {
			t.Fatal("the selected channel must open by ConversationId")
		}
		set := links[i].Input.Set[0]
		if set.From.Tag != viewsiface.SourceItem || c.names(schema.Named(c.typeNamed("ChannelAccess")), set.From.Item) != "selected" || len(set.To) != 0 {
			t.Fatal("the conversation must open by the selection checked against the space")
		}
		denied := viewsiface.Served(f, v, func(m *schema.Method) bool { return m.Name != "channelAccess" })
		if slices.ContainsFunc(linksOf(denied), func(l viewsiface.ViewLink) bool { return l.View == "conversation" }) ||
			(v == list && len(collectionsOf(denied)) != 1) {
			t.Fatal("without the space check keep the list but never open the unchecked selection")
		}
	}
	v := views["conversation"]
	c = newChecker(t, f, "conversation", v)
	c.check(v)
	if !slices.Contains(c.calls, "markRead(conversation<-input[], seq<-item[lastSeq])") {
		t.Fatalf("mark read must stop at the last sequence shown: %v", c.calls)
	}
	pressed := 0
	conform.Each(v, func(a *viewsiface.Action) {
		if a.Call != nil {
			if m, _ := f.Method(a.Call.Method); m.Name == "markRead" {
				pressed++
			}
		}
	})
	if pressed != 1 {
		t.Fatalf("%d mark read actions", pressed)
	}
	for name, read := range map[string]string{"conversation": "conversation", "thread": "message"} {
		denied := viewsiface.Served(f, views[name], func(m *schema.Method) bool { return m.Name != read })
		if calls := callsOf(denied); len(calls) != 0 {
			t.Errorf("%s reads or writes after losing its conversation: %v", name, calls)
		}
	}
}

// A document that cannot be read as text still has its ordinary byte
// download and versions. Neither a content block nor a form loads it as text.
func TestDocumentContent(t *testing.T) {
	f := conform.Facet(interfaces.Documents, "")
	v := authoredOf(t, f)["document"]
	c := newChecker(t, f, "document", v)
	info := schema.Named(c.typeNamed("DocumentInfo"))
	check := func(w *viewsiface.Condition) {
		t.Helper()
		if w == nil || w.Tag != viewsiface.ConditionCompare || w.Compare.Source.Tag != viewsiface.SourceItem ||
			c.names(info, w.Compare.Source.Item) != "canReadText" || w.Compare.Value.Tag != viewsiface.LiteralBool || !w.Compare.Value.Bool ||
			w.Compare.Op != 0 && w.Compare.Op != viewsiface.OpEquals {
			t.Fatalf("text command needs a true canReadText: %+v", w)
		}
	}
	text := 0
	isText := func(call *viewsiface.Call) bool {
		if call == nil {
			return false
		}
		m, _ := f.Method(call.Method)
		return m.Name == "readText"
	}
	conform.Each(v, func(b *viewsiface.Content) {
		if isText(b.Call) {
			check(b.When)
			text++
		}
	})
	conform.Each(v, func(form *viewsiface.Form) {
		if isText(form.Load) {
			if form.When == nil || form.When.Tag != viewsiface.ConditionAll || len(form.When.All) < 2 {
				t.Fatal("edit needs both text and access")
			}
			check(&form.When.All[0])
			text++
		}
	})
	if text != 2 {
		t.Fatalf("%d guarded text calls", text)
	}
	noText := viewsiface.Served(f, v, func(m *schema.Method) bool { return m.Name != "readText" })
	left := map[string]bool{}
	for _, call := range callsOf(noText) {
		m, _ := f.Method(call.Method)
		left[m.Name] = true
	}
	if left["readText"] || left["editText"] || !left["get"] || !left["read"] || !left["versions"] {
		t.Fatalf("without readText: %v", left)
	}
}

// Keep channels, direct conversations and groups separate. Each opens
// the conversation by its id (rookery.clients.views.conversation_lists).
func TestConversationLists(t *testing.T) {
	f := conform.Facet(interfaces.Messages, "")
	views := authoredOf(t, f)
	for name, kind := range map[string]string{"channels": "channel", "direct": "direct", "groups": "group"} {
		v := views[name]
		c := newChecker(t, f, name, v)
		c.check(v)
		cols := collectionsOf(v)
		if len(cols) != 1 || cols[0].Call == nil || len(cols[0].Call.Set) != 2 || cols[0].Call.Set[0].From.Value.Text != kind ||
			!slices.Contains(c.calls, "conversations(kinds<-literal, archived<-false)") {
			t.Fatalf("the %s list must query just its kind", name)
		}
		col := cols[0]
		conv := schema.Named(c.typeNamed("Conversation"))
		if col.Item == nil || c.names(conv, col.Item.Title) != "label" || col.Open == nil || col.Open.View != "conversation" ||
			col.Open.Input == nil || len(col.Open.Input.Set) != 1 || col.Open.Input.Set[0].From.Tag != viewsiface.SourceItem ||
			c.names(conv, col.Open.Input.Set[0].From.Item) != "id" {
			t.Fatalf("the %s list must show the label and open by id", name)
		}
	}
}
