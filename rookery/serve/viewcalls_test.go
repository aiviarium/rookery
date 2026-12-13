package serve_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/viewsiface"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	mstore "github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/rk"
)

// authored are the facets whose authored views the test draws, apart from
// rookery.host, whose facet a host brings, and rookery.local, which only the
// local socket publishes (rookery/interfaces checks their views as values).
var authored = []string{
	"rookery.hosts", "rookery.machines", "rookery.provisioners", "rookery.jobs", "rookery.profiles", "rookery.plugins",
	"rookery.services", "rookery.server", "rookery.release", "rookery.catalogue",
}

// What a person enters in each form of the authored views, by facet and
// method: the fields its view leaves to them.
// An entry with the key "" is the form's whole input, for a form of one value; the form of a host's profile and
// the form that makes a machine name the host the test makes, which the test fills in.
var entered = map[string]map[string]any{
	"rookery.hosts.add":             {"name": "bench-2", "type": "managed", "target": map[string]any{"address": "127.0.0.1:1"}, "hostKey": "SHA256:bWFkZS11cC1ob3N0LWtleQ"},
	"rookery.hosts.probe":           {"address": "127.0.0.1:1"},
	"rookery.hosts.invite":          {"name": "bench-3", "type": "managed"},
	"rookery.hosts.rollout":         {"batch": 1, "stopOnFailure": true},
	"rookery.hosts.updateRookeryd":  {"force": false},
	"rookery.hosts.apply":           {},
	"rookery.hosts.update":          {"name": "studio-2"},
	"rookery.hosts.runAction":       {"plugin": "rookery", "feature": "toolchains", "action": "refresh"},
	"rookery.hosts.remove":          {"destroyMachine": false},
	"rookery.profiles.get":          {},
	"rookery.profiles.put":          {},
	"rookery.profiles.check":        {},
	"rookery.profiles.savePackages": {"selected": []any{"apt:evince"}, "apt": []any{"studio-cli"}},
	"rookery.machines.create":       {"name": "bench-2", "provisioner": "host.0123456789abcdef0123456789abcdef.prov.incus.container", "arguments": map[string]any{}},
	"rookery.machines.setPower":     {"state": "stopped"},
	"rookery.machines.exec":         {"command": []any{"true"}},
	"rookery.jobs.list":             {},
	"rookery.jobs.log":              {},
	"rookery.plugins.add":           {"kind": "folder", "location": "/srv/made-up-plugins"},
	"rookery.plugins.upload":        {},
	"rookery.plugins.check":         {},
	"rookery.plugins.review":        {},
	"rookery.plugins.install":       {},
	"rookery.plugins.accept":        {"commit": "0123456789abcdef0123456789abcdef01234567", "plugins": []any{}},
	"rookery.plugins.set":           {},
	"rookery.plugins.trust":         {"keys": []any{}},
	"rookery.services.create":       {"name": "web", "spec": map[string]any{"image": "nginx:1.27", "command": []any{}, "entrypoint": []any{}, "env": []any{}, "ports": []any{}, "mounts": []any{}, "files": []any{}}},
	"rookery.server.backup":         {},
	"rookery.server.upgrade":        {},
	"rookery.server.setEdgeAddress": {"": "192.0.2.10"},
	"rookery.server.move":           {"to": "https://hub.example.test:7443"},
	"rookery.catalogue.search":      {"text": "ripgrep", "source": "apt"},
	"rookery.catalogue.list":        {},
}

// notPressed are the forms the test makes no call for, by method, and why.
var notPressed = map[string]string{
	"rookery.server.uploadBackup": "an upload goes as bytes, which this renderer does not send",
}

