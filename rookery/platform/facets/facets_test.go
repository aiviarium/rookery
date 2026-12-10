package facets_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/platform/jobs"
)

// env serves the facets on a node and calls them from another, as any
// principal: the test's caller function reads the principal metadata,
// which a hub would set.
type env struct {
	t      *testing.T
	ctx    context.Context
	p      api.Facilities
	client *node.Node
	types  map[string]*sval.Types
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	b := apitest.NewFake()
	b.JobOptions = jobs.Options{Lease: 300 * time.Millisecond, Backoff: 20 * time.Millisecond}
	p := b.Open()
	fs, err := facets.Build(facets.Deps{Platform: p, Caller: func(_ context.Context, call *session.ServerCall) api.Actor {
		if pr, ok := call.Principal(); ok {
			return api.Actor{Principal: pr}
		}
		return api.Actor{Principal: "local", Local: true}
	}, IssuerID: testIssuer})
	if err != nil {
		t.Fatal(err)
	}
	srv := node.New(node.Options{ID: "rookery"})
	for _, f := range fs {
		if _, err := srv.Add(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	c, s := mem.Pipe(mem.Options{})
	go func() { _ = srv.Serve(ctx, s, nil) }()
	client := node.New(node.Options{})
	if err := client.Connect(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	e := &env{t: t, ctx: ctx, p: p, client: client, types: map[string]*sval.Types{}}
	for _, f := range fs {
		e.types[f.Def.Name] = sval.New(&f.Def)
	}
	return e
}

func (e *env) ty(facet string) *sval.Types { return e.types[facet] }

func (e *env) open(as, facet, method string, in any) *session.ClientCall {
	e.t.Helper()
	o := &session.CallOptions{Metadata: wire.Metadata{}}
	if as != "" {
		o.Metadata.SetPrincipal(as)
	}
	cc, err := e.client.Open(e.ctx, facet, method, in, o)
	if err != nil {
		e.t.Fatalf("%s %s: %v", facet, method, err)
	}
	return cc
}

func (e *env) call(as, facet, method string, in any) (any, error) {
	e.t.Helper()
	return e.open(as, facet, method, in).Response(e.ctx)
}

func (e *env) must(as, facet, method string, in any) any {
	e.t.Helper()
	out, err := e.call(as, facet, method, in)
	if err != nil {
		e.t.Fatalf("%s %s as %s: %v", facet, method, as, err)
	}
	return out
}

func (e *env) fields(facet, typ string, v any) map[string]any {
	e.t.Helper()
	m, err := e.ty(facet).Fields(typ, v)
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.Unknown
}

func wantCode(t *testing.T, what string, err error, c status.Code) {
	t.Helper()
	if code(err) != c {
		t.Fatalf("%s: %v, want %s", what, err, c)
	}
}

func text(t *sval.Types, s string) value.Union { return t.MustUnion("Value", "text", s) }

// The identity provider of the test's people: their principals are
// user:<subject>@<testIssuer>.
const testIssuer = "login.example.test"

const (
	ada = "user:ada@" + testIssuer // seen first, so an administrator
	mo  = "user:mo@" + testIssuer
	hst = "node:host.0a"
)

// moNS is the prefix of the names that are mo's own.
var moNS = api.UserNamespace(mo)

// seen makes ada the administrator and mo a person.
func (e *env) seen() {
	e.t.Helper()
	ut := e.ty("rookery.users")
	me := e.fields("rookery.users", "Me", e.must(ada, "rookery.users", "Users.me", nil))
	if me["admin"] != true {
		e.t.Fatalf("the first person is no administrator: %v", me)
	}
	me = e.fields("rookery.users", "Me", e.must(mo, "rookery.users", "Users.me", nil))
	if me["admin"] == true {
		e.t.Fatal("the second person is an administrator")
	}
	_ = ut
}

func TestImplementsInterfaces(t *testing.T) {
	fs, err := facets.Build(facets.Deps{Platform: apitest.NewFake().Open(), Caller: func(context.Context, *session.ServerCall) api.Actor { return api.System }})
	if err != nil {
		t.Fatal(err)
	}
	defs := map[string]*interfaces.Def{"rookery.directory": interfaces.Directory, "rookery.events": interfaces.Events, "rookery.notify": interfaces.Notify,
		"rookery.storage": interfaces.Storage, "rookery.topics": interfaces.Topics, "rookery.users": interfaces.Users}
	if len(fs) != len(defs) || len(fs) != len(facets.Names) {
		t.Fatalf("%d facets", len(fs))
	}
	for i, f := range fs {
		if f.Def.Name != facets.Names[i] {
			t.Fatalf("facet %d is %s, want %s", i, f.Def.Name, facets.Names[i])
		}
		conform.AssertImplements(t, f, defs[f.Def.Name])
		hs := map[string]session.Handler{}
		for _, s := range f.Def.Services {
			for _, m := range s.Methods {
				hs[s.Name+"."+m.Name] = nil
			}
		}
		if miss := conform.Missing(defs[f.Def.Name], hs); len(miss) > 0 {
			t.Fatalf("%s lacks %v", f.Def.Name, miss)
		}
	}
}

func TestTopicsAndEvents(t *testing.T) {
	e := newEnv(t)
	tt := e.ty("rookery.topics")
	_, err := e.call(hst, "rookery.topics", "Topics.publish", tt.MustStruct("PublishRequest", map[string]any{"topic": "other.t", "messages": []any{text(tt, "x")}}))
	wantCode(t, "publishing to another's topic", err, status.PermissionDenied)

	cc := e.open(hst, "rookery.topics", "Topics.consume", nil)
	if err := cc.Send(e.ctx, tt.MustUnion("ConsumeInput", "start", tt.MustStruct("Subscribe",
		map[string]any{"topic": "host.0a.t", "subscription": "s", "fromStart": true}))); err != nil {
		t.Fatal(err)
	}
	e.must(hst, "rookery.topics", "Topics.publish", tt.MustStruct("PublishRequest", map[string]any{"topic": "host.0a.t",
		"messages": []any{text(tt, "one"), text(tt, "two")}}))
	recv := func() map[string]any {
		t.Helper()
		m, err := cc.Recv(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return e.fields("rookery.topics", "TopicMessage", m)
	}
	m := recv()
	if _, p := tt.Variant("Value", m["payload"]); p != "one" || m["attempt"] != uint64(1) {
		t.Fatalf("first message %v", m)
	}
	fl := tt.MustStruct("Failure", map[string]any{"status": uint64(status.Unavailable), "message": "later"})
	if err := cc.Send(e.ctx, tt.MustUnion("ConsumeInput", "nack", tt.MustStruct("Nack", map[string]any{"seq": m["seq"], "failure": fl, "retryAfterMs": uint64(10)}))); err != nil {
		t.Fatal(err)
	}
	m = recv()
	if _, p := tt.Variant("Value", m["payload"]); p != "one" || m["attempt"] != uint64(2) {
		t.Fatalf("redelivered %v", m)
	}
	if err := cc.Send(e.ctx, tt.MustUnion("ConsumeInput", "ack", m["seq"])); err != nil {
		t.Fatal(err)
	}
	m = recv()
	if _, p := tt.Variant("Value", m["payload"]); p != "two" {
		t.Fatalf("second %v", m)
	}
	if err := cc.Send(e.ctx, tt.MustUnion("ConsumeInput", "ack", m["seq"])); err != nil {
		t.Fatal(err)
	}
	e.t.Log("acked")
	info := e.fields("rookery.topics", "TopicInfo", e.must(hst, "rookery.topics", "Topics.inspect", "host.0a.t"))
	if info["head"] != uint64(2) {
		t.Fatalf("info %v", info)
	}
	_ = cc.CloseSend(nil)

	// Events reach a subscriber in their audience only.
	et := e.ty("rookery.events")
	sub := e.open(mo, "rookery.events", "Events.subscribe", et.MustStruct("EventSubscribe", map[string]any{"names": []any{"host.0a.*"}}))
	other := e.open("user:zed", "rookery.events", "Events.subscribe", et.MustStruct("EventSubscribe", map[string]any{"names": []any{"host.0a.*"}}))
	deadline := time.Now().Add(10 * time.Second)
	for {
		out := e.fields("rookery.events", "Delivered", e.must(hst, "rookery.events", "Events.publish", et.MustStruct("EventPublish",
			map[string]any{"name": "host.0a.changed", "payload": text(et, "p"), "audience": et.MustUnion("Audience", "principals", []any{mo})})))
		if out["delivered"] == uint64(1) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the subscriber never got the event")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ev, err := sub.Recv(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f := e.fields("rookery.events", "Event", ev); f["source"] != hst || f["name"] != "host.0a.changed" {
		t.Fatalf("event %v", f)
	}
	_ = other
}

func TestNotifyStorageAudit(t *testing.T) {
	e := newEnv(t)
	e.seen()
	nt := e.ty("rookery.notify")
	send := nt.MustStruct("Send", map[string]any{"to": mo, "kind": "host.0a.ask", "title": "Reboot?", "data": map[string]any{},
		"actions": []any{nt.MustStruct("NotifyAction", map[string]any{"id": "yes", "label": "Yes"})}})
	_, err := e.call(mo, "rookery.notify", "Notify.send", send)
	wantCode(t, "a person sending", err, status.PermissionDenied)
	answered := e.ty("rookery.events")
	sub := e.open(hst, "rookery.events", "Events.subscribe", answered.MustStruct("EventSubscribe", map[string]any{"names": []any{facets.AnsweredEvent}}))
	sent := e.fields("rookery.notify", "Sent", e.must(hst, "rookery.notify", "Notify.send", send))
	n := e.fields("rookery.notify", "Notification", sent["notification"])
	page := e.fields("rookery.notify", "NotificationPage", e.must(mo, "rookery.notify", "Notify.list", nt.MustStruct("NotifyQuery", map[string]any{"unreadOnly": false})))
	if page["unread"] != uint64(1) || len(sval.List(page, "notifications")) != 1 {
		t.Fatalf("inbox %v", page)
	}
	_, err = e.call(ada, "rookery.notify", "Notify.answer", nt.MustStruct("Answer", map[string]any{"id": n["id"], "action": "yes"}))
	wantCode(t, "answering another's", err, status.NotFound)
	// Wait for the subscription with a probe from the local socket.
	for i := 0; ; i++ {
		out := e.fields("rookery.events", "Delivered", e.must("", "rookery.events", "Events.publish", answered.MustStruct("EventPublish",
			map[string]any{"name": facets.AnsweredEvent, "payload": text(answered, "probe"), "audience": answered.MustUnion("Audience", "everyone", nil)})))
		if out["delivered"] == uint64(1) {
			break
		}
		if i > 1000 {
			t.Fatal("the subscription is never made")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := sub.Recv(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.must(mo, "rookery.notify", "Notify.answer", nt.MustStruct("Answer", map[string]any{"id": n["id"], "action": "yes"}))
	ev, err := sub.Recv(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f := e.fields("rookery.events", "Event", ev); f["source"] != mo {
		t.Fatalf("answered event %v", f)
	}

	st := e.ty("rookery.storage")
	key := func(ns, scope string) value.Struct {
		return st.MustStruct("StorageKey", map[string]any{"namespace": ns, "scope": st.Enum("StorageScope." + scope), "key": "k"})
	}
	_, err = e.call(mo, "rookery.storage", "Storage.set", st.MustStruct("StorageSet", map[string]any{"key": key("host.0a", "global"), "value": text(st, "v")}))
	wantCode(t, "another's namespace", err, status.PermissionDenied)
	rev := e.must(mo, "rookery.storage", "Storage.set", st.MustStruct("StorageSet", map[string]any{"key": key(moNS, "user"), "value": text(st, "v"), "ifRevision": uint64(0)}))
	if rev != uint64(1) {
		t.Fatalf("revision %v", rev)
	}
	_, err = e.call(mo, "rookery.storage", "Storage.set", st.MustStruct("StorageSet", map[string]any{"key": key(moNS, "user"), "value": text(st, "w"), "ifRevision": uint64(0)}))
	wantCode(t, "a stale revision", err, status.Aborted)
	got := e.fields("rookery.storage", "Entry", e.must(mo, "rookery.storage", "Storage.get", key(moNS, "user")))
	if _, v := st.Variant("Value", got["value"]); v != "v" {
		t.Fatalf("stored %v", got)
	}
	if e.must(ada, "rookery.storage", "Storage.get", key(moNS, "user")) != nil {
		t.Fatal("a person's value is another's")
	}
}

func TestUsersAndAccess(t *testing.T) {
	e := newEnv(t)
	e.seen()
	ut := e.ty("rookery.users")
	_, err := e.call(mo, "rookery.users", "Groups.createGroup", ut.MustStruct("CreateGroup", map[string]any{"name": "ops"}))
	wantCode(t, "a person making a group", err, status.PermissionDenied)
	g := e.fields("rookery.users", "Group", e.must(ada, "rookery.users", "Groups.createGroup", ut.MustStruct("CreateGroup", map[string]any{"name": "ops"})))
	me := e.fields("rookery.users", "Me", e.must(mo, "rookery.users", "Users.me", nil))
	moID := e.fields("rookery.users", "User", me["user"])["id"]
	e.must(ada, "rookery.users", "Groups.addMember", ut.MustStruct("Membership", map[string]any{"group": g["id"], "user": moID}))

	// A group's grant reaches its members.
	if _, err := e.p.Access().Grant(e.ctx, api.ResourceGrant{Resource: "host://0a", Principal: "group:ops", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if l, err := e.p.Access().Level(e.ctx, mo, "host://0a"); err != nil || l != api.LevelUse {
		t.Fatalf("mo's level through group:ops: %v %v", l, err)
	}

	// Disabling mo refuses mo everything, and is recorded.
	e.must(ada, "rookery.users", "Users.setDisabled", ut.MustStruct("SetDisabled", map[string]any{"id": moID, "disabled": true}))
	_, err = e.call(mo, "rookery.users", "Users.me", nil)
	wantCode(t, "a disabled person", err, status.PermissionDenied)
	ap, err := e.p.Audit().List(e.ctx, api.AuditQuery{Actions: []string{"rookery.*"}})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ap.Entries); n != 3 {
		t.Fatalf("%d entries of the users facet, want 3 (group, member, disable)", n)
	}
}
