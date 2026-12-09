package jsonscan

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func FuzzAppendCompact(f *testing.F) {
	for _, s := range []string{
		``, ` `, `1`, ` 1 `, "\t[1 , 2]\n", `{"a" : "b c" , "d":[ ] }`, `"a <b> &   "`, "\"a b\xff\"",
		`{"a":1,}`, `[1 2]`, `{"a":"x`, `"a\"b" "c"`, `{"a":"\ud800\u00zz"}`, "\"a\nb\"", ` {} {} `, `nul`, `-0.5e+3 `,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		var want bytes.Buffer
		wantErr := json.Compact(&want, src)
		got, ok := AppendCompact([]byte("pre"), src, 0)
		if ok != (wantErr == nil) {
			t.Fatalf("%q: ok %v, json.Compact error %v", src, ok, wantErr)
		}
		if ok && string(got) != "pre"+want.String() {
			t.Fatalf("%q: got %q, want %q", src, got, "pre"+want.String())
		}
		if !ok && string(got) != "pre" {
			t.Fatalf("%q: appended %q to dst for invalid text", src, got)
		}
	})
}

func TestAppendCompactCountsTheEnclosingDepth(t *testing.T) {
	src := []byte(strings.Repeat("[", 9998) + strings.Repeat("]", 9998))
	if _, ok := AppendCompact(nil, src, 2); !ok {
		t.Error("9998 levels inside 2 refused, want them kept: 10000 in all")
	}
	if _, ok := AppendCompact(nil, src, 3); ok {
		t.Error("9998 levels inside 3 kept, want them refused: 10001 in all, deeper than encoding/json reads")
	}
}
