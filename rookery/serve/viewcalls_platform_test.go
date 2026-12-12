package serve_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/platform/parts"
)

// What a person enters in each form of the views of the people, access and
// platform facets (see entered).
var platformEntered = map[string]map[string]any{
	"rookery.users.updateMe":              {"name": "Ada Example", "handle": "ada", "pronouns": "she/her"},
	"rookery.users.ensure":                {"principal": "user:grace@" + testenv.Issuer, "name": "Grace Example"},
	"rookery.users.search":                {"text": "grace"},
	"rookery.groups.create":               {"name": "ops-two", "description": "Made by the test"},
	"rookery.groups.addMember":            {"member": "user:grace@" + testenv.Issuer, "group": "group:ops"},
	"rookery.access.grant":                {"principal": "user:grace@" + testenv.Issuer, "level": "use"},
	"rookery.access.levelOf":              {"principal": "user:grace@" + testenv.Issuer},
	"rookery.access.grants":               {"": "space://00"},
	"rookery.accounts.invite":             {"email": "new@example.test", "name": "New Person"},
	"rookery.accounts.setRole":            {"role": "member"},
	"rookery.secrets.set":                 {"key": map[string]any{"namespace": "notes", "name": "made", "scope": "global"}, "value": "bWFkZS11cC12YWx1ZQ=="},
	"rookery.secrets.rename":              {"name": "renamed"},
	"rookery.settings.set":                {"scope": "global", "value": map[string]any{"text": "Lab"}},
	"rookery.settings.reset":              {"scope": "global"},
	"rookery.audit.list":                  {"failedOnly": false, "actions": []any{}},
	"rookery.audit.record":                {"action": "test.updated", "details": map[string]any{}},
	"rookery.audit.follow":                {},
	"rookery.notify.answer":               {"action": "ok"},
	"rookery.notify.setPreference":        {"kind": "test.note", "muted": false, "native": false},
	"rookery.spaces.create":               {"name": "Studio", "kind": "project"},
	"rookery.spaces.update":               {"name": "Studio two"},
	"rookery.documents.createText":        {"parent": "space://00", "title": "Made", "text": "# Made"},
	"rookery.documents.editText":          {"text": "# Edited"},
	"rookery.documents.update":            {"title": "Renamed"},
	"rookery.documents.saveVersion":       {"name": "first"},
	"rookery.documents.list":              {"": "space://00"},
	"rookery.messages.createChannel":      {"space": "00", "name": "random"},
	"rookery.messages.open":               {"members": []any{}},
	"rookery.messages.post":               {"body": "hello"},
	"rookery.messages.editMessage":        {"body": "hello again"},
	"rookery.messages.react":              {"emoji": ":ship:"},
	"rookery.messages.unreact":            {"emoji": ":ship:"},
	"rookery.messages.updateConversation": {"topic": "a topic"},
	"rookery.messages.addMembers":         {"members": []any{}},
	"rookery.messages.removeMembers":      {"members": []any{}},
	"rookery.blobs.get":                   {"": "01a26488-0000-7000-8000-000000000000"},
	"rookery.events.publish":              {"name": "test.changed", "payload": map[string]any{"null": nil}, "audience": map[string]any{"everyone": nil}},
	"rookery.events.subscribe":            {"names": []any{"test.*"}},
	"rookery.data.insert":                 {"values": map[string]any{}},
	"rookery.data.count":                  {},
	"rookery.data.update":                 {"patch": map[string]any{}},
	"rookery.data.find":                   {},
	"rookery.data.history":                {},
}

func init() {
	maps.Copy(entered, platformEntered)
	notPressed["rookery.blobs.put"] = "an upload goes as bytes, which this renderer does not send"
}

// post makes a call through the hub's HTTP bridge as the administrator, to
// make what the views show.
func (r *renderer) post(facet, method string, in any) map[string]any {
	r.t.Helper()
	body, _ := json.Marshal(in)
	req, _ := http.NewRequestWithContext(r.e.Ctx, http.MethodPost, r.srv.URL+"/sparrow/call/"+facet+"/"+method, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testenv.AdminToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		r.t.Fatalf("%s.%s: %v", facet, method, err)
	}
	defer resp.Body.Close()
	var out any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode >= 300 {
		r.t.Fatalf("%s.%s %s: %d %v", facet, method, body, resp.StatusCode, out)
	}
	m, _ := out.(map[string]any)
	return m
}

