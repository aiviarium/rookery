package codes_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/internal/codes"
	"github.com/aiviarium/rookery/rookery/rk"
)

// TestFailureCleansAFailureErrorsMessage: a failure's message reaches a
// client without Sparrow's protocol prefix, as any other error's does.
func TestFailureCleansAFailureErrorsMessage(t *testing.T) {
	f := codes.Failure(&rk.FailureError{Failure: rk.Failure{Code: 13, Reason: "machine.create_failed",
		Message: "sparrow: internal: building the image"}})
	if f.Message != "building the image" {
		t.Fatalf("the message is %q", f.Message)
	}
	if f.Reason != "machine.create_failed" || f.Code != 13 {
		t.Fatalf("the failure is %+v", f)
	}
	se := codes.Failure(&session.Error{Code: status.Internal, Message: "sparrow: internal: no answer"})
	if se.Message != "no answer" {
		t.Fatalf("a call error's message is %q", se.Message)
	}
}
