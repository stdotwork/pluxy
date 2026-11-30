package errclass

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"
)

const (
	timeout      Class = "timeout"
	loginRunning Class = "login_running"
)

func TestTheClassTravelsWithTheErrorNotTheMessage(t *testing.T) {
	queue := fmt.Errorf("upstream: queue timeout after 30 requests")
	real := timeout.Errorf("upstream response header timeout after %s", "1m0s")
	if errors.Is(queue, timeout) || Of(queue) != "" {
		t.Errorf("a message that names a timeout has the timeout class")
	}
	if !errors.Is(real, timeout) || Of(real) != timeout {
		t.Errorf("Of(%v) = %q, want timeout", real, Of(real))
	}
	reworded := timeout.Errorf("the upstream sent no headers within %s", "1m0s")
	if !errors.Is(reworded, timeout) {
		t.Error("rewording the message lost the class")
	}
	if real.Error() != "upstream response header timeout after 1m0s" {
		t.Errorf("message = %q, the class must not change it", real.Error())
	}
}

func TestTheClassSurvivesWrapping(t *testing.T) {
	err := fmt.Errorf("starting the login: %w", loginRunning.Errorf("a login for %s is already running", "acct-1"))
	if !errors.Is(err, loginRunning) || Of(err) != loginRunning || errors.Is(err, timeout) {
		t.Errorf("Of(%v) = %q", err, Of(err))
	}
	inner := loginRunning.Wrap(fs.ErrExist)
	if !errors.Is(inner, fs.ErrExist) || !errors.Is(inner, loginRunning) || inner.Error() != fs.ErrExist.Error() {
		t.Errorf("Wrap lost the wrapped error or changed the message: %v", inner)
	}
	cause := fmt.Errorf("read: %w", fs.ErrNotExist)
	if err := timeout.Errorf("refresh: %w", cause); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a %w argument is not reachable")
	}
	outer := timeout.Errorf("outer: %w", loginRunning.Errorf("inner"))
	if Of(outer) != timeout || !errors.Is(outer, loginRunning) {
		t.Errorf("Of = %q, want the outermost class with the inner one still matching", Of(outer))
	}
	if timeout.Wrap(nil) != nil {
		t.Error("Wrap(nil) is not nil")
	}
	if Of(nil) != "" || Of(errors.New("plain")) != "" {
		t.Error("an error without a class has one")
	}
}
