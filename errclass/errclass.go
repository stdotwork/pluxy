// Package errclass carries the class of an error as data: a stable name that the code that fails
// sets and the code that handles the failure checks, so no caller matches words in a message.
package errclass

import (
	"errors"
	"fmt"
)

// Class names a kind of failure ("timeout", "login_running"). It is an error itself, so
// errors.Is(err, c) reports whether err has class c, and its string can be the error code a wire
// format carries.
type Class string

func (c Class) Error() string { return string(c) }

// Errorf returns an error whose message is fmt.Errorf(format, a...)'s and whose class is c.
// Errors wrapped with %w stay reachable through errors.Is and errors.As.
func (c Class) Errorf(format string, a ...any) error {
	return &classed{class: c, err: fmt.Errorf(format, a...)}
}

// Wrap returns err with class c and err's own message, or nil when err is nil.
func (c Class) Wrap(err error) error {
	if err == nil {
		return nil
	}
	return &classed{class: c, err: err}
}

// Of returns the class of err: the first Class in err's tree, depth first as errors.As walks
// it, or "" when it has none.
func Of(err error) Class {
	var c Class
	errors.As(err, &c)
	return c
}

type classed struct {
	class Class
	err   error
}

func (e *classed) Error() string { return e.err.Error() }

func (e *classed) Unwrap() []error { return []error{e.class, e.err} }
