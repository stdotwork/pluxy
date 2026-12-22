package jsonscan

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/bits"
	"strings"
	"testing"
)

func FuzzMayHaveMemberNeverMissesAMember(f *testing.F) {
	for _, s := range []string{
		`{"stop_key":1}`, `{"STOP_KEY":null}`, "{\"\u017ftop_\u212aey\":1}", `{"st\u006fp_key":1}`, `{"a":{"stop_key":1}}`,
		`{"a":"\"stop_key\":1"}`, `{"a":1,"stop_key":1,"stop_key":2}`, `{"a":1} {"stop_key":1}`, `[{"stop_key":1}]`, `{"a":`, ` `, `null`,
		`{"a":"x\\","stop_key":1}`, `{"a":[1,"]",{"b":"}"}],"stop_key":1}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if MayHaveMember(data, "stop_key") {
			return
		}
		var v struct {
			Value json.RawMessage `json:"stop_key"`
		}
		if err := json.Unmarshal(data, &v); err == nil && v.Value != nil {
			t.Fatalf("%q: MayHaveMember says no, encoding/json reads %q", data, v.Value)
		}
	})
}

func TestMayHaveMemberLooksOnlyAtTheTopLevel(t *testing.T) {
	for _, s := range []string{`{}`, `{"a":{"stop_key":1}}`, `{"a":"\"stop_key\""}`, `{"stop":1,"key":2}`} {
		if MayHaveMember([]byte(s), "stop_key") {
			t.Errorf("%s: said to have stop_key", s)
		}
	}
}

func TestSpecialFindsTheFirstQuoteBackslashOrControl(t *testing.T) {
	check := func(w [8]byte) {
		want := 64
		for i, c := range w {
			if c < 0x20 || c == '"' || c == '\\' {
				want = i * 8
				break
			}
		}
		if got := bits.TrailingZeros64(special(binary.LittleEndian.Uint64(w[:]))) &^ 7; got != want {
			t.Fatalf("special(%q) finds bit %d, want %d", w, got, want)
		}
	}
	for a := range 256 {
		for b := range 256 {
			for _, fill := range []byte{'a', '!', ' ', '#', 0x7f, 0x80, 0xff, '[', ']'} {
				w := [8]byte{fill, fill, byte(a), byte(b), fill, fill, fill, fill}
				check(w)
				w[7], w[3] = w[3], fill
				check(w)
			}
		}
	}
}

func benchBodies() map[string][]byte {
	line := strings.Repeat("The agent read the file, then \"checked\" its callers.\\n", 12)
	escaped := strings.ReplaceAll(line, `"`, `\"`)
	bodies := map[string][]byte{}
	for _, kb := range []int{1, 100, 800} {
		var many bytes.Buffer
		many.WriteString(`{"model":"m","messages":[`)
		for i := 0; many.Len() < kb<<10; i++ {
			if i > 0 {
				many.WriteByte(',')
			}
			fmt.Fprintf(&many, `{"role":"user","content":[{"type":"text","text":"%s"},{"type":"tool_use","id":"t%d","name":"read","input":{"path":"a","limit":20}}]}`, escaped, i)
		}
		many.WriteString(`]}`)
		bodies[fmt.Sprintf("messages_%dKB", kb)] = many.Bytes()
		bodies[fmt.Sprintf("text_%dKB", kb)] = []byte(`{"model":"m","text":"` + strings.Repeat(escaped, kb<<10/len(escaped)) + `"}`)
	}
	return bodies
}

func BenchmarkBody(b *testing.B) {
	for name, body := range benchBodies() {
		if !json.Valid(body) {
			b.Fatal(name + " is not valid JSON")
		}
		dst := make([]byte, 0, len(body))
		for scan, run := range map[string]func(){
			"Valid":         func() { Valid(body) },
			"AppendCompact": func() { AppendCompact(dst, body, 0) },
			"MayHaveMember": func() { MayHaveMember(body, "context_management") },
		} {
			b.Run(scan+"/"+name, func(b *testing.B) {
				b.SetBytes(int64(len(body)))
				for b.Loop() {
					run()
				}
			})
		}
	}
}
