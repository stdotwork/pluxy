package link

import (
	"errors"
	"testing"
)

func TestMoveSafeAllowsOnlyEncryptedOrThisComputerOrATailnet(t *testing.T) {
	for address, want := range map[string]bool{
		"https://home.example.net:7589":   true,
		"https://192.168.1.20:7589":       true,
		"http://127.0.0.1:7589":           true,
		"http://[::1]:7589":               true,
		"http://100.101.102.103:7589":     true,
		"http://[fd7a:115c:a1e0::1]:7589": true,
		"http://192.168.1.20:7589":        false,
		"http://10.0.0.5:7589":            false,
		"http://home.example.net:7589":    false,
		"http://8.8.8.8:7589":             false,
		"not a url":                       false,
	} {
		if got := MoveSafe(address); got != want {
			t.Errorf("MoveSafe(%q) = %v, want %v", address, got, want)
		}
	}
}

func TestOnlyAnAnswerFromTheHomesPluxyThatKeptNothingEndsAMove(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"not linked":            {ErrNotLinked, true},
		"unsafe address":        {ErrMoveUnsafe, true},
		"conflict":              {&HomeError{Code: "conflict", Status: 409, Shaped: true}, true},
		"invalid request":       {&HomeError{Code: "invalid_request", Status: 400, Shaped: true}, true},
		"unknown device":        {&HomeError{Code: "unauthorized", Status: 401, Shaped: true}, true},
		"forbidden, plain":      {&HomeError{Code: "unexpected", Status: 403}, true},
		"no such route, plain":  {&HomeError{Code: "unexpected", Status: 404}, true},
		"too large, plain":      {&HomeError{Code: "unexpected", Status: 413}, true},
		"rate limited, shaped":  {&HomeError{Code: "rate_limited", Status: 429, Shaped: true}, true},
		"bad request, plain":    {&HomeError{Code: "unexpected", Status: 400}, false},
		"internal":              {&HomeError{Code: "internal", Status: 500, Shaped: true}, false},
		"bad gateway, plain":    {&HomeError{Code: "unexpected", Status: 502}, false},
		"empty reply":           {&HomeError{Code: "unexpected", Status: 200}, false},
		"no answer":             {homeUnreachable(errors.New("connection reset by peer")), false},
		"an answer cut too big": {&HomeError{Code: "unexpected"}, false},
	} {
		if got := MoveRefused(c.err); got != c.want {
			t.Errorf("%s: MoveRefused = %v, want %v", name, got, c.want)
		}
	}
}

func TestOnlyTheHomesOwnRefusalEndsAMoveSentAgain(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"conflict":                {&HomeError{Code: "conflict", Status: 409, Shaped: true}, true},
		"invalid request":         {&HomeError{Code: "invalid_request", Status: 400, Shaped: true}, true},
		"not linked":              {ErrNotLinked, false},
		"unsafe address":          {ErrMoveUnsafe, false},
		"unknown device":          {&HomeError{Code: "unauthorized", Status: 401, Shaped: true}, false},
		"blocked":                 {&HomeError{Code: "blocked", Status: 403, Shaped: true}, false},
		"no such route, plain":    {&HomeError{Code: "unexpected", Status: 404}, false},
		"too large":               {&HomeError{Code: "too_large", Status: 413, Shaped: true}, false},
		"rate limited":            {&HomeError{Code: "rate_limited", Status: 429, Shaped: true}, false},
		"conflict, plain":         {&HomeError{Code: "unexpected", Status: 409}, false},
		"bad request, plain":      {&HomeError{Code: "unexpected", Status: 400}, false},
		"409 with another code":   {&HomeError{Code: "busy", Status: 409, Shaped: true}, false},
		"internal":                {&HomeError{Code: "internal", Status: 500, Shaped: true}, false},
		"no answer":               {homeUnreachable(errors.New("connection reset by peer")), false},
		"an answer naming no one": {&HomeError{Code: "unexpected", Status: 200}, false},
	} {
		if got := HomeDeclinedMove(c.err); got != c.want {
			t.Errorf("%s: HomeDeclinedMove = %v, want %v", name, got, c.want)
		}
	}
}
