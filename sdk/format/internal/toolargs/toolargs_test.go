package toolargs

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	readTool = `{"type":"object","additionalProperties":false,"required":["file_path"],"properties":{
		"file_path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"},"pages":{"type":"string"}}}`
	grepTool = `{"type":"object","additionalProperties":false,"required":["pattern"],"properties":{
		"pattern":{"type":"string"},"path":{"type":"string"},"output_mode":{"type":"string","enum":["content","files_with_matches","count"]},
		"-i":{"type":"boolean"},"head_limit":{"type":"number"}}}`
	editTool = `{"type":"object","additionalProperties":false,"required":["file_path","old_string","new_string"],"properties":{
		"file_path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}}}`
	todoTool = `{"type":"object","additionalProperties":false,"required":["todos"],"properties":{"todos":{"type":"array","items":{"$ref":"#/$defs/todo"}}},
		"$defs":{"todo":{"type":"object","additionalProperties":false,"required":["content","status"],"properties":{
			"content":{"type":"string"},"status":{"type":"string","enum":["pending","in_progress","completed"]},"activeForm":{"type":"string"}}}}}`
	openTool = `{"type":"object","required":["command"],"properties":{"command":{"type":"string"},"timeout":{"type":"integer"},"env":{"type":"object"},"args":{"type":"array","items":{"type":"string"}}}}`
	mixed    = `{"type":"object","properties":{"n":{"type":["integer","null"]},"v":{"anyOf":[{"type":"string"},{"type":"number"}]},"o":{"anyOf":[{"type":"object","properties":{"n":{"type":"integer"}}},{"type":"null"}]},"any":{}}}`
)

var cases = []struct{ name, schema, args, want string }{
	{"nothing wrong", readTool, `{"offset":10, "file_path":"/a"}`, `{"offset":10, "file_path":"/a"}`},
	{"a number as text", readTool, `{"file_path":"/a","offset":"10","limit":"20.0"}`, `{"file_path":"/a","offset":10,"limit":20}`},
	{"a whole number with a point", readTool, `{"file_path":"/a","offset":10.0}`, `{"file_path":"/a","offset":10}`},
	{"a fraction stays", readTool, `{"file_path":"/a","offset":10.5,"limit":"ten"}`, `{"file_path":"/a","offset":10.5,"limit":"ten"}`},
	{"text as a number", readTool, `{"file_path":"/a","pages":3}`, `{"file_path":"/a","pages":"3"}`},
	{"a boolean as text", grepTool, `{"pattern":"x","-i":"True"}`, `{"pattern":"x","-i":true}`},
	{"null for one that may be left out", grepTool, `{"pattern":"x","path":null,"-i":null}`, `{"pattern":"x"}`},
	{"null for one that is needed stays", grepTool, `{"pattern":null}`, `{"pattern":null}`},
	{"another spelling of a listed value", grepTool, `{"pattern":"x","output_mode":"FilesWithMatches"}`, `{"pattern":"x","output_mode":"files_with_matches"}`},
	{"a value not on the list stays", grepTool, `{"pattern":"x","output_mode":"lines"}`, `{"pattern":"x","output_mode":"lines"}`},
	{"another spelling of a name", editTool, `{"filePath":"/a","oldString":"b","newString":"c","replaceAll":"false"}`, `{"file_path":"/a","old_string":"b","new_string":"c","replace_all":false}`},
	{"a shorter name", readTool, `{"path":"/a"}`, `{"file_path":"/a"}`},
	{"Antigravity's own names", readTool, `{"AbsolutePath":"/a","toolSummary":"Reading a"}`, `{"file_path":"/a"}`},
	{"query for pattern, paths for path", grepTool, `{"query":"x","path":["src"]}`, `{"pattern":"x","path":"src"}`},
	{"two names it could be", editTool, `{"file_path":"/a","string":"b"}`, `{"file_path":"/a","string":"b"}`},
	{"an unknown name stays for the client to refuse", readTool, `{"file_path":"/a","encoding":"utf8"}`, `{"file_path":"/a","encoding":"utf8"}`},
	{"an optional one is not guessed at", readTool, `{"file_path":"/a","line_limit":5}`, `{"file_path":"/a","line_limit":5}`},
	{"the declared name wins", readTool, `{"file_path":"/a","filePath":"/b"}`, `{"file_path":"/a","filePath":"/b"}`},
	{"an open schema keeps extra names", openTool, `{"command":"ls","cwd":"/x","note":null}`, `{"command":"ls","cwd":"/x","note":null}`},
	{"cmd for command", openTool, `{"cmd":"ls"}`, `{"command":"ls"}`},
	{"one text for a list", openTool, `{"command":"ls","args":"-la"}`, `{"command":"ls","args":["-la"]}`},
	{"a list as text", openTool, `{"command":"ls","args":"[\"-l\",\"-a\"]","env":"{\"A\":\"1\"}"}`, `{"command":"ls","args":["-l","-a"],"env":{"A":"1"}}`},
	{"an object where text goes", editTool, `{"file_path":"/a","old_string":"","new_string":{"a": 1}}`, `{"file_path":"/a","old_string":"","new_string":"{\"a\": 1}"}`},
	{"inside a list, through $ref", todoTool, `{"todos":[{"content":"a","status":"inProgress"},{"content":"b","status":"pending","active_form":"B"}]}`, `{"todos":[{"content":"a","status":"in_progress"},{"content":"b","status":"pending","activeForm":"B"}]}`},
	{"one object for a list", todoTool, `{"todos":{"content":"a","status":"pending"}}`, `{"todos":[{"content":"a","status":"pending"}]}`},
	{"several types", mixed, `{"n":7.0,"v":2.0,"o":{"n":"3"},"any":"5"}`, `{"n":7,"v":2.0,"o":{"n":3},"any":"5"}`},
	{"null where it is allowed", mixed, `{"n":null,"o":null}`, `{"n":null,"o":null}`},
	{"beyond 2^53 stays", mixed, `{"n":1e16}`, `{"n":1e16}`},
	{"a tiny fraction stays", mixed, `{"n":2500.0000000000000001}`, `{"n":2500.0000000000000001}`},
	{"escapes and other scripts", editTool, `{"file_path":"/a","old_string":"\"é\\n\u0000 😀","new_string":"}{,\"\\\""}`, `{"file_path":"/a","old_string":"\"é\\n\u0000 😀","new_string":"}{,\"\\\""}`},
	{"no arguments", openTool, `{}`, `{}`},
	{"not an object", openTool, `[1]`, `[1]`},
	{"not JSON", openTool, `{"command":ls}`, `{"command":ls}`},
}

