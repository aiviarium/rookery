// Package codes maps rk's errors to Sparrow's core status codes,
// for facets and for jobs' failures.
package codes

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Of returns the core status code of an error.
func Of(err error) status.Code {
	var se *session.Error
	var f *rk.FailureError
	switch {
	case err == nil:
		return status.OK
	case errors.As(err, &se):
		return se.Code
	case errors.As(err, &f):
		return status.Code(f.Failure.Code)
	case errors.Is(err, rk.ErrNotFound):
		return status.NotFound
	case errors.Is(err, rk.ErrExists):
		return status.AlreadyExists
	case errors.Is(err, rk.ErrInvalid):
		return status.InvalidArgument
	case errors.Is(err, rk.ErrConflict):
		return status.Aborted
	case errors.Is(err, rk.ErrPrecondition):
		return status.FailedPrecondition
	case errors.Is(err, rk.ErrDenied):
		return status.PermissionDenied
	case errors.Is(err, rk.ErrClosed):
		return status.Unavailable
	case errors.Is(err, context.DeadlineExceeded):
		return status.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return status.Cancelled
	}
	return status.Internal
}

// Failure turns an error into a failure with Rookery's error detail
// (rookery.topology.detail_in_failures): a failure keeps its own, a call
// error the detail it carries, and any other error gets its code's name as
// its reason. Sparrow's protocol prefixes are dropped from the message.
func Failure(err error) *rk.Failure {
	if err == nil {
		return nil
	}
	var f *rk.FailureError
	if errors.As(err, &f) {
		c := f.Failure
		c.Message = conform.CleanMessage(c.Message)
		return &c
	}
	code := Of(err)
	out := &rk.Failure{Code: uint64(code), Message: conform.CleanMessage(err.Error()), Reason: code.String(), Retryable: conform.Retryable(code)}
	if d, ok := detailTypes().DetailOf(err); ok {
		out.Reason, out.Fix, out.Retryable = d.Reason, d.Fix, d.Retryable
		if d.Message != "" {
			out.Message = d.Message
		}
	}
	if out.Message == "" {
		out.Message = strings.ReplaceAll(code.String(), "_", " ")
	}
	return out
}

// detailTypes decode Rookery's error detail, which every interface's
// facet carries with the same type ids.
var detailTypes = sync.OnceValue(func() *sval.Types { return sval.New(conform.Facet(interfaces.Jobs, "")) })

// Permanent reports whether an error says the work cannot succeed by
// trying again: the input or the state is wrong, not the moment.
func Permanent(err error) bool {
	switch Of(err) {
	case status.InvalidArgument, status.NotFound, status.AlreadyExists, status.PermissionDenied,
		status.FailedPrecondition, status.Unimplemented, status.OutOfRange:
		return true
	}
	return false
}
