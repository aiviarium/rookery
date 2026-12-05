// Package codes maps rk's errors to Sparrow's core status codes,
// for facets and for jobs' failures.
package codes

import (
	"context"
	"errors"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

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

// Failure turns an error into a failure, keeping a failure's own reason.
func Failure(err error) *rk.Failure {
	if err == nil {
		return nil
	}
	var f *rk.FailureError
	if errors.As(err, &f) {
		c := f.Failure
		return &c
	}
	return &rk.Failure{Code: uint64(Of(err)), Message: err.Error()}
}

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
