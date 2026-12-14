package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestDecodeSettings(t *testing.T) {
	type settings struct{ BaseURL string }
	for _, tc := range []struct {
		name, raw string
		want      string
		bad       bool
	}{
		{"empty", ``, "keep", false},
		{"null", `null`, "keep", false},
		{"object", `{"BaseURL":"https://x"}`, "https://x", false},
		{"not json", `{`, "keep", true},
		{"wrong type", `{"BaseURL":3}`, "keep", true},
	} {
		s := settings{BaseURL: "keep"}
		err := DecodeSettings(json.RawMessage(tc.raw), &s)
		var le *llm.Error
		if tc.bad != errors.As(err, &le) {
			t.Errorf("%s: err = %v, want an error: %v", tc.name, err, tc.bad)
			continue
		}
		if tc.bad && (le.Code != llm.CodeInvalidRequest || le.Scope != llm.ScopeCredential || le.Message != "account settings are not valid JSON") {
			t.Errorf("%s: err = %+v", tc.name, le)
		}
		if err == nil && s.BaseURL != tc.want {
			t.Errorf("%s: BaseURL = %q, want %q", tc.name, s.BaseURL, tc.want)
		}
	}
}

func TestClampPercent(t *testing.T) {
	for in, want := range map[float64]float64{-5: 0, 0: 0, 42.5: 42.5, 100: 100, 250: 100, math.Inf(1): 100, math.Inf(-1): 0} {
		if got := ClampPercent(in); got != want {
			t.Errorf("ClampPercent(%v) = %v, want %v", in, got, want)
		}
	}
	if got := ClampPercent(math.NaN()); !math.IsNaN(got) {
		t.Errorf("ClampPercent(NaN) = %v, want NaN", got)
	}
}

func TestFirstNonBlank(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"", "  ", "\t"}, ""},
		{[]string{"", " a ", "b"}, "a"},
		{[]string{"b"}, "b"},
	} {
		if got := FirstNonBlank(tc.in...); got != tc.want {
			t.Errorf("FirstNonBlank(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestModelListLogWritesAFailureOnceUntilItChangesOrAReadWorks(t *testing.T) {
	var buf bytes.Buffer
	log := NewModelListLog("ext", &buf)
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "SECRET-0123456789abcdefghij"}
	lines := func() int { return strings.Count(buf.String(), "\n") }

	log.Failed("a", cred, "HTTP 401 for SECRET-0123456789abcdefghij", BuiltinModelList)
	log.Failed("a", cred, "HTTP 401 for SECRET-0123456789abcdefghij", BuiltinModelList)
	if lines() != 1 || strings.Contains(buf.String(), "SECRET") {
		t.Fatalf("log = %q, want one line without the credential", buf.String())
	}
	if want := "ext: reading the model list failed (HTTP 401 for [redacted]); serving the built-in list\n"; buf.String() != want {
		t.Errorf("log = %q, want %q", buf.String(), want)
	}
	log.Failed("a", cred, "HTTP 500", BuiltinModelList)
	log.Failed("a", cred, "HTTP 500", "the gateway has no model list")
	log.Failed("b", cred, "HTTP 500", "the gateway has no model list")
	if lines() != 4 {
		t.Errorf("a changed reason, a changed outcome and another account made %d lines, want 4: %q", lines(), buf.String())
	}
	log.OK("b")
	log.Failed("b", cred, "HTTP 500", "the gateway has no model list")
	if lines() != 5 {
		t.Errorf("a failure after a read that worked was not logged: %q", buf.String())
	}
}

func TestRequestFailureNamesNoHostOrReply(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("Get https://secret.example: %w", context.DeadlineExceeded), "the request timed out"},
		{&net.DNSError{Name: "secret.example", Err: "no such host"}, "the host name could not be resolved"},
		{&net.OpError{Op: "dial", Addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 1}, Err: errors.New("refused")}, "the connection failed"},
		{errors.New("denied for person@example.test"), "the request failed"},
	} {
		if got := RequestFailure(tc.err); got != tc.want {
			t.Errorf("RequestFailure(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestBaseURL(t *testing.T) {
	for raw, want := range map[string]string{
		"":                          "",
		"  ":                        "",
		"/":                         "",
		"https://example.test":      "https://example.test",
		"https://example.test/":     "https://example.test",
		"https://example.test//":    "https://example.test",
		"https://example.test/ ":    "https://example.test",
		" https://example.test/\n":  "https://example.test",
		"https://example.test/v1/":  "https://example.test/v1",
		"\thttps://example.test/v1": "https://example.test/v1",
	} {
		if got := BaseURL(raw); got != want {
			t.Errorf("BaseURL(%q) = %q, want %q", raw, got, want)
		}
	}
}
