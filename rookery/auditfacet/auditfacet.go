// Package auditfacet is the facet rookery.audit (interface rookery.audit@1):
// what Rookery's callers did. Reading it, and following it, are for
// administrators; anyone records their own actions.
package auditfacet

import (
	"context"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

type auditFacet struct{ facet.Base }

// Name is the facet's name.
const Name = "rookery.audit"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &auditFacet{facet.NewBase(d, interfaces.Audit, Name)}
	return f.Bind(map[string]facet.Handler{
		"Audit.list":   f.list,
		"Audit.follow": f.follow,
		"Audit.record": f.record,
	})
}

func (f *auditFacet) entryOut(e rk.AuditEntry) value.Struct {
	return f.Struct("AuditEntry", map[string]any{"seq": e.Seq, "at": e.At, "actor": e.Actor, "via": facet.Opt(e.Via),
		"action": e.Action, "subject": facet.Opt(e.Subject), "details": f.ValuesOut(e.Details), "outcome": f.FailureOut(e.Outcome)})
}

func (f *auditFacet) list(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	if err := facet.NeedAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.Input(call, "AuditQuery")
	if err != nil {
		return nil, err
	}
	page, err := f.D.State.Audit().List(ctx, rk.AuditQuery{Actor: sval.String(in, "actor"), Actions: facet.Strings(sval.List(in, "actions")),
		Subject: sval.String(in, "subject"), Since: facet.TimeIn(in["since"]), Until: facet.TimeIn(in["until"]), FailedOnly: in["failedOnly"] == true,
		Limit: int(min(sval.Uint(in, "limit"), 500)), After: facet.CursorIn(in["after"])})
	if err != nil {
		return nil, err
	}
	es := make([]any, len(page.Entries))
	for i, e := range page.Entries {
		es[i] = f.entryOut(e)
	}
	return f.Struct("AuditPage", map[string]any{"entries": es, "next": facet.CursorOut(page.Next)}), nil
}

func (f *auditFacet) follow(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	if err := facet.NeedAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.Input(call, "AuditFollow")
	if err != nil {
		return nil, err
	}
	actions := facet.Strings(sval.List(in, "actions"))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a := f.D.State.Audit()
	changed := a.Changed(ctx)
	after, ok := in["after"].(uint64)
	if !ok {
		if after, err = a.Head(ctx); err != nil {
			return nil, err
		}
	}
	for {
		for {
			es, err := a.Since(ctx, after, actions, 500)
			if err != nil {
				return nil, err
			}
			for _, e := range es {
				if err := call.Send(ctx, f.entryOut(e)); err != nil {
					return nil, err
				}
				after = e.Seq
			}
			if len(es) < 500 {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (f *auditFacet) record(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "AuditRecord")
	if err != nil {
		return nil, err
	}
	e := rk.AuditEntry{Actor: c.Principal, Action: sval.String(in, "action"), Subject: sval.String(in, "subject")}
	if err := c.Own("action", e.Action); err != nil {
		return nil, err
	}
	if p := sval.String(in, "onBehalfOf"); p != "" {
		// Only a node passes a person on; a person acts for themselves.
		if !c.Trusted() && !strings.HasPrefix(c.Principal, "node:") {
			return nil, session.Errorf(status.PermissionDenied, "only a node records what it did for someone")
		}
		e.Actor, e.Via = p, c.Principal
	}
	if e.Details, err = f.ValuesIn(in["details"]); err != nil {
		return nil, err
	}
	if in["outcome"] != nil {
		fl, err := f.FailureIn(in["outcome"])
		if err != nil {
			return nil, err
		}
		e.Outcome = &fl
	}
	return f.D.State.Audit().Record(ctx, e)
}
