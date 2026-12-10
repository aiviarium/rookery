package conform_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

func TestWithDetail(t *testing.T) {
	ts := sval.New(conform.Facet(interfaces.Machines, ""))
	inner := &session.Error{Code: status.Unavailable, Message: "the nest is offline"}
	err := conform.WithDetail(ts, fmt.Errorf("making box: %w", inner))
	var se *session.Error
	if !errors.As(err, &se) || se.Code != status.Unavailable || se.Message != "making box: the nest is offline" {
		t.Fatalf("a wrapped call error: %#v", err)
	}
	d, ok := ts.DetailOf(err)
	if !ok || d.Reason != "unavailable" || !d.Retryable || d.Message != se.Message {
		t.Fatalf("its detail: %+v %v", d, ok)
	}

	// A detail the handler gave is kept.
	own := ts.Detailed(status.FailedPrecondition, sval.Detail{Reason: "machine.busy", Message: "box has a job running", Fix: "wait"})
	if d, ok := ts.DetailOf(conform.WithDetail(ts, own)); !ok || d.Reason != "machine.busy" || d.Fix != "wait" || d.Retryable {
		t.Fatalf("the handler's own detail: %+v %v", d, ok)
	}

	// A code with a variant of its own keeps its message alone.
	nf := conform.WithDetail(ts, &session.Error{Code: status.NotFound, Message: "no machine m"})
	if _, ok := ts.DetailOf(nf); ok {
		t.Fatalf("not_found got a precondition detail")
	}

	if got := conform.CleanMessage("rookery host join exited 1: sparrow: failed_precondition: no mesh"); got != "rookery host join exited 1: no mesh" {
		t.Fatalf("cleaned: %q", got)
	}
}
