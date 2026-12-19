package llm

import (
	"net/http"
	"testing"
)

func TestErrorNamed(t *testing.T) {
	for name, want := range namedErrors {
		got, ok := ErrorNamed(" " + name + " ")
		if !ok || got != want {
			t.Errorf("ErrorNamed(%q) = %+v, %v; want %+v", name, got, ok, want)
		}
		if want.Status < http.StatusBadRequest || want.Status > 599 {
			t.Errorf("%q stands for status %d, want a 4xx or 5xx", name, want.Status)
		}
		if ErrorNamedInvalid(name) && want.Code != CodeInvalidRequest && want.Code != CodeAuth {
			t.Errorf("%q starts with invalid_ and is %s", name, want.Code)
		}
	}
	if got, ok := ErrorNamed("OVERLOADED_ERROR"); !ok || got.Status != 529 || got.Code != CodeUnavailable {
		t.Errorf("ErrorNamed(OVERLOADED_ERROR) = %+v, %v", got, ok)
	}
	if _, ok := ErrorNamed("something_else"); ok {
		t.Error("ErrorNamed(something_else) matched")
	}
	if !ErrorNamedInvalid("invalid_prompt") || ErrorNamedInvalid("not_invalid_") {
		t.Error("ErrorNamedInvalid does not follow the invalid_ prefix")
	}
}