// Each view of the people, access and platform facets is opened as a
// renderer opens it, from the main view of each facet and the links in it,
// and every call it leads to is made through the hub's HTTP bridge, with
// what a person enters in its forms (rookery.clients.views.views_tested_as_values).
// A call may fail at its facet, but not before it.
func TestPlatformViewCallsReachTheirFacets(t *testing.T) {
	e := testenv.New(t)
	o := e.ServeOptions()
	// The platform's facets, as rookery serve publishes them beside its own.
	p, err := e.State.Parts(e.Ctx, parts.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	o.Platform = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(p.Deps(facets.Deps{Platform: e.State.Platform(), Caller: d.Caller, AdminGroups: []string{testenv.AdminGroup}, IssuerID: testenv.Issuer, Log: e.Log}))
	}
	o.Background = append(o.Background, p.Background()...)
	e.Serve(o, true)
	r := &renderer{t: t, e: e, srv: e.Bridge(), cli: e.Client(testenv.AdminToken), opened: map[string]bool{}, platform: true, skip: "More"}
	facets := []string{"rookery.users", "rookery.groups", "rookery.access", "rookery.accounts", "rookery.secrets", "rookery.settings", "rookery.audit",
		"rookery.notify", "rookery.spaces", "rookery.documents", "rookery.messages", "rookery.entities", "rookery.blobs", "rookery.events", "rookery.data"}
	for _, f := range append(facets, "rookery.directory") {
		e.Eventually("the hub lists "+f, func() bool { return testenv.Sees(r.cli, f) })
	}
	// A client's list shows each facet by its title, so every one of Rookery's has one.
	for _, f := range r.cli.Session().PeerSchema().Schema().Facets {
		if strings.HasPrefix(f.Name, "rookery.") && viewsiface.Title(f.Annotations, "") == "" {
			t.Errorf("the facet %s has no title", f.Name)
		}
	}

	// Something in each list: a person and a group with them in it, a space
	// with a document and a channel with a message in it, a notification, a
	// secret.
	grace := "user:grace@" + testenv.Issuer
	r.post("rookery.users", "ensure", map[string]any{"principal": grace, "name": "Grace Example"})
	r.post("rookery.groups", "create", map[string]any{"name": "ops"})
	r.post("rookery.groups", "addMember", map[string]any{"group": "group:ops", "member": grace})
	kinds, _ := r.post("rookery.spaces", "kinds", nil)["kinds"].([]any)
	_ = kinds
	space := r.post("rookery.spaces", "create", map[string]any{"name": "Lab", "kind": "project"})
	uri, _ := space["uri"].(string)
	if !strings.HasPrefix(uri, "space://") {
		t.Fatalf("a space states its uri, got %v", space)
	}
	entered["rookery.documents.createText"]["parent"] = uri
	entered["rookery.spaces.link"] = map[string]any{"space": space["id"], "uri": uri}
	r.state = map[string]any{"rookery.documents.place": uri, "rookery.access.resource": uri, "rookery.events.names": []any{"test.*"}}
	entered["rookery.access.grant"]["resource"] = uri
	entered["rookery.access.grants"][""] = uri
	entered["rookery.documents.list"][""] = uri
	entered["rookery.messages.createChannel"]["space"] = space["id"]
	r.post("rookery.documents", "createText", map[string]any{"parent": uri, "title": "Notes", "text": "hello"})
	ch := r.post("rookery.messages", "createChannel", map[string]any{"space": space["id"], "name": "general"})
	r.post("rookery.messages", "post", map[string]any{"conversation": ch["id"], "body": "hello"})
	r.post("rookery.notify", "send", map[string]any{"to": testenv.AdminPrincipal, "kind": "test.note", "title": "Hello", "data": map[string]any{}, "actions": []any{map[string]any{"id": "ok", "label": "OK"}}})
	r.post("rookery.secrets", "set", map[string]any{"key": map[string]any{"namespace": "notes", "name": "demo", "scope": "global"}, "value": "bWFkZS11cC12YWx1ZQ=="})

	for _, f := range facets {
		r.open(f, "", nil)
	}
	r.open("rookery.spaces", "home", nil)
	for _, name := range []string{"channels", "direct", "groups"} {
		r.open("rookery.messages", name, nil)
	}
	r.press()
	t.Logf("the calls:\n%s", strings.Join(r.calls, "\n"))
	for _, v := range []string{"rookery.users user", "rookery.groups group", "rookery.groups principal", "rookery.access give", "rookery.access resource",
		"rookery.settings namespace", "rookery.settings setting", "rookery.spaces space", "rookery.messages of-space", "rookery.machines glance", "rookery.hosts glance", "rookery.jobs glance", "rookery.documents of", "rookery.documents document",
		"rookery.messages new-channel", "rookery.messages channel", "rookery.messages conversation", "rookery.messages message", "rookery.messages thread", "rookery.data rows"} {
		if !r.openedView(v) {
			t.Errorf("no link opened the view %s", v)
		}
	}
}
