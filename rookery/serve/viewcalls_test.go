package serve_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// What a person enters in each form of the authored views, by facet and
// method: the fields its view leaves to them.
var entered = map[string]map[string]any{
	"rookery.hosts.add":         {"name": "bench-2", "type": "managed", "target": map[string]any{"address": "127.0.0.1:1"}, "hostKey": "SHA256:bWFkZS11cC1ob3N0LWtleQ"},
	"rookery.hosts.invite":      {"name": "bench-3", "type": "managed"},
	"rookery.hosts.update":      {"name": "studio-2"},
	"rookery.hosts.runAction":   {"plugin": "rookery", "feature": "toolchains", "action": "refresh"},
	"rookery.machines.setPower": {"state": "stopped"},
	"rookery.machines.exec":     {"command": []any{"true"}},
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

	r := &renderer{t: t, e: e, srv: e.Bridge(), cli: e.Client(testenv.AdminToken), opened: map[string]bool{}}
	for _, f := range []string{"rookery.hosts", "rookery.machines", "rookery.jobs"} {
		e.Eventually("the hub lists "+f, func() bool { return testenv.Sees(r.cli, f) })
		r.open(f, "", nil)
	}
	// A person presses buttons after looking, and a removal ends what the
	// others act on: the forms and actions are pressed last, in the order
	// they were drawn.
	for _, p := range r.presses {
		p()
	}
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
	t       *testing.T
	e       *testenv.Env
	srv     *httptest.Server
	cli     *node.Node
	opened  map[string]bool
	presses []func()
	calls   []string
}

// typed is a value in the JSON form with its type.
type typed struct {
	ref schema.TypeRef
	v   any
}

// at is what a view's sources read: its input and the item at hand.
type at struct{ input, item *typed }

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
	v, err := viewsiface.Decode(item.Value)
	if err != nil {
		r.t.Fatal(err)
	}
	f := s.PeerFacet(facet)
	if (v.Input == 0) != (input == nil) || (input != nil && input.ref.ID != v.Input) {
		r.t.Fatalf("%s %q takes the input type %d, and a link opened it with %v", facet, view, v.Input, input)
	}
	r.elements(f, v.Actions, at{input: input})
	r.elements(f, v.Body, at{input: input})
}

func (r *renderer) elements(f *schema.Facet, body []viewsiface.Element, a at) {
	for _, el := range body {
		switch el.Tag {
		case viewsiface.ElementShow:
			r.show(f, el.Show, a)
		case viewsiface.ElementForm, viewsiface.ElementAction:
			el := el
			r.presses = append(r.presses, func() {
				var more map[string]any
				if el.Tag == viewsiface.ElementForm {
					m, _ := f.Method(el.Form.Call.Method)
					if more = entered[f.Name+"."+m.Name]; more == nil {
						r.t.Errorf("the test enters nothing in the form of %s.%s", f.Name, m.Name)
					}
				}
				if el.Tag == viewsiface.ElementForm && el.Form.Load != nil {
					r.call(f, *el.Form.Load, a, nil)
				}
				call := el.Action.Call
				if el.Tag == viewsiface.ElementForm {
					call = el.Form.Call
				}
				r.call(f, call, a, more)
			})
		case viewsiface.ElementLink:
			r.link(f, el.Link, a)
		case viewsiface.ElementSection:
			r.elements(f, el.Section.Body, a)
		case viewsiface.ElementTabs:
			for _, t := range el.Tabs {
				r.elements(f, t.Body, a)
			}
		case viewsiface.ElementCollection:
			c := el.Collection
			for _, thing := range r.values(f, c.Call, c.Path, a) {
				in := at{input: a.input, item: &thing}
				if c.Open != nil {
					r.link(f, *c.Open, in)
				}
				r.elements(f, c.Actions, in)
			}
			if c.Add != nil {
				r.elements(f, []viewsiface.Element{{Tag: viewsiface.ElementForm, Form: *c.Add}}, a)
			}
		case viewsiface.ElementRecord:
			for _, v := range r.values(f, el.Record.Call, el.Record.Path, a) {
				r.elements(f, el.Record.Actions, at{input: a.input, item: &v})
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
		r.elements(f, d.Each, at{input: a.input, item: &typed{part.ref, it}})
	}
}

func (r *renderer) link(f *schema.Facet, l viewsiface.ViewLink, a at) {
	var in *typed
	if l.Input != nil {
		ref := schema.Named(l.Input.Type)
		in = &typed{ref, r.fill(f, ref, l.Input.Set, a, "the link to "+l.View)}
	}
	r.open(f.Name, l.View, in)
}

// fill builds a value of a type from sets (sparrow.views.model.inputs).
func (r *renderer) fill(f *schema.Facet, ref schema.TypeRef, set []viewsiface.Assign, a at, what string) any {
	var v any
	if isStruct(f, ref) {
		v = map[string]any{}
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
		in.(map[string]any)[k] = v
	}
	body, _ := json.Marshal(in)
	what := f.Name + "." + m.Name + " " + string(body)
	r.calls = append(r.calls, what)
	stream := m.Output.Kind == schema.RefStream
	ctx, cancel := context.WithTimeout(r.e.Ctx, 15*time.Second)
	if stream {
		// A stream that sends nothing for a while was taken and is open.
		ctx, cancel = context.WithTimeout(r.e.Ctx, 2*time.Second)
	}
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, r.srv.URL+"/sparrow/call/"+f.Name+"/"+m.Name, bytes.NewReader(body))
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
	if !stream {
		var v any
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			r.t.Fatalf("%s answered no JSON: %v", what, err)
		}
		return []any{v}
	}
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- append([]byte(nil), sc.Bytes()...)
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
	if p.Details == nil {
		r.t.Errorf("%s was refused before its facet: %s: %s", what, p.Code, p.Detail)
		return
	}
	r.calls[len(r.calls)-1] += "  -> " + p.Code + ": " + p.Detail
}

func source(f *schema.Facet, s viewsiface.Source, a at) (any, bool) {
	switch s.Tag {
	case viewsiface.SourceItem, viewsiface.SourceInput:
		from := a.item
		if s.Tag == viewsiface.SourceInput {
			from = a.input
		}
		if from == nil {
			return nil, false
		}
		v, ok := walk(f, *from, s.Path)
		return v.v, ok
	}
	switch s.Value.Tag {
	case viewsiface.LiteralBool:
		return s.Value.Bool, true
	case viewsiface.LiteralInt:
		return s.Value.Int, true
	}
	return s.Value.Text, true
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
