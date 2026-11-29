// Package secret holds a key, token or password so that printing, logging or encoding the value
// that holds it never shows it.
package secret

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
)

// Mask is what every printed or logged form of a Value shows.
const Mask = "[redacted]"

// ErrEncode is the error JSON and text encoding of a Value return, so the value is never written
// out by accident, as itself or as Mask in place of it.
var ErrEncode = errors.New("secret: a Value is not encoded; store Expose() where the secret is meant to be written")

// Value holds a secret. Its zero value holds "". fmt prints it as Mask with every verb, also as a
// field of a struct printed whole, slog logs it as Mask, and JSON and text encoding fail with
// ErrEncode. Values cannot be compared with ==: use Equal.
type Value struct {
	_ [0]func()
	p *string
}

// New returns a Value holding s.
func New(s string) Value {
	if s == "" {
		return Value{}
	}
	return Value{p: &s}
}

// Expose returns the secret, for the one place that sends or stores it.
func (v Value) Expose() string {
	if v.p == nil {
		return ""
	}
	return *v.p
}

// IsZero reports whether v holds "".
func (v Value) IsZero() bool { return v.p == nil }

// Equal reports whether v and o hold the same secret, in time that depends only on their
// lengths.
func (v Value) Equal(o Value) bool {
	return subtle.ConstantTimeCompare([]byte(v.Expose()), []byte(o.Expose())) == 1
}

func (v Value) String() string { return Mask }

func (v Value) GoString() string { return "secret.Value(" + Mask + ")" }

func (v Value) Format(f fmt.State, verb rune) {
	switch {
	case verb == 'v' && f.Flag('#'):
		fmt.Fprint(f, v.GoString())
	case verb == 'q':
		fmt.Fprintf(f, "%q", Mask)
	default:
		fmt.Fprint(f, Mask)
	}
}

func (v Value) LogValue() slog.Value { return slog.StringValue(Mask) }

func (v Value) MarshalJSON() ([]byte, error) { return nil, ErrEncode }

func (v Value) MarshalText() ([]byte, error) { return nil, ErrEncode }

func (v *Value) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*v = New(s)
	return nil
}

func (v *Value) UnmarshalText(b []byte) error {
	*v = New(string(b))
	return nil
}
