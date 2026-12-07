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

// migrateAttempts is how many attempts the job gets: the first, which the
// restart on the built-in issuer cuts off, and one for each restart after
// it, the put-back of a switch that did not hold being the second.
const migrateAttempts = 3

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
	j, err := f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: MigrateIdentityKind, Subject: "server://rookery", MaxAttempts: migrateAttempts, CreatedBy: who.Principal,
		Params: rk.Values{"by": who.Principal, "removeStack": remove}})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("JobRef", map[string]any{"id": value.UUID(j.ID), "kind": j.Kind, "subject": j.Subject}), nil
}

// migrateIdentityJob imports the stack's people, then asks the upgrade
// unit to stop the stack and switch the server, and follows it to its end,
// which is the server's restart on the built-in issuer: the first attempt
// is cut off by it, and the attempt after finishes the job with how the
// switch came out (resumeMigration). A switch that was rolled back is the
// job's failure, under migration.rolled_back, with the cause. The result
// holds each person's invite.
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
	logf := func(level, text string) { _ = run.Log(ctx, rk.LogLine{Level: level, Text: text}) }
	// The request has the job's id, so that the attempt after a restart
	// finds the unit's state and log of it.
	id := hex.EncodeToString(job.ID[:])
	if job.Attempt > 1 {
		return f.resumeMigration(ctx, ch, id, remove, logf)
	}
	result, err := f.migrate(ctx, ch, id, by, remove, logf)
	if err != nil && ctx.Err() == nil {
		// Another attempt would take up a move that did not start, or ended.
		return nil, final(err)
	}
	return result, err
}

func (f *serverFacet) migrate(ctx context.Context, ch facet.Restorer, id, by string, remove bool, logf func(level, text string)) (rk.Value, error) {
	if err := canStart(f.d); err != nil {
		return nil, err
	}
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
	if err := ch.Ask(upgrade.Request{ID: id, Action: action, Job: id, By: by}); err != nil {
		return nil, rk.Fail(9, "server.migrate_asked", err.Error())
	}
	logf(rk.LogInfo, "asked the upgrade unit to "+what)
	// Only the end of the switch ends the job: the restart that comes
	// first cuts this attempt off, and the next one finishes the job.
	st, err := followUnit(ctx, ch, id, "migrate", logf, upgrade.Done)
	if err != nil {
		return nil, migrationEnd(err)
	}
	result["state"] = st.State
	return result, nil
}

// resumeMigration is the attempt after the server restarted for the switch
// it asked of the unit: it follows the unit to its end, and finishes the
// job with it. The people were imported before, so the result is the invites
// the move kept.
func (f *serverFacet) resumeMigration(ctx context.Context, ch facet.Restorer, id string, remove bool, logf func(level, text string)) (rk.Value, error) {
	logf(rk.LogInfo, "the server restarted; the upgrade unit's log again from its start, to the end of the move")
	st, err := followUnit(ctx, ch, id, "migrate", logf, upgrade.Done)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		var fe *rk.FailureError
		if errors.As(err, &fe) && fe.Failure.Reason == "server.migrate_unit" {
			return nil, rk.Fail(9, "migration.interrupted", "the server restarted before the upgrade unit took the move up, so only the people were imported: run `rookery server migrate-identity` again, which skips them")
		}
		return nil, final(migrationEnd(err))
	}
	result := rk.Values{}
	if !remove && f.d.MigrationResult != nil {
		if result, err = f.d.MigrationResult(); err != nil {
			logf(rk.LogWarn, "cannot read the invites the move kept: "+err.Error())
			result = rk.Values{}
		}
	}
	result["state"] = st.State
	return result, nil
}

// migrationEnd names how a switch that did not hold ended the job, as the
// spec does: rolled back, or failed.
func migrationEnd(err error) error {
	var fe *rk.FailureError
	if errors.As(err, &fe) {
		switch fe.Failure.Reason {
		case "server.migrate_" + upgrade.RolledBack:
			return rk.Fail(9, "migration.rolled_back", fe.Failure.Message)
		case "server.migrate_" + upgrade.Failed:
			return rk.Fail(9, "migration.failed", fe.Failure.Message)
		}
	}
	return err
}

// final makes err a failure that no other attempt takes up, as a
// failed precondition is.
func final(err error) error {
	var fe *rk.FailureError
	if errors.As(err, &fe) {
		if fe.Failure.Code == 14 {
			return rk.Fail(9, fe.Failure.Reason, fe.Failure.Message)
		}
		return err
	}
	return rk.Fail(9, "server.migrate_error", err.Error())
}