func TestRepair(t *testing.T) {
	for _, c := range cases {
		if got := string(Parse(json.RawMessage(c.schema)).Repair([]byte(c.args))); got != c.want {
			t.Errorf("%s: %s became %s, want %s", c.name, c.args, got, c.want)
		}
	}
}

func TestStreamGivesTheSameInAnyPieces(t *testing.T) {
	for _, c := range cases {
		schema := Parse(json.RawMessage(c.schema))
		for size := 1; size <= len(c.args); size++ {
			s := NewStream(schema)
			var out strings.Builder
			for rest := c.args; rest != ""; {
				n := min(size, len(rest))
				out.WriteString(s.Write(rest[:n]))
				rest = rest[n:]
			}
			out.WriteString(s.Close())
			var got, want any
			if json.Unmarshal([]byte(c.want), &want) != nil {
				if out.String() != c.want {
					t.Errorf("%s in pieces of %d: %s, want %s", c.name, size, out.String(), c.want)
				}
				continue
			}
			if err := json.Unmarshal([]byte(out.String()), &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s in pieces of %d: %s (%v), want %s", c.name, size, out.String(), err, c.want)
			}
		}
	}
}

func TestStreamPassesTextAtOnce(t *testing.T) {
	s := NewStream(Parse(json.RawMessage(editTool)))
	for _, step := range []struct{ in, want string }{
		{`{"file_path":"/a","new_`, `{"file_path":"/a"`},
		{`string":"one`, `,"new_string":"one`},
		{` two`, ` two`},
		{`","oldString":"thr`, `"`},
		{`ee"`, ``},
		{`}`, `,"old_string":"three"}`},
	} {
		if got := s.Write(step.in); got != step.want {
			t.Fatalf("after %s: %s, want %s", step.in, got, step.want)
		}
	}
}

func TestStreamCutOffStaysCutOff(t *testing.T) {
	for args, want := range map[string]string{
		`{"file_path":"/a","new_string":"half a fi`: `{"file_path":"/a","new_string":"half a fi`,
		`{"path":"/a","offset":[1,`:                 `{"path":"/a","offset":[1,`,
		`{"file_path":"/a",`:                        `{"file_path":"/a",`,
	} {
		s := NewStream(Parse(json.RawMessage(editTool)))
		got := s.Write(args)
		if got += s.Close(); got != want || json.Valid([]byte(got)) {
			t.Errorf("%s became %s, want %s", args, got, want)
		}
	}
}

func TestRecursiveSchema(t *testing.T) {
	loop := `{"type":"object","properties":{"a":{"$ref":"#/properties/a"},"next":{"$ref":"#"},"n":{"type":"integer"}}}`
	if got := string(Parse(json.RawMessage(loop)).Repair([]byte(`{"a":"1","next":{"next":{"n":"3"}}}`))); got != `{"a":"1","next":{"next":{"n":3}}}` {
		t.Errorf("got %s", got)
	}
}

func FuzzStream(f *testing.F) {
	for _, c := range cases {
		f.Add(c.schema, c.args, 3)
	}
	f.Fuzz(func(t *testing.T, schema, args string, size int) {
		s := Parse(json.RawMessage(schema))
		if s == nil || size < 1 || size > 64 || len(args) > 4096 {
			return
		}
		st, out := NewStream(s), ""
		for rest := args; rest != ""; {
			n := min(size, len(rest))
			out += st.Write(rest[:n])
			rest = rest[n:]
		}
		out += st.Close()
		if json.Valid([]byte(args)) && !json.Valid([]byte(out)) {
			t.Errorf("%s under %s in pieces of %d became %s", args, schema, size, out)
		}
		if again := s.Repair([]byte(args)); json.Valid([]byte(args)) && !json.Valid(again) {
			t.Errorf("%s under %s became %s", args, schema, again)
		}
	})
}