// Each authored view is opened as a renderer that works in JSON opens it, and
// every call it leads to is made through the hub's HTTP bridge, with the
// view's sets resolved from the items it shows, the inputs its links build
// and what a person enters in its forms
// (rookery.clients.views.views_tested_as_values). A call may fail, as the
// apply of a host that is offline does, but only at its facet, with
// Rookery's error detail (rookery.topology.detail_on_every_error); a
// refusal before the facet, such as the JSON form's of an input the view
// leaves incomplete, fails the test.
func TestViewCallsReachTheirFacets(t *testing.T) {
	e := testenv.New(t)
	o := e.ServeOptions()
	e.Serve(o, true)
	// A host, a machine on it and a job, so each list has an item to act on.
	h, err := o.State.Hosts().Create(e.Ctx, rk.Host{Name: "studio", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	m := mstore.Machine{ID: mstore.NewID(), Name: "bench", Provisioner: hosts.NodeID(h.ID) + ".prov.incus.container",
		Host: &h.ID, State: "running", Arguments: map[string]any{}, CreatedAt: time.Now()}
	if err := (mstore.Store{P: o.State}).Put(e.Ctx, m); err != nil {
		t.Fatal(err)
	}
	if _, err := o.State.Jobs().Enqueue(e.Ctx, api.NewJob{Kind: "rookery.test.idle", Subject: "host://" + hex.EncodeToString(h.ID[:]),
		CreatedBy: testenv.AdminPrincipal}); err != nil {
		t.Fatal(err)
	}

	entered["rookery.profiles.get"][""] = uuidString(h.ID)
	entered["rookery.machines.create"]["provisioner"] = m.Provisioner
	entered["rookery.services.create"]["host"] = uuidString(h.ID)

	r := &renderer{t: t, e: e, srv: e.Bridge(), cli: e.Client(testenv.AdminToken), opened: map[string]bool{}, state: map[string]any{"rookery.profiles.host": uuidString(h.ID)}}
	for _, f := range authored {
		e.Eventually("the hub lists "+f, func() bool { return testenv.Sees(r.cli, f) })
		r.open(f, "", nil)
	}
	r.press()
	// Every view was opened, the named ones from the lists' links.
	for _, v := range []string{"rookery.hosts host", "rookery.machines machine", "rookery.jobs job"} {
		if !r.openedView(v) {
			t.Errorf("no link opened the view %s", v)
		}
	}
	t.Logf("the calls:\n%s", strings.Join(r.calls, "\n"))
}

// renderer draws nothing: it opens views, follows their links and makes
// their calls, as sparrow.views.rendering says.
type renderer struct {
	t      *testing.T
	e      *testenv.Env
	srv    *httptest.Server
	cli    *node.Node
	opened map[string]bool
	state  map[string]any // values a person enters in the view, by facet and state name
	// platform has the facets under test be the platform's, and skip names
	// a section of the derived rest that is not pressed.
	platform bool
	skip     string
	presses  []press
	calls    []string
	// pressing is set while the forms and actions are pressed. Opening a view makes calls on what a link or a
	// list gave, which exists, so a view's call that finds nothing is a view that keys the wrong thing.
	pressing bool
}

// foundNothing are the calls that may find nothing where a view opens, and why.
var foundNothing = map[string]string{
	"rookery.provisioners.get":   "the machine of the test names a provisioner of a host that is not linked in it",
	"rookery.provisioners.check": "likewise",
}

// callOf is the facet and method of a call as r.calls writes it.
func callOf(what string) string { return strings.Fields(what)[0] }

// press is a form or an action, pressed after every view was looked at.
type press struct {
	run     func()
	removal bool // its method has the effect delete, which ends what the others act on
}

// press presses the forms and actions in the order they were drawn, and the removals last: a person
// presses buttons after looking, and a removal ends what the others act on.
func (r *renderer) press() {
	r.pressing = true
	defer func() { r.pressing = false }()
	for _, removals := range []bool{false, true} {
		for _, p := range r.presses {
			if p.removal == removals {
				p.run()
			}
		}
	}
}

// uuidString is an id as the JSON form writes a UUID.
func uuidString(id [16]byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// typed is a value in the JSON form with its type.
type typed struct {
	ref schema.TypeRef
	v   any
}

// at is what a view's sources read: its input and the item at hand. A collection's search text is not in the
// call until a person types, so a view that opens on a call that needs it fails.
type at struct {
	input, item *typed
	state       map[string]typed
}

func (r *renderer) openedView(facetView string) bool {
	for k := range r.opened {
		if strings.HasPrefix(k, facetView+" ") {
			return true
		}
	}
	return false
}

// open opens a view once for each input, from the hub's sparrow.views.
func (r *renderer) open(facet, view string, input *typed) {
	r.t.Helper()
	in := []byte("null")
	if input != nil {
		in, _ = json.Marshal(input.v)
	}
	key := facet + " " + view + " " + string(in)
	if r.opened[key] {
		return
	}
	r.opened[key] = true
	ctx, cancel := context.WithTimeout(r.e.Ctx, 15*time.Second)
	defer cancel()
	s := r.cli.Session()
	req := cbor.AppendText(cbor.AppendText(cbor.AppendArrayHead(nil, 2), facet), view)
	cc, err := s.OpenRaw(ctx, session.RawRequest{FacetID: s.PeerFacet(viewsiface.FacetName).ID, MethodID: viewsiface.MethodOpen, Input: req}, nil)
	if err != nil {
		r.t.Fatalf("open %s %q: %v", facet, view, err)
	}
	msg, err := cc.RecvRaw(ctx)
	if err != nil {
		r.t.Fatalf("open %s %q: %v", facet, view, err)
	}
	item, ok := msg.Message.(*wire.Item)
	if !ok {
		r.t.Fatalf("open %s %q: got %T, want a view", facet, view, msg.Message)
	}
	u, err := viewsiface.DecodeUpdate(item.Value)
	if err != nil {
		r.t.Fatal(err)
	}
	if u.Tag != viewsiface.UpdateView {
		r.t.Fatal("the first view update is not a view")
	}
	v := &u.View
	f := s.PeerFacet(facet)
	if input != nil && input.ref.ID == 0 {
		// A link from another facet: the view's own input type takes the value.
		input = &typed{schema.Named(v.Input), input.v}
	}
	if (v.Input == 0) != (input == nil) || (input != nil && input.ref.ID != v.Input) {
		r.t.Fatalf("%s %q takes the input type %d, and a link opened it with %v", facet, view, v.Input, input)
	}
	a := at{input: input, state: map[string]typed{}}
	for _, st := range v.State {
		var val any
		if st.Initial != nil {
			val, _ = source(f, *st.Initial, a)
		}
		if enteredValue, ok := r.state[facet+"."+st.Name]; ok {
			val = enteredValue
		}
		if val != nil {
			a.state[st.Name] = typed{ref: schema.Named(st.Type), v: val}
		}
	}
	r.elements(f, v.Actions, a)
	body := v.Body
	// The section the hub appends of the methods the view names nowhere is drawn by the hub, not by the view.
	if n := len(body); v.Rest != "" && n > 0 && body[n-1].Tag == viewsiface.ElementSection && body[n-1].Section.Title == v.Rest {
		body = body[:n-1]
	}
	r.elements(f, body, a)
}

func (r *renderer) elements(f *schema.Facet, body []viewsiface.Element, a at) {
	for _, el := range body {
		if common := el.Common(); common != nil && common.When != nil && common.When.Tag == viewsiface.ConditionHolds {
			if _, ok := source(f, common.When.Holds, a); !ok {
				continue
			}
		}
		switch el.Tag {
		case viewsiface.ElementShow:
			r.show(f, el.Show, a)
		case viewsiface.ElementForm, viewsiface.ElementAction:
			el := el
			call := el.Action.Call
			if el.Tag == viewsiface.ElementForm {
				call = el.Form.Call
			}
			if call == nil { // An action may only change local state.
				continue
			}
			m, _ := f.Method(call.Method)
			r.presses = append(r.presses, press{removal: viewsiface.EffectOf(m) == viewsiface.EffectDelete, run: func() {
				if why := notPressed[f.Name+"."+m.Name]; why != "" {
					r.calls = append(r.calls, f.Name+"."+m.Name+" is not pressed: "+why)
					return
				}
				more := map[string]any{}
				if el.Tag == viewsiface.ElementForm {
					// An edit starts from the thing as it is, and what a person enters replaces that.
					if el.Form.Load != nil {
						for _, loaded := range r.values(f, el.Form.Load, nil, a) {
							for _, i := range el.Form.Initial {
								if v, ok := source(f, i.From, at{input: a.input, item: &loaded, state: a.state}); ok && len(i.To) > 0 {
									put(f, m.Input, more, i.To, v)
								}
							}
						}
					}
					entry := entered[f.Name+"."+m.Name]
					if entry == nil {
						r.t.Errorf("the test enters nothing in the form of %s.%s", f.Name, m.Name)
					}
					maps.Copy(more, entry)
					// A field supplied by the view is fixed, even if another form of the same method asks for it.
					for _, assignment := range call.Set {
						if len(assignment.To) == 1 {
							delete(more, field(f, m.Input, assignment.To[0]).Name)
						}
					}
				}
				r.call(f, *call, a, more)
			}})
		case viewsiface.ElementLink:
			r.link(f, el.Link, a)
		case viewsiface.ElementSection:
			if r.skip != "" && el.Section.Title == r.skip {
				continue
			}
			r.elements(f, el.Section.Actions, a)
			r.elements(f, el.Section.Body, a)
		case viewsiface.ElementGrid:
			r.elements(f, el.Grid.Body, a)
		case viewsiface.ElementMenu:
			r.elements(f, el.Menu.Items, a)
		case viewsiface.ElementStack:
			r.elements(f, el.Stack.Body, a)
		case viewsiface.ElementSplit:
			for _, p := range el.Split.Panes {
				r.elements(f, p.Body, a)
			}
		case viewsiface.ElementNotice:
			r.elements(f, el.Notice.Actions, a)
		case viewsiface.ElementCard:
			if el.Card.Open != nil {
				r.link(f, *el.Card.Open, a)
			}
			r.elements(f, el.Card.Actions, a)
			r.elements(f, el.Card.Body, a)
		case viewsiface.ElementTabs:
			for _, t := range el.Tabs.Tabs {
				r.elements(f, t.Actions, a)
				r.elements(f, t.Body, a)
			}
		case viewsiface.ElementCollection:
			c := el.Collection
			if r.needsFilters(f, c) {
				// It asks for its filters first, and makes no call until a person has set them.
				continue
			}
			r.elements(f, c.Commands, a)
			for _, thing := range r.values(f, c.Call, c.Path, a) {
				if c.Select != nil && !c.Select.Many {
					if key, ok := walk(f, thing, c.Key); ok {
						a.state[c.Select.State] = key
					}
				}
				r.references(f, thing, c.Columns)
				in := at{input: a.input, state: a.state, item: &thing}
				if c.Open != nil {
					r.link(f, *c.Open, in)
				}
				r.elements(f, c.Actions, in)
				r.elements(f, c.Each, in)
			}
			if c.Add != nil {
				r.elements(f, []viewsiface.Element{{Tag: viewsiface.ElementForm, Form: *c.Add}}, a)
			}
		case viewsiface.ElementRecord:
			for _, v := range r.values(f, el.Record.Call, el.Record.Path, a) {
				for _, g := range el.Record.Groups {
					r.references(f, v, g.Fields)
				}
				r.elements(f, el.Record.Actions, at{input: a.input, state: a.state, item: &v})
			}
		case viewsiface.ElementContent:
			r.values(f, el.Content.Call, el.Content.Path, a)
		case viewsiface.ElementMetric:
			r.values(f, el.Metric.Call, el.Metric.Path, a)
		}
	}
}

// values are the things an element's call gives, or the item at hand, at its
// path: each item of a list, each item of a stream that reaches the path, or
// the one value.
func (r *renderer) values(f *schema.Facet, c *viewsiface.Call, path []uint64, a at) []typed {
	var results []typed
	if c == nil {
		if a.item != nil {
			results = append(results, *a.item)
		}
	} else {
		m, _ := f.Method(c.Method)
		out := m.Output
		if out.Kind == schema.RefStream {
			out = *out.Elem
		}
		for _, v := range r.call(f, *c, a, nil) {
			results = append(results, typed{out, v})
		}
	}
	var things []typed
	for _, v := range results {
		part, ok := walk(f, v, path)
		if !ok {
			continue
		}
		if l := settle(f, part.ref); l.Kind == schema.RefList {
			items, _ := part.v.([]any)
			for _, it := range items {
				things = append(things, typed{*l.Elem, it})
			}
			continue
		}
		things = append(things, part)
	}
	return things
}

// show makes a show's call and draws each result's display, or draws the
// item at hand.
func (r *renderer) show(f *schema.Facet, s viewsiface.Show, a at) {
	if s.Call == nil {
		if a.item != nil {
			r.display(f, s.Display, a, *a.item)
		}
		return
	}
	m, _ := f.Method(s.Call.Method)
	out := m.Output
	if out.Kind == schema.RefStream {
		out = *out.Elem
	}
	for _, v := range r.call(f, *s.Call, a, nil) {
		r.display(f, s.Display, a, typed{out, v})
	}
}

// display draws the elements of a display's each with every item its path
// reaches; a path that reaches nothing draws nothing.
func (r *renderer) display(f *schema.Facet, d *viewsiface.Display, a at, v typed) {
	if d == nil {
		return
	}
	part, ok := walk(f, v, d.Path)
	if !ok {
		return
	}
	items := []any{part.v}
	if l := settle(f, part.ref); l.Kind == schema.RefList {
		items, _ = part.v.([]any)
		part.ref = *l.Elem
	}
	for _, it := range items {
		r.references(f, typed{part.ref, it}, d.Fields)
		r.elements(f, d.Each, at{input: a.input, state: a.state, item: &typed{part.ref, it}})
	}
}

// needsFilters says whether a collection waits for a person to set its filters: one of them fills a part of
// the call's input that is required and not a list or a map (sparrow.views.rendering.collection_filters).
func (r *renderer) needsFilters(f *schema.Facet, c viewsiface.Collection) bool {
	if c.Call == nil {
		return false
	}
	m, _ := f.Method(c.Call.Method)
	for _, fl := range c.Filters {
		ref := m.Input
		for i, tag := range fl.Path {
			x := field(f, ref, tag)
			if x == nil {
				return false
			}
			if i == len(fl.Path)-1 {
				kind := settle(f, x.Type).Kind
				if x.Flags&schema.FieldOptional == 0 && kind != schema.RefList && kind != schema.RefMap {
					return true
				}
			}
			ref = x.Type
		}
	}
	return false
}

// references opens the view of what each shown field refers to, with the field's value as its key, as a renderer
// draws a reference: the first ref whose prefix the value starts with, for each key of a list of them
// (sparrow.views.descriptions.references).
func (r *renderer) references(f *schema.Facet, v typed, paths [][]uint64) {
	types := f.TypeIndex()
	for _, p := range paths {
		if len(p) == 0 {
			continue
		}
		parent, ok := walk(f, v, p[:len(p)-1])
		o, _ := parent.v.(map[string]any)
		fl := field(f, parent.ref, p[len(p)-1])
		if !ok || o == nil || fl == nil || o[fl.Name] == nil {
			continue
		}
		refs := viewsiface.FieldRefs(types, fl)
		if len(refs) == 0 {
			continue
		}
		keys, ok := o[fl.Name].([]any)
		if !ok {
			keys = []any{o[fl.Name]}
		}
		for _, k := range keys {
			key, _ := k.(string)
			for _, ref := range refs {
				if strings.HasPrefix(key, ref.Prefix) {
					if testenv.Sees(r.cli, ref.Facet) {
						r.open(ref.Facet, ref.View, &typed{v: k})
					}
					break
				}
			}
		}
	}
}

func (r *renderer) link(f *schema.Facet, l viewsiface.ViewLink, a at) {
	facet := f.Name
	if l.Facet != nil {
		name, ok := source(f, *l.Facet, a)
		if s, _ := name.(string); !ok || s == "" {
			r.t.Errorf("%s: the link to %q names no facet from what is at hand", f.Name, l.View)
			return
		}
		facet = name.(string)
		// A renderer draws the label alone where the caller sees no such facet, as a host's that is not connected
		// (sparrow.views.rendering.unlisted_facet).
		if !testenv.Sees(r.cli, facet) {
			return
		}
	}
	var in *typed
	switch {
	case l.Input != nil && facet != f.Name:
		// Another facet's view takes one value of a built-in type, which the view's own input types.
		if len(l.Input.Set) != 1 || len(l.Input.Set[0].To) != 0 {
			r.t.Errorf("%s: the link to %s %q sets its input other than from one value", f.Name, facet, l.View)
			return
		}
		x, ok := source(f, l.Input.Set[0].From, a)
		if !ok {
			r.t.Errorf("%s: the link to %s %q has no key at hand", f.Name, facet, l.View)
			return
		}
		in = &typed{v: x}
	case l.Input != nil:
		ref := schema.Named(l.Input.Type)
		in = &typed{ref, r.fill(f, ref, l.Input.Set, a, "the link to "+l.View)}
	}
	r.open(facet, l.View, in)
}

// fill builds a value of a type from sets (sparrow.views.model.inputs).
func (r *renderer) fill(f *schema.Facet, ref schema.TypeRef, set []viewsiface.Assign, a at, what string) any {
	var v any
	if isStruct(f, ref) {
		v = map[string]any{}
	} else if settle(f, ref).Kind == schema.RefList {
		v = []any{}
	}
	for _, s := range set {
		src, ok := source(f, s.From, a)
		if !ok {
			r.t.Errorf("%s: %s sets a part from a value the item or input at hand lacks", f.Name, what)
			continue
		}
		v = put(f, ref, v, s.To, src)
	}
	return v
}

// call makes a call through the bridge, and answers its result or the items
// a stream sent within a moment.
func (r *renderer) call(f *schema.Facet, c viewsiface.Call, a at, more map[string]any) []any {
	r.t.Helper()
	m, _ := f.Method(c.Method)
	in := r.fill(f, m.Input, c.Set, a, m.Name)
	for k, v := range more {
		if k == "" {
			// A form that asks for the whole input.
			in = v
			continue
		}
		in.(map[string]any)[k] = v
	}
	body, _ := json.Marshal(in)
	what := f.Name + "." + callName(f, m.ID) + " " + string(body)
	r.calls = append(r.calls, what)
	stream := m.Output.Kind == schema.RefStream
	timeout := 15 * time.Second
	if stream {
		// A stream that sends nothing for a while was taken and is open.
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.e.Ctx, timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, r.srv.URL+"/sparrow/call/"+f.Name+"/"+callName(f, m.ID), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testenv.AdminToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		if stream && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil
		}
		r.t.Fatalf("%s: %v", what, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var p problem
		_ = json.NewDecoder(resp.Body).Decode(&p)
		r.failed(what, p)
		return nil
	}
	if viewsiface.IsDownload(f.TypeIndex(), m) {
		// A download answers its bytes, and what else the output holds in the Sparrow-Output header
		// (sparrow.views.rendering.calls.downloads).
		var rest any
		if h := resp.Header.Get("Sparrow-Output"); h == "" {
			r.t.Fatalf("%s answered a download with no Sparrow-Output header", what)
		} else if err := json.Unmarshal([]byte(h), &rest); err != nil {
			r.t.Fatalf("%s answered the header %q: %v", what, h, err)
		}
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			r.t.Fatalf("%s: %v", what, err)
		}
		return []any{rest}
	}
	if !stream {
		var v any
		noOutput := m.Output.Kind == schema.RefNamed && m.Output.ID == schema.TypeUnit
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil && (!errors.Is(err, io.EOF) || !noOutput) {
			r.t.Fatalf("%s answered no JSON: %v", what, err)
		}
		return []any{v}
	}
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			select {
			case lines <- append([]byte(nil), sc.Bytes()...):
			case <-ctx.Done():
				return
			}
		}
	}()
	var items []any
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				return items
			}
			var v any
			if err := json.Unmarshal(line, &v); err != nil {
				r.t.Fatalf("%s sent %q: %v", what, line, err)
			}
			if o, ok := v.(map[string]any); ok && len(o) == 1 && o["error"] != nil {
				var p problem
				b, _ := json.Marshal(o["error"])
				_ = json.Unmarshal(b, &p)
				r.failed(what, p)
				return items
			}
			items = append(items, v)
		case <-time.After(300 * time.Millisecond):
			return items
		}
	}
}

