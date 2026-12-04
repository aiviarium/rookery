package main

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/platform/pgtest"
	prt "github.com/aiviarium/rookery/platform/runtime"
	"github.com/aiviarium/rookery/platform/seal"
	pstore "github.com/aiviarium/rookery/platform/store"
	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

// TestIntegrationMemberPlatformAccess verifies through a real hub and
// Postgres store that a member token (group:member) can post in a
// conversation they're in, search people without seeing private fields,
// read their notifications, and is refused on admin-only facets.
func TestIntegrationMemberPlatformAccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	key, err := seal.ParseKey(seal.Generate())
	if err != nil {
		t.Fatal(err)
	}
	log := testenv.Logger(t)
	st, err := pstore.Open(ctx, pstore.Options{URL: pgtest.URL(t), Key: key, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	ps, err := prt.OpenParts(ctx, prt.PartsOptions{Pool: st.Pool(), Platform: st, Key: key, Signals: st,
		DataDir: t.TempDir(), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Users().Seen(ctx, "user:ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Users().Seen(ctx, "user:mo"); err != nil {
		t.Fatal(err)
	}
	idp := apitest.NewFakeIdentity(
		api.Account{Subject: "ada", Name: "Ada Lovelace", Login: "ada@secret.example", Email: "ada@secret.example", State: api.AccountActive},
		api.Account{Subject: "mo", Name: "Mo Example", Login: "mo@secret.example", Email: "mo@secret.example", State: api.AccountActive},
	)

	e := testenv.New(t)
	o := e.ServeOptions()
	o.Platform = st
	o.Identity = idp
	o = wiring.ServeOptions(o, ps)
	e.Serve(o, true)

	ada := e.Client(testenv.AdminToken)
	mo := e.Client(testenv.MemberToken)
	for _, facet := range []string{"rookery.messages", "rookery.users", "rookery.notify", "rookery.spaces", "rookery.settings"} {
		e.Eventually("mo sees "+facet, func() bool { return testenv.Sees(mo, facet) })
	}
	e.Eventually("ada sees rookery.audit", func() bool { return testenv.Sees(ada, "rookery.audit") })

	// Admin-only / ops-only facets are not granted to group:member.
	for _, deniedFacet := range []string{"rookery.audit", "rookery.plugins", "rookery.profiles", "rookery.release"} {
		if testenv.Sees(mo, deniedFacet) {
			t.Fatalf("member unexpectedly sees %s", deniedFacet)
		}
	}
	at := sval.New(ada.Session().PeerFacet("rookery.audit"))
	if _, err := mo.Call(ctx, "rookery.audit", "Audit.list", at.MustStruct("AuditQuery", map[string]any{"actions": []any{}, "failedOnly": false})); err == nil {
		t.Fatal("member called rookery.audit Audit.list")
	} else if code := session.Code(err); code != status.PermissionDenied && code != status.Unimplemented {
		t.Fatalf("member calling rookery.audit: %v", err)
	}

	// Admin opens a conversation with mo, or mo opens a conversation with ada,
	// and mo posts in it.
	mt := sval.New(mo.Session().PeerFacet("rookery.messages"))
	convOut, err := ada.Call(ctx, "rookery.messages", "Conversations.open", mt.MustStruct("OpenConversation", map[string]any{
		"members": []any{"user:mo"},
	}))
	if err != nil {
		t.Fatalf("ada opens conversation with mo: %v", err)
	}
	conv, err := mt.Fields("Conversation", convOut)
	if err != nil {
		t.Fatal(err)
	}
	msgOut, err := mo.Call(ctx, "rookery.messages", "Messages.post", mt.MustStruct("PostMessage", map[string]any{
		"conversation": conv["id"],
		"body":         "Hello Ada!",
		"attachments":  []any{},
	}))
	if err != nil {
		t.Fatalf("mo posts in conversation: %v", err)
	}
	msg, err := mt.Fields("Message", msgOut)
	if err != nil {
		t.Fatal(err)
	}
	if msg["author"] != "user:mo" || msg["body"] != "Hello Ada!" {
		t.Fatalf("posted message: %v", msg)
	}

	// Member searches for a person: finds Ada by name without private email/login.
	ut := sval.New(mo.Session().PeerFacet("rookery.users"))
	found, err := mo.Call(ctx, "rookery.users", "Users.search", ut.MustStruct("UserSearch", map[string]any{"text": "Ada"}))
	if err != nil {
		t.Fatalf("mo searches users: %v", err)
	}
	usersList, _ := found.([]any)
	if len(usersList) != 1 {
		t.Fatalf("expected 1 user matching Ada, got %v", found)
	}
	adaFields, err := ut.Fields("User", usersList[0])
	if err != nil {
		t.Fatal(err)
	}
	if adaFields["principal"] != "user:ada" || adaFields["name"] != "Ada Lovelace" {
		t.Fatalf("unexpected user fields: %v", adaFields)
	}
	if adaFields["email"] != nil || adaFields["login"] != nil {
		t.Fatalf("member search leaked private email/login: %v", adaFields)
	}

	// Member reads their notifications (and sees a notification sent to them).
	nt := sval.New(mo.Session().PeerFacet("rookery.notify"))
	if _, err := ada.Call(ctx, "rookery.notify", "Notify.send", nt.MustStruct("Send", map[string]any{
		"to":      "user:mo",
		"kind":    "rookery.test",
		"title":   "Ping",
		"data":    map[string]any{},
		"actions": []any{},
	})); err != nil {
		t.Fatalf("ada sends notification: %v", err)
	}
	nPageOut, err := mo.Call(ctx, "rookery.notify", "Notify.list", nt.MustStruct("NotifyQuery", map[string]any{"unreadOnly": false}))
	if err != nil {
		t.Fatalf("mo lists notifications: %v", err)
	}
	nPage, err := nt.Fields("NotificationPage", nPageOut)
	if err != nil {
		t.Fatal(err)
	}
	if nPage["unread"] != uint64(1) || len(sval.List(nPage, "notifications")) != 1 {
		t.Fatalf("unexpected notification page: %v", nPage)
	}

	// Member sets and reads a client.* preference in rookery.settings.
	stt := sval.New(mo.Session().PeerFacet("rookery.settings"))
	if _, err := mo.Call(ctx, "rookery.settings", "Settings.set", stt.MustStruct("SetSetting", map[string]any{
		"namespace": "rookery",
		"key":       "client.console.theme",
		"scope":     stt.Enum("Scope.user"),
		"value":     stt.MustUnion("Value", "text", "dark"),
	})); err != nil {
		t.Fatalf("mo sets client preference: %v", err)
	}
	gotPref, err := mo.Call(ctx, "rookery.settings", "Settings.get", stt.MustStruct("SettingKey", map[string]any{
		"namespace": "rookery",
		"key":       "client.console.theme",
	}))
	if err != nil {
		t.Fatalf("mo gets client preference: %v", err)
	}
	prefFields, err := stt.Fields("Setting", gotPref)
	if err != nil {
		t.Fatal(err)
	}
	if _, v := stt.Variant("Value", prefFields["value"]); v != "dark" {
		t.Fatalf("unexpected setting value: %v", prefFields["value"])
	}
	_ = value.UUID{}
}
