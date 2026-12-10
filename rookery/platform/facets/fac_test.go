package facets_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"testing"
	"time"

	pgblobs "github.com/aiviarium/rookery/rookery/platform/pg/blobs"
	pgsettings "github.com/aiviarium/rookery/rookery/platform/pg/settings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/platform/settings"
)

// The facilities' facets: settings, secrets and blobs, on Postgres. An
// app is its node, node:<id>, which owns its namespace.

// testCaller reads the actor from the call's principal, as a hub passes
// it on. Eve is of the identity provider's group eng, which the hub
// forwards with her calls.
func testCaller(_ context.Context, call *session.ServerCall) api.Actor {
	pr, _ := call.Principal()
	if pr == eve {
		return api.Actor{Principal: pr, Groups: []string{eng}}
	}
	return api.Actor{Principal: pr}
}

const (
	eve = "user:eve@" + testIssuer
	fay = "user:fay@" + testIssuer
	eng = "group:eng@" + testIssuer
)

// notesDeclared are the settings the app notes declares.
func notesDeclared() []settings.Declaration {
	return []settings.Declaration{
		{Key: "notes.fontSize", Title: "Font size", Type: "integer", Default: int64(14)},
		{Key: "notes.apiToken", Title: "API token", Type: "secret", Scopes: []settings.Scope{"global"}},
	}
}

const (
	notes = "node:notes"
	other = "node:other"
)

type facDeps struct {
	settings *settings.Settings
	blobs    *blobs.Blobs
	dir      string
}