// problem is the bridge's application/problem+json.
type problem struct {
	Code    string `json:"code"`
	Detail  string `json:"detail"`
	Details any    `json:"details"`
}

// failed accepts a failure only from the facet, which carries an error detail.
func (r *renderer) failed(what string, p problem) {
	r.t.Helper()
	// The platform's facets carry no error detail, and the bridge's refusals name the JSON path they refuse.
	if p.Details == nil && (!r.platform || strings.HasPrefix(p.Detail, "$")) {
		r.t.Errorf("%s was refused before its facet: %s: %s", what, p.Code, p.Detail)
		return
	}
	if !r.pressing && p.Code == "not_found" && foundNothing[callOf(what)] == "" {
		r.t.Errorf("%s found nothing, though a view opened from what a link or a list gave: %s", what, p.Detail)
	}
	r.calls[len(r.calls)-1] += "  -> " + p.Code + ": " + p.Detail
}

// callName is the method's name in the bridge's route: alone where no other method of the facet has it, else
// with its service's name and a dot before it.
func callName(f *schema.Facet, id uint64) string {
	count := map[string]int{}
	for _, s := range f.Services {
		for _, m := range s.Methods {
			count[m.Name]++
		}
	}
	for _, s := range f.Services {
		for _, m := range s.Methods {
			if m.ID == id {
				if count[m.Name] > 1 {
					return s.Name + "." + m.Name
				}
				return m.Name
			}
		}
	}
	return ""
}

