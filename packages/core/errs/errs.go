// Package errs is Starpath's error type: a stable code from packages/contracts (errors.md),
// a message and hint for people, machine-readable details, and the exit code and error body
// every interface uses (docs/TECHNICAL.md, Error handling).
package errs

import (
	"context"
	"errors"
	"fmt"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// Error is a Starpath error with a stable code.
type Error struct {
	Code    gen.ErrorCode
	Message string
	Hint    string
	Details map[string]any
	// Cause is the underlying error. It is for logs and --verbose output, never for the
	// error body, which must not leak internal detail.
	Cause error
}

// Option customizes an Error.
type Option func(*Error)

// WithMessage replaces the registry's default message.
func WithMessage(format string, args ...any) Option {
	return func(e *Error) { e.Message = fmt.Sprintf(format, args...) }
}

// WithHint replaces the registry's default hint.
func WithHint(hint string) Option { return func(e *Error) { e.Hint = hint } }

// WithDetail adds one machine-readable detail.
func WithDetail(key string, value any) Option {
	return func(e *Error) {
		if e.Details == nil {
			e.Details = map[string]any{}
		}
		e.Details[key] = value
	}
}

// WithCause records the underlying error.
func WithCause(cause error) Option { return func(e *Error) { e.Cause = cause } }

// New returns an error with the given code. Message and hint default to the registry's.
// An unknown code panics: codes are constants from contracts/gen, so it is a programming
// error.
func New(code gen.ErrorCode, opts ...Option) *Error {
	info, ok := gen.Errors[code]
	if !ok {
		panic(fmt.Sprintf("errs: unknown error code %q", code))
	}
	e := &Error{Code: code, Message: info.Message, Hint: info.Hint}
	for _, o := range opts {
		o(e)
	}
	return e
}

// Wrap returns an error with the given code and cause.
func Wrap(code gen.ErrorCode, cause error, opts ...Option) *Error {
	return New(code, append([]Option{WithCause(cause)}, opts...)...)
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

// From converts any error to an *Error: Starpath errors are returned as they are (found
// with errors.As), deadlines become TIMEOUT, cancellations INTERRUPTED, and anything else
// INTERNAL with the original as its cause. From(nil) is nil.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	switch {
	case errors.As(err, &e):
		return e
	case errors.Is(err, context.DeadlineExceeded):
		return Wrap(gen.ErrTimeout, err)
	case errors.Is(err, context.Canceled):
		return Wrap(gen.ErrInterrupted, err)
	default:
		return Wrap(gen.ErrInternal, err)
	}
}

// ExitCode is the process exit code for an error: 0 for nil, otherwise the registry's
// exit code of its code (errors.md, Exit codes).
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	return gen.Errors[From(err).Code].ExitCode
}

// Body is the error body of schemas/error.v1.json. It holds the code, message, hint and
// details, never the cause.
func Body(err error) gen.ErrorBody {
	e := From(err)
	detail := gen.ErrorDetail{Code: string(e.Code), Message: e.Message}
	if e.Hint != "" {
		hint := e.Hint
		detail.Hint = &hint
	}
	if len(e.Details) > 0 {
		detail.Details = gen.ErrorBodyErrorDetails(e.Details)
	}
	return gen.ErrorBody{Error: detail}
}

// Is reports whether err is a Starpath error with the given code.
func Is(err error, code gen.ErrorCode) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}