func newFacDeps(t *testing.T, ctx context.Context) facDeps {
	t.Helper()
	pool, err := pgxpool.New(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	key, _ := seal.ParseKey(seal.Generate())
	st, err := settings.New(settings.Options{Storage: pgsettings.Storage{Pool: pool}, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bl, err := blobs.Open(blobs.Options{Storage: pgblobs.Storage{Pool: pool}, Dir: dir, MaxSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return facDeps{st, bl, dir}
}

func newFacEnv(t *testing.T) (*env, facDeps) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	d := newFacDeps(t, ctx)
	if err := d.settings.Declare(ctx, "notes", notesDeclared()); err != nil {
		t.Fatal(err)
	}
	p := apitest.NewFake().Open()
	fs, err := facets.Build(facets.Deps{Platform: p, Settings: d.settings, Blobs: d.blobs,
		Caller: testCaller})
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
	e.seen()
	return e, d
}

func TestFacilitiesImplement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d := newFacDeps(t, ctx)
	fs, err := facets.Build(facets.Deps{Platform: apitest.NewFake().Open(), Settings: d.settings, Blobs: d.blobs,
		Caller: func(context.Context, *session.ServerCall) api.Actor { return api.System }})
	if err != nil {
		t.Fatal(err)
	}
	defs := map[string]*interfaces.Def{"rookery.settings": interfaces.Settings, "rookery.blobs": interfaces.Blobs}
	n := 0
	for _, f := range fs {
		def, ok := defs[f.Def.Name]
		if !ok {
			continue
		}
		n++
		conform.AssertImplements(t, f, def)
		hs := map[string]session.Handler{}
		for _, s := range f.Def.Services {
			for _, m := range s.Methods {
				hs[s.Name+"."+m.Name] = nil
			}
		}
		if miss := conform.Missing(def, hs); len(miss) > 0 {
			t.Fatalf("%s lacks %v", f.Def.Name, miss)
		}
	}
	if n != len(defs) {
		t.Fatalf("%d of the four facets", n)
	}
}

func TestSettingsFacet(t *testing.T) {
	e, _ := newFacEnv(t)
	st := e.ty("rookery.settings")
	const fs = "rookery.settings"
	get := func(as string, space any) map[string]any {
		t.Helper()
		in := map[string]any{"namespace": "notes", "key": "notes.fontSize"}
		if space != nil {
			in["space"] = space
		}
		return e.fields(fs, "Setting", e.must(as, fs, "Settings.get", st.MustStruct("SettingKey", in)))
	}
	set := func(as, scope string, space any, v int64) error {
		in := map[string]any{"namespace": "notes", "key": "notes.fontSize", "scope": st.Enum("Scope." + scope),
			"value": st.MustUnion("Value", "int", v)}
		if space != nil {
			in["space"] = space
		}
		_, err := e.call(as, fs, "Settings.set", st.MustStruct("SetSetting", in))
		return err
	}
	intOf := func(s map[string]any) any {
		u := s["value"].(value.Union)
		return u.Value
	}
	if s := get(mo, nil); intOf(s) != int64(14) || st.EnumName(s["from"]) != "default" {
		t.Fatalf("%v", s)
	}
	// The default belongs to the namespace's owner; global to admins.
	wantCode(t, "mo changing the default", set(mo, "default", nil, 15), status.PermissionDenied)
	wantCode(t, "another app changing it", set(other, "default", nil, 15), status.PermissionDenied)
	if err := set(notes, "default", nil, 15); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "an app setting the global value", set(notes, "global", nil, 16), status.PermissionDenied)
	if err := set(ada, "global", nil, 16); err != nil {
		t.Fatal(err)
	}
	space := [16]byte{9}
	sp := value.UUID(space)
	wantCode(t, "mo setting a space it does not manage", set(mo, "space", sp, 17), status.PermissionDenied)
	if _, err := e.p.Access().Grant(e.ctx, api.ResourceGrant{Resource: facets.SpaceURI(space), Principal: mo, Level: api.LevelManage, CreatedBy: ada}); err != nil {
		t.Fatal(err)
	}
	if err := set(mo, "space", sp, 17); err != nil {
		t.Fatal(err)
	}
	changes := e.p.Events().Subscribe(e.ctx, api.Actor{Principal: mo}, []string{facets.ChangedEvent})
	if err := set(mo, "user", nil, 18); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-changes:
		pl, _ := ev.Payload.(map[string]any)
		if pl["key"] != "notes.fontSize" || pl["scope"] != "user" || len(ev.Audience.Principals) != 1 || ev.Audience.Principals[0] != mo {
			t.Fatalf("changed event: %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no settings.changed event")
	}
	if s := get(mo, sp); intOf(s) != int64(18) || st.EnumName(s["from"]) != "user" {
		t.Fatalf("mo in the space: %v", s)
	}
	if s := get(ada, sp); intOf(s) != int64(17) {
		t.Fatalf("ada in the space: %v", s)
	}
	if s := get(ada, nil); intOf(s) != int64(16) {
		t.Fatalf("ada: %v", s)
	}
	// A secret setting never comes back.
	if _, err := e.call(ada, fs, "Settings.set", st.MustStruct("SetSetting", map[string]any{"namespace": "notes", "key": "notes.apiToken",
		"scope": st.Enum("Scope.global"), "value": text(st, "tok")})); err != nil {
		t.Fatal(err)
	}
	l, _ := e.must(mo, fs, "Settings.list", st.MustStruct("SettingsQuery", map[string]any{"namespace": "notes"})).([]any)
	if len(l) != 2 {
		t.Fatalf("%v", l)
	}
	for _, x := range l {
		s := e.fields(fs, "Setting", x)
		if s["key"] == "notes.apiToken" && s["value"] != nil {
			t.Fatal("a secret setting's value came back")
		}
	}
	_, err := e.call(mo, fs, "Settings.reset", st.MustStruct("ResetSetting", map[string]any{"namespace": "notes", "key": "notes.fontSize", "scope": st.Enum("Scope.global")}))
	wantCode(t, "mo resetting the global value", err, status.PermissionDenied)
}

// A client keeps its own values under client., as a person's prefs on the
// hub: the person's own (user), theirs in a space (member) and the space's
// shared one (space), read with the layers and taken away with reset.
func TestClientValuesFacet(t *testing.T) {
	e, _ := newFacEnv(t)
	st := e.ty("rookery.settings")
	const fs, key = "rookery.settings", "client.atlas.home"
	space := [16]byte{7}
	sp := value.UUID(space)
	where := func(in map[string]any, scope string, space any) map[string]any {
		in["namespace"], in["key"] = "rookery", key
		if scope != "" {
			in["scope"] = st.Enum("Scope." + scope)
		}
		if space != nil {
			in["space"] = space
		}
		return in
	}
	get := func(as string, space any) map[string]any {
		t.Helper()
		return e.fields(fs, "Setting", e.must(as, fs, "Settings.get", st.MustStruct("SettingKey", where(map[string]any{}, "", space))))
	}
	set := func(as, scope string, space any, v string) error {
		_, err := e.call(as, fs, "Settings.set", st.MustStruct("SetSetting", where(map[string]any{"value": text(st, v)}, scope, space)))
		return err
	}
	reset := func(as, scope string, space any) error {
		_, err := e.call(as, fs, "Settings.reset", st.MustStruct("ResetSetting", where(map[string]any{}, scope, space)))
		return err
	}
	valueOf := func(s map[string]any) any {
		if u, ok := s["value"].(value.Union); ok {
			return u.Value
		}
		return nil
	}
	shared := func(s map[string]any) any {
		for _, l := range s["layers"].([]any) {
			l := e.fields(fs, "SettingLayer", l)
			if st.EnumName(l["scope"]) == "space" && l["space"] == sp && l["set"] == true {
				return valueOf(l)
			}
		}
		return nil
	}
	if s := get(mo, nil); valueOf(s) != nil {
		t.Fatalf("nothing set: %v", s)
	}
	if err := set(mo, "user", nil, "mine"); err != nil {
		t.Fatal(err)
	}
	if s := get(mo, nil); valueOf(s) != "mine" || st.EnumName(s["from"]) != "user" {
		t.Fatalf("mo: %v", s)
	}
	if s := get(ada, nil); valueOf(s) != nil {
		t.Fatalf("ada reads mo's value: %v", s)
	}
	// In a space: mo's own there needs view, the shared one manage.
	wantCode(t, "mo in a space it can't see", set(mo, "member", sp, "mine there"), status.PermissionDenied)
	if _, err := e.p.Access().Grant(e.ctx, api.ResourceGrant{Resource: facets.SpaceURI(space), Principal: mo, Level: api.LevelView, CreatedBy: ada}); err != nil {
		t.Fatal(err)
	}
	if err := set(mo, "member", sp, "mine there"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "mo sharing in a space it views", set(mo, "space", sp, "ours"), status.PermissionDenied)
	if err := set(ada, "space", sp, "ours"); err != nil {
		t.Fatal(err)
	}
	if s := get(mo, sp); valueOf(s) != "mine there" || shared(s) != "ours" {
		t.Fatalf("mo in the space: %v", s)
	}
	if err := reset(mo, "member", sp); err != nil {
		t.Fatal(err)
	}
	if s := get(mo, sp); valueOf(s) != "mine" {
		t.Fatalf("mo's own covers the space's: %v", s)
	}
	if err := reset(mo, "user", nil); err != nil {
		t.Fatal(err)
	}
	if s := get(mo, sp); valueOf(s) != "ours" || st.EnumName(s["from"]) != "space" {
		t.Fatalf("the space's shows through: %v", s)
	}
	wantCode(t, "mo resetting the shared one", reset(mo, "space", sp), status.PermissionDenied)
	wantCode(t, "a global value", set(ada, "global", nil, "all"), status.InvalidArgument)
}

// A call's access is its principal set's: a grant to a group the identity
// provider holds reaches the callers the hub forwards it for, as does a
// grant to a group of Rookery's that holds it, and no one else.
func TestForwardedGroupAccess(t *testing.T) {
	e, _ := newFacEnv(t)
	st := e.ty("rookery.settings")
	space := [16]byte{9}
	where := st.MustStruct("SettingKey", map[string]any{"namespace": "rookery", "key": "client.atlas.home", "space": value.UUID(space)})
	reads := func(as string) bool {
		_, err := e.call(as, "rookery.settings", "Settings.get", where)
		return err == nil
	}
	grant := func(principal string) {
		t.Helper()
		if _, err := e.p.Access().Grant(e.ctx, api.ResourceGrant{Resource: facets.SpaceURI(space), Principal: principal, Level: api.LevelView, CreatedBy: ada}); err != nil {
			t.Fatal(err)
		}
	}
	if reads(eve) || reads(fay) {
		t.Fatal("a space is read before any grant")
	}
	grant(eng)
	if !reads(eve) || reads(fay) {
		t.Fatalf("a grant to the provider's group: eve %v, fay %v", reads(eve), reads(fay))
	}
	if err := e.p.Access().Revoke(e.ctx, facets.SpaceURI(space), eng); err != nil {
		t.Fatal(err)
	}
	crew, err := e.p.Groups().Create(e.ctx, "crew", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.p.Groups().AddMember(e.ctx, crew.Principal, eng); err != nil {
		t.Fatal(err)
	}
	grant(crew.Principal)
	if !reads(eve) || reads(fay) {
		t.Fatalf("a grant to a group of Rookery's that holds it: eve %v, fay %v", reads(eve), reads(fay))
	}
}

func TestBlobsFacet(t *testing.T) {
	e, _ := newFacEnv(t)
	bt := e.ty("rookery.blobs")
	const fs = "rookery.blobs"
	data := bytes.Repeat([]byte("sparrow "), 20000) // 160 KB, several frames
	sum := sha256.Sum256(data)
	put := func(as string, b []byte, h []byte) (any, error) {
		in := map[string]any{"name": "a.bin", "contentType": "application/x-test", "data": value.Token(1), "size": uint64(len(b))}
		if h != nil {
			in["sha256"] = h
		}
		cc := e.open(as, fs, "Blobs.put", bt.MustStruct("BlobPut", in))
		w := cc.Writer(e.ctx, 1)
		go func() {
			_, _ = w.Write(b)
			_ = w.Close()
		}()
		return cc.Response(e.ctx)
	}
	out, err := put(mo, data, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	info := e.fields(fs, "BlobInfo", out)
	if info["size"] != uint64(len(data)) || !bytes.Equal(info["sha256"].([]byte), sum[:]) {
		t.Fatalf("%v", info)
	}
	_, err = put(mo, data, make([]byte, 32))
	wantCode(t, "a wrong hash", err, status.DataLoss)
	_, err = put(mo, make([]byte, 2<<20), nil)
	wantCode(t, "too large", err, status.ResourceExhausted)

	read := func(as string, off, n uint64) ([]byte, error) {
		in := map[string]any{"id": info["id"]}
		if off > 0 {
			in["offset"] = off
		}
		if n > 0 {
			in["length"] = n
		}
		cc := e.open(as, fs, "Blobs.read", bt.MustStruct("BlobRead", in))
		out, err := cc.Response(e.ctx)
		if err != nil {
			return nil, err
		}
		bd := e.fields(fs, "BlobData", out)
		r := cc.Reader(uint64(bd["data"].(value.Token)))
		return io.ReadAll(readCtx{e.ctx, r})
	}
	got, err := read(mo, 0, 0)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %d bytes, %v", len(got), err)
	}
	got, err = read(mo, 8, 7)
	if err != nil || string(got) != "sparrow" {
		t.Fatalf("a range: %q %v", got, err)
	}
	if got, err := read(ada, 0, 0); err != nil || len(got) != len(data) {
		t.Fatalf("an admin reads: %d %v", len(got), err)
	}
	_, err = read("user:bo", 0, 0)
	wantCode(t, "bo reading mo's blob", err, status.NotFound)
	_, err = read(mo, uint64(len(data))+1, 0)
	wantCode(t, "past the end", err, status.OutOfRange)

	_, err = e.call("user:bo", fs, "Blobs.delete", info["id"])
	wantCode(t, "bo deleting mo's blob", err, status.PermissionDenied)
	e.must(mo, fs, "Blobs.delete", info["id"])
	e.must(mo, fs, "Blobs.delete", info["id"])
	_, err = e.call(mo, fs, "Blobs.get", info["id"])
	wantCode(t, "after delete", err, status.NotFound)
}

type readCtx struct {
	ctx context.Context
	r   *session.ByteReader
}

func (r readCtx) Read(p []byte) (int, error) { return r.r.ReadContext(r.ctx, p) }

// A node sends notifications of its own namespace's kinds.
func TestNodeNotify(t *testing.T) {
	e, _ := newFacEnv(t)
	if _, err := e.p.Users().Seen(e.ctx, ada); err != nil {
		t.Fatal(err)
	}
	nt := e.ty("rookery.notify")
	plug := func(kind string) error {
		_, err := e.call(notes, "rookery.notify", "Notify.send", nt.MustStruct("Send", map[string]any{"to": ada, "kind": kind, "title": "Hi",
			"data": map[string]any{}, "actions": []any{}}))
		return err
	}
	wantCode(t, "a node sending another's kind", plug("tasks.due"), status.PermissionDenied)
	if err := plug("notes.reminder"); err != nil {
		t.Fatalf("a node sending its own kind: %v", err)
	}
	pg, err := e.p.Notify().List(e.ctx, ada, api.NotifyQuery{})
	if err != nil || len(pg.Notifications) != 1 || pg.Notifications[0].From != notes {
		t.Fatalf("%+v %v", pg, err)
	}
}

// A picture is a small image the person put; once it is theirs, everyone
// on the server reads it, and taking it away makes it private again.
func TestAvatar(t *testing.T) {
	e, _ := newFacEnv(t)
	bt, ut := e.ty("rookery.blobs"), e.ty("rookery.users")
	put := func(as, contentType string, b []byte) any {
		t.Helper()
		in := map[string]any{"name": "me.png", "contentType": contentType, "data": value.Token(1), "size": uint64(len(b))}
		cc := e.open(as, "rookery.blobs", "Blobs.put", bt.MustStruct("BlobPut", in))
		w := cc.Writer(e.ctx, 1)
		go func() {
			_, _ = w.Write(b)
			_ = w.Close()
		}()
		out, err := cc.Response(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return e.fields("rookery.blobs", "BlobInfo", out)["id"]
	}
	png := put(mo, "image/png", []byte("\x89PNG not really"))
	update := func(as string, in map[string]any) (any, error) {
		return e.call(as, "rookery.users", "Users.updateMe", ut.MustStruct("ProfileUpdate", in))
	}
	_, err := update(ada, map[string]any{"avatar": png})
	wantCode(t, "ada takes mo's blob as a picture", err, status.InvalidArgument)
	_, err = update(mo, map[string]any{"avatar": put(mo, "image/svg+xml", []byte("<svg/>"))})
	wantCode(t, "an SVG picture", err, status.InvalidArgument)
	u := e.fields("rookery.users", "User", e.must(mo, "rookery.users", "Users.updateMe", ut.MustStruct("ProfileUpdate", map[string]any{"avatar": png})))
	if u["avatar"] != png {
		t.Fatalf("mo's picture: %v", u["avatar"])
	}
	if _, err := e.call("user:bo", "rookery.blobs", "Blobs.get", png); err != nil {
		t.Fatalf("bo reads mo's picture: %v", err)
	}
	u = e.fields("rookery.users", "User", e.must(mo, "rookery.users", "Users.updateMe", ut.MustStruct("ProfileUpdate", map[string]any{"removeAvatar": true})))
	if u["avatar"] != nil {
		t.Fatalf("the picture taken away: %v", u["avatar"])
	}
	_, err = e.call("user:bo", "rookery.blobs", "Blobs.get", png)
	wantCode(t, "bo reads mo's blob that is no picture now", err, status.NotFound)
}
