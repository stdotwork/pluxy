package commands

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func ptr(n int) *int { return &n }

func TestCheck(t *testing.T) {
	many := make([]Decl, MaxCommands+1)
	for i := range many {
		many[i] = Decl{Name: "c" + strings.Repeat("a", i%5) + string(rune('a'+i%26)) + strings.Repeat("b", i/26), Summary: "s"}
	}
	for _, tc := range []struct {
		name  string
		decls []Decl
		want  string
	}{
		{"none", nil, ""},
		{"minimal", []Decl{{Name: "a", Summary: "Does it."}}, ""},
		{"full", []Decl{{Name: "example-count", Summary: "Counts.", Usage: "[--slow] [n]", TimeoutSeconds: ptr(3600)}}, ""},
		{"longest name", []Decl{{Name: "a" + strings.Repeat("b", 62) + "c", Summary: "s"}}, ""},
		{"name too long", []Decl{{Name: "a" + strings.Repeat("b", 63) + "c", Summary: "s"}}, "name must be"},
		{"empty name", []Decl{{Summary: "s"}}, "name must be"},
		{"starts with digit", []Decl{{Name: "1a", Summary: "s"}}, "name must be"},
		{"starts with dash", []Decl{{Name: "-a", Summary: "s"}}, "name must be"},
		{"ends with dash", []Decl{{Name: "a-", Summary: "s"}}, "name must be"},
		{"upper case", []Decl{{Name: "Ab", Summary: "s"}}, "name must be"},
		{"underscore", []Decl{{Name: "a_b", Summary: "s"}}, "name must be"},
		{"no summary", []Decl{{Name: "a"}}, "summary must be"},
		{"summary too long", []Decl{{Name: "a", Summary: strings.Repeat("x", 301)}}, "summary must be"},
		{"summary on two lines", []Decl{{Name: "a", Summary: "x\ny"}}, "summary must be"},
		{"usage too long", []Decl{{Name: "a", Summary: "s", Usage: strings.Repeat("x", 201)}}, "usage must be"},
		{"usage on two lines", []Decl{{Name: "a", Summary: "s", Usage: "x\ty"}}, "usage must be"},
		{"timeout zero", []Decl{{Name: "a", Summary: "s", TimeoutSeconds: ptr(0)}}, "timeout_seconds must be"},
		{"timeout too long", []Decl{{Name: "a", Summary: "s", TimeoutSeconds: ptr(3601)}}, "timeout_seconds must be"},
		{"twice", []Decl{{Name: "a", Summary: "s"}, {Name: "a", Summary: "t"}}, "used twice"},
		{"too many", many, "more than 32"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Check(tc.decls)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("Check: %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("Check = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestCheckNamesTheCommand(t *testing.T) {
	err := Check([]Decl{{Name: "ok", Summary: "s"}, {Name: "bad", Summary: ""}})
	if err == nil || !strings.Contains(err.Error(), "contributes.commands[1] (bad)") {
		t.Fatalf("Check = %v, want the second command named", err)
	}
}

func TestDeclRefusesAnUnknownField(t *testing.T) {
	var d Decl
	err := json.Unmarshal([]byte(`{"name":"a","summary":"s","args":[]}`), &d)
	if err == nil || !strings.Contains(err.Error(), "args") {
		t.Fatalf("Unmarshal = %v, want an unknown field error", err)
	}
}

func TestTimeout(t *testing.T) {
	if got := (Decl{}).Timeout(); got != 600*time.Second {
		t.Errorf("default timeout %s, want 10m", got)
	}
	if got := (Decl{TimeoutSeconds: ptr(1)}).Timeout(); got != time.Second {
		t.Errorf("timeout %s, want 1s", got)
	}
}

func TestNames(t *testing.T) {
	got := Names([]Decl{{Name: "b"}, {Name: "a"}})
	if len(got) != 2 || got[0] != "b" || got[1] != "a" {
		t.Errorf("Names = %v, want the declaration order", got)
	}
}
