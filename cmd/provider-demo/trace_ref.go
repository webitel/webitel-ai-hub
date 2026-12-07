package main

import "errors"

// tracedError is a failure that knows which trace it happened in, so the API can
// say where to look. It adds nothing to the message.
type tracedError struct {
	err     error
	traceID string
}

func (e tracedError) Error() string { return e.err.Error() }

func (e tracedError) Unwrap() error { return e.err }

// withTrace marks err with the trace it happened in; no trace, no mark.
func withTrace(err error, traceID string) error {
	if err == nil || traceID == "" {
		return err
	}

	return tracedError{err: err, traceID: traceID}
}

// traceIDOf is the trace a failure happened in, or "".
func traceIDOf(err error) string {
	var te tracedError
	if errors.As(err, &te) {
		return te.traceID
	}

	return ""
}

// traceHeader carries the trace ID of a failed request.
const traceHeader = "X-Trace-Id"
