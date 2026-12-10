package conform

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// Detailed wraps a handler so that every error it returns reaches the
// caller with Rookery's error detail and without Sparrow's protocol
// prefixes in its message (rookery.topology.detail_on_every_error and
// rookery.topology.clean_messages). An error that has a detail keeps it;
// a code whose own variant fits better, such as not_found, keeps its
// message alone. A handler that is not a HandlerFunc is left as it is.
func Detailed(t *sval.Types, h session.Handler) session.Handler {
	hf, ok := h.(session.HandlerFunc)
	if !ok {
		return h
	}
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		out, err := hf(ctx, call)
		if err != nil {
			err = WithDetail(t, err)
		}
		return out, err
	})
}

// WithDetail is an error as a call error with Rookery's error detail; see
// Detailed.
func WithDetail(t *sval.Types, err error) error {
	se, ok := err.(*session.Error)
	if !ok {
		se = &session.Error{Code: session.Code(err), Message: err.Error()}
		var inner *session.Error
		if errors.As(err, &inner) {
			// A wrapped call error keeps its code and its detail.
			se.Code, se.Details = inner.Code, inner.Details
		}
	}
	msg := CleanMessage(se.Message)
	if len(se.Details) > 0 || !detailFits(se.Code) {
		if msg == se.Message {
			return se
		}
		c := *se
		c.Message = msg
		return &c
	}
	if msg == "" {
		msg = strings.ReplaceAll(se.Code.String(), "_", " ")
	}
	d := sval.Detail{Reason: se.Code.String(), Message: msg, Retryable: Retryable(se.Code)}
	out := t.Detailed(se.Code, d)
	if oe, ok := out.(*session.Error); ok {
		oe.NotDispatched, oe.Remote = se.NotDispatched, se.Remote
	}
	return out
}

// detailFits says whether the precondition variant is the detail for a
// code: the codes with a variant of their own, and cancelled, keep none.
func detailFits(c status.Code) bool {
	switch c {
	case status.OK, status.Cancelled, status.InvalidArgument, status.NotFound, status.AlreadyExists,
		status.PermissionDenied, status.Unauthenticated:
		return false
	}
	return true
}

// Retryable says whether the same call may succeed when tried again
// unchanged, by its core code alone.
func Retryable(c status.Code) bool {
	switch c {
	case status.Unavailable, status.Aborted, status.ResourceExhausted, status.DeadlineExceeded, status.NotReady:
		return true
	}
	return false
}

var protocolPrefix = regexp.MustCompile(`sparrow: [a-z_]+(: |$)`)

// CleanMessage drops Sparrow's "sparrow: code: " prefixes from a message,
// which wrapped call errors leave in it.
func CleanMessage(s string) string {
	return strings.TrimSpace(protocolPrefix.ReplaceAllString(s, ""))
}
