package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/internal/signal"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

// TestTransactionSignals checks that a store write inside dbtx.Begin joins
// the transaction, rolls back cleanly without a signal, and sends its
// signals only after a commit (storage.backend.signal_after_commit,
// storage.backend.signals_in_process).
func TestTransactionSignals(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := sqlitetest.Store(t)
	if _, err := s.Users().Ensure(ctx, "user:ada", api.Profile{Name: "Ada"}); err != nil {
		t.Fatal(err)
	}
	audit := s.Signal(ctx, signal.Audit)
	inbox := s.Signal(ctx, signal.Inbox("user:ada"))

	write := func(ctx context.Context, tx *sql.Tx) error {
		if _, err := s.Audit().Record(ctx, api.AuditEntry{Actor: "user:ada", Action: "test"}); err != nil {
			return err
		}
		if _, err := s.Notify().Send(ctx, api.Notification{To: "user:ada", Kind: "test", Title: "hello"}); err != nil {
			return err
		}
		if n, err := s.Audit().Head(ctx); err != nil || n != 1 {
			return fmt.Errorf("audit inside the transaction: %d %v", n, err)
		}
		select {
		case <-audit:
			return errors.New("audit signalled before commit")
		case <-inbox:
			return errors.New("inbox signalled before commit")
		default:
		}
		return nil
	}

	rollback := errors.New("roll back")
	if err := dbtx.Begin(ctx, s.Writer(), func(ctx context.Context, tx *sql.Tx) error {
		if err := write(ctx, tx); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("the rollback: %v", err)
	}
	if n, err := s.Audit().Head(ctx); err != nil || n != 0 {
		t.Fatalf("audit after rollback: %d %v", n, err)
	}
	page, err := s.Notify().List(ctx, "user:ada", api.NotifyQuery{})
	if err != nil || len(page.Notifications) != 0 {
		t.Fatalf("inbox after rollback: %v %v", page, err)
	}
	select {
	case <-audit:
		t.Fatal("audit signalled after rollback")
	case <-inbox:
		t.Fatal("inbox signalled after rollback")
	case <-time.After(100 * time.Millisecond):
	}

	if err := dbtx.Begin(ctx, s.Writer(), write); err != nil {
		t.Fatalf("the commit: %v", err)
	}
	if n, err := s.Audit().Head(ctx); err != nil || n != 1 {
		t.Fatalf("audit after commit: %d %v", n, err)
	}
	page, err = s.Notify().List(ctx, "user:ada", api.NotifyQuery{})
	if err != nil || len(page.Notifications) != 1 {
		t.Fatalf("inbox after commit: %v %v", page, err)
	}
	wait := func(ch <-chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatalf("no %s signal after commit", what)
		}
	}
	wait(audit, "audit")
	wait(inbox, "inbox")
}

// SignalsInProcess checks that the store's signals are delivered in process
// after the write that sends them commits (storage.backend.signals_in_process).
func TestSignalsInProcess(t *testing.T) {
	t.Run("storage.backend.signals_in_process", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s := sqlitetest.Store(t)
		ch := s.Signal(ctx, "test-key")
		if err := dbtx.Begin(ctx, s.Writer(), func(ctx context.Context, tx *sql.Tx) error {
			dbtx.AfterCommit(ctx, func() { s.Publish("test-key") })
			select {
			case <-ch:
				return errors.New("signalled before the commit")
			default:
				return nil
			}
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("no signal after the commit")
		}
	})
}
