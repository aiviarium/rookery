package auditfacet_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/auditfacet"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestImplementsInterface(t *testing.T) {
	f, err := auditfacet.Build(facet.Deps{State: statetest.New(t),
		Caller: func(context.Context, *session.ServerCall) rk.Actor { return rk.System }})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Audit)
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.OK
}

// Listing and following the record are for administrators; anyone may
// record what they did, in their own namespace.
func TestAuditIsForAdministrators(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	p := statetest.New(t)
	var who testenv.Actor
	f, err := auditfacet.Build(facet.Deps{State: p, Caller: who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	seq, err := p.Audit().Record(e.Ctx, rk.AuditEntry{Actor: testenv.AdminPrincipal, Action: "demo.did", Details: rk.Values{}})
	if err != nil {
		t.Fatal(err)
	}
	list := func() error {
		_, err := e.Call(c, auditfacet.Name, "Audit.list", func(t *sval.Types) any {
			return t.MustStruct("AuditQuery", map[string]any{"actions": []any{}, "failedOnly": false})
		})
		return err
	}
	follow := func() error {
		ctx, cancel := context.WithTimeout(e.Ctx, 5*time.Second)
		defer cancel()
		pf := c.Session().PeerFacet(auditfacet.Name)
		cc, err := c.Open(ctx, auditfacet.Name, "Audit.follow", sval.New(pf).MustStruct("AuditFollow", map[string]any{"actions": []any{}, "after": seq - 1}), nil)
		if err != nil {
			return err
		}
		defer func() { _ = cc.Cancel(status.Cancelled) }()
		_, err = cc.Recv(ctx)
		return err
	}
	for _, a := range []rk.Actor{
		{Principal: testenv.MemberPrincipal, Groups: []string{testenv.MemberGroup}},
		{Principal: "user:ops", Groups: []string{"group:ops"}},
		{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}, Plugin: "demo", Permissions: []string{"jobs"}},
	} {
		who.Set(a)
		if err := list(); code(err) != status.PermissionDenied {
			t.Errorf("%v lists the audit record: %v", a, err)
		}
		if err := follow(); code(err) != status.PermissionDenied {
			t.Errorf("%v follows the audit record: %v", a, err)
		}
	}
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	if err := list(); err != nil {
		t.Fatalf("an administrator lists: %v", err)
	}
	if err := follow(); err != nil {
		t.Fatalf("an administrator follows: %v", err)
	}
}
