package serverfacet

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/migrateidentity"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// MigrateIdentityKind is the job that moves the server off the identity
// stack of an earlier release.
const MigrateIdentityKind = "server.migrate_identity"

// migrateIdentity starts the job that imports the stack's people into the
// built-in issuer and has the upgrade unit switch the server to it, or, with
// removeStack, has the unit remove the stopped stack.
func (f *serverFacet) migrateIdentity(ctx context.Context, call *session.ServerCall) (any, error) {
	who, err := f.d.Who(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := facet.NeedAdmin(who); err != nil {
		return nil, err
	}
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := f.t.Fields("MigrateIdentity", in)
	if err != nil {
		return nil, err
	}
	remove, _ := r["removeStack"].(bool)
	if !remove && f.d.IdentityMove == nil {
		return nil, rk.Fail(9, "server.no_identity_stack", "this server keeps no identity stack of an earlier release, so there is nothing to move; to remove a stack that a move stopped, ask with remove_stack")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	j, err := f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: MigrateIdentityKind, Subject: "server://rookery", MaxAttempts: 1, CreatedBy: who.Principal,
		Params: rk.Values{"by": who.Principal, "removeStack": remove}})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("JobRef", map[string]any{"id": value.UUID(j.ID), "kind": j.Kind, "subject": j.Subject}), nil
}

// migrateIdentityJob imports the stack's people, then asks the upgrade
// unit to stop the stack and switch the server, and follows it until the
// server restarts. The result holds each person's invite. How the switch
// comes out is in Server.status after the restart.
func (f *serverFacet) migrateIdentityJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	by, _ := job.Params["by"].(string)
	remove, _ := job.Params["removeStack"].(bool)
	var ch facet.Restorer
	if f.d.Restore != nil {
		ch = f.d.Restore
	} else if f.d.Upgrade != nil {
		ch = f.d.Upgrade
	}
	if ch == nil {
		return nil, rk.Fail(9, "server.no_upgrade_unit", "this server cannot change itself")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	logf := func(level, text string) { _ = run.Log(ctx, rk.LogLine{Level: level, Text: text}) }
	action, what, result := upgrade.ActionRemoveIdentityStack, "remove the stopped stack", rk.Values{}
	if !remove {
		action, what = upgrade.ActionMigrateIdentity, "stop the stack and switch the server to the built-in issuer"
		if f.d.IdentityMove == nil {
			return nil, rk.Fail(9, "server.no_identity_stack", "this server keeps no identity stack of an earlier release, so there is nothing to move")
		}
		var err error
		if result, err = f.d.IdentityMove.Migrate(ctx, by, logf); err != nil {
			var ps migrateidentity.Problems
			if errors.As(err, &ps) {
				return nil, rk.Fail(9, "server.migrate_preflight", err.Error())
			}
			return nil, rk.Fail(9, "server.migrate_import", err.Error())
		}
	}
	id := upgrade.NewID()
	if err := ch.Ask(upgrade.Request{ID: id, Action: action, Job: hex.EncodeToString(job.ID[:]), By: by}); err != nil {
		return nil, rk.Fail(9, "server.migrate_asked", err.Error())
	}
	logf(rk.LogInfo, "asked the upgrade unit to "+what)
	st, err := followUnit(ctx, ch, id, "migrate", logf)
	if err != nil {
		return nil, err
	}
	result["state"] = st.State
	return result, nil
}