func source(f *schema.Facet, s viewsiface.Source, a at) (any, bool) {
	var from *typed
	var path []uint64
	switch s.Tag {
	case viewsiface.SourceItem:
		from, path = a.item, s.Item
	case viewsiface.SourceInput:
		from, path = a.input, s.Input
	case viewsiface.SourceState:
		state, ok := a.state[s.State.Name]
		if !ok {
			return nil, false
		}
		from, path = &state, s.State.Path
	case viewsiface.SourceValue:
		switch s.Value.Tag {
		case viewsiface.LiteralBool:
			return s.Value.Bool, true
		case viewsiface.LiteralInt:
			return s.Value.Int, true
		}
		return s.Value.Text, true
	}
	if from == nil {
		return nil, false
	}
	v, ok := walk(f, *from, path)
	return v.v, ok
}

// walk follows a path of tags through a value's structs and unions.
func walk(f *schema.Facet, v typed, path []uint64) (typed, bool) {
	for _, tag := range path {
		o, ok := v.v.(map[string]any)
		fl := field(f, v.ref, tag)
		if !ok || fl == nil || o[fl.Name] == nil {
			return typed{}, false
		}
		v = typed{fl.Type, o[fl.Name]}
	}
	return v, true
}

// put sets the part of v a path of tags reaches, making the structs and
// union variants on the way.
func put(f *schema.Facet, ref schema.TypeRef, v any, path []uint64, x any) any {
	if len(path) == 0 {
		// A value of the type of a list's items is added to the list, after those the assignments before it
		// added (sparrow.views.model.assign_items).
		if _, isList := x.([]any); !isList && settle(f, ref).Kind == schema.RefList {
			items, _ := v.([]any)
			return append(items, x)
		}
		return x
	}
	o, _ := v.(map[string]any)
	if o == nil {
		o = map[string]any{}
	}
	fl := field(f, ref, path[0])
	o[fl.Name] = put(f, fl.Type, o[fl.Name], path[1:], x)
	return o
}

func field(f *schema.Facet, ref schema.TypeRef, tag uint64) *schema.Field {
	ref = settle(f, ref)
	if td := f.Type(ref.ID); ref.Kind == schema.RefNamed && td != nil {
		return td.Field(tag)
	}
	return nil
}

func isStruct(f *schema.Facet, ref schema.TypeRef) bool {
	ref = settle(f, ref)
	td := f.Type(ref.ID)
	return ref.Kind == schema.RefNamed && td != nil && td.Kind == schema.KindStruct
}

// settle passes through aliases and optionals.
func settle(f *schema.Facet, r schema.TypeRef) schema.TypeRef {
	for {
		switch td := f.Type(r.ID); {
		case r.Kind == schema.RefOptional:
			r = *r.Elem
		case r.Kind == schema.RefNamed && td != nil && td.Kind == schema.KindAlias:
			r = td.Target
		default:
			return r
		}
	}
}
