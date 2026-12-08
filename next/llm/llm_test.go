package llm

import "testing"

func TestErrorIsTimeout(t *testing.T) {
	cases := []struct {
		name string
		err  *Error
		want bool
	}{
		{"nil", nil, false},
		{"extension_timeout", &Error{Code: CodeExtensionTimeout, Message: "the extension sent nothing"}, true},
		{"unavailable with timeout phrase", &Error{Code: CodeUnavailable, Message: `upstream unreachable: Post "https://u.example/v1": upstream response header timeout after 1m0s`}, false},
		{"upstream with timeout phrase", &Error{Code: CodeUpstream, Message: "upstream stream idle timeout after 5m0s"}, false},
		{"unavailable without phrase", &Error{Code: CodeUnavailable, Message: "upstream unreachable"}, false},
	}
	for _, tc := range cases {
		if got := tc.err.IsTimeout(); got != tc.want {
			t.Errorf("%s: IsTimeout() = %t, want %t", tc.name, got, tc.want)
		}
	}
}
