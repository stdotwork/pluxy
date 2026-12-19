package configdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var docSeeds = []string{
	"",
	"  \n",
	"{}",
	"\xef\xbb\xbf{\"listen\":\"127.0.0.1:8317\"}",
	"{\"a\":1,\"a\":{\"b\":[1,2.50,true,null,\"x\"]}}",
	"{\n  \"routing\": {\"strategy\": \"round-robin\", \"request_retry\": 3},\n  \"client_keys\": [\"k1\", \"k2\"]\n}\n",
	"{\"a\":1} {\"b\":2}",
	"[1,2]",
	"null",
	"{\"a\":",
	"listen: 127.0.0.1:8317\n# comment\naccess:\n  api-keys: [k1, k2]\n",
	"base: &b {x: 1}\nuse:\n  <<: *b\n  y: 2\nlist: [*b]\n",
	"a: 1\na: 2\n",
	"- 1\n- 2\n",
	"\xef\xbb\xbfa: b\n",
	"a: !!binary aGk=\nb: 2001-01-01\nc: .nan\nd: 0x1f\ne: \"quoted\"\n",
	"a: |\n  text\n  more\nb: >-\n  folded\n",
	"{a: 1, b: [x, y]}",
	"? [a, b]\n: c\n",
	"a: &x [*x]\n",
}

func jsonObjectText(b []byte) bool {
	t := bytes.TrimLeft(b, " \t\r\n")
	return json.Valid(b) && len(t) > 0 && t[0] == '{'
}

func decodeJSONObject(t *testing.T, b []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("%q does not decode as a JSON object: %v", b, err)
	}
	return m
}

func FuzzParse(f *testing.F) {
	for _, s := range docSeeds {
		f.Add([]byte(s), true)
		f.Add([]byte(s), false)
	}
	f.Fuzz(func(t *testing.T, data []byte, isYAML bool) {
		d, err := Parse(data, isYAML)
		body := bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
		if !isYAML && (err == nil) != jsonObjectText(body) {
			t.Fatalf("json: %q: Parse error %v, but it is an object in JSON text: %t", data, err, jsonObjectText(body))
		}
		if err != nil {
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("%q: error %v does not wrap ErrInvalid", data, err)
			}
			return
		}
		if root := d.Get(); root == nil || root.Kind != yaml.MappingNode {
			t.Fatalf("%q: root is not a mapping: %+v", data, root)
		}
		out, err := d.Bytes()
		if err != nil || !bytes.Equal(out, body) {
			t.Fatalf("%q: unedited Bytes() = %q, %v; want the source back", data, out, err)
		}
	})
}

func modelSet(root map[string]any, path []string, val string) bool {
	m := root
	for _, k := range path[:len(path)-1] {
		switch next := m[k].(type) {
		case nil:
			child := map[string]any{}
			m[k] = child
			m = child
		case map[string]any:
			m = next
		default:
			return false
		}
	}
	m[path[len(path)-1]] = val
	return true
}

func modelDelete(root map[string]any, path []string) {
	m := root
	for _, k := range path[:len(path)-1] {
		next, ok := m[k].(map[string]any)
		if !ok {
			return
		}
		m = next
	}
	delete(m, path[len(path)-1])
}

func holdsAnchor(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if n.Anchor != "" {
		return true
	}
	for _, c := range n.Content {
		if holdsAnchor(c) {
			return true
		}
	}
	return false
}

func startsWithLineBreak(texts ...string) bool {
	return slices.ContainsFunc(texts, func(s string) bool { return strings.HasPrefix(s, "\n") })
}

func knownEditClass(d *Doc, path []string, val string, del bool) bool {
	if !d.YAML {
		return false
	}
	return holdsAnchor(d.Get(path...)) || startsWithLineBreak(path...) || (!del && startsWithLineBreak(val))
}

var knownEditFailures = []struct {
	doc    string
	path   []string
	del    bool
	val    string
	why    string
	broken func(out []byte, path []string, val string) bool
}{
	{"base: &b {x: 1}\nuse:\n  <<: *b\n", []string{"base"}, false, "9", "Set drops the anchor of the node it replaces, so *b no longer resolves and the written file does not parse", unparseable},
	{"base: &b {x: 1}\nuse:\n  <<: *b\n", []string{"base"}, true, "", "Delete drops an anchored node and leaves *b without its anchor", unparseable},
	{"a: 1\n", []string{"a"}, false, "\nx", "a value that starts with a line break is written as a block scalar that reads back without it", valueChanged},
	{"a: 1\n", []string{"\nk"}, false, "9", "a key that starts with a line break is written as a block scalar that reads back as another key", keyLost},
}

func unparseable(out []byte, _ []string, _ string) bool {
	_, err := Parse(out, true)
	return err != nil
}

func valueChanged(out []byte, path []string, val string) bool {
	d, err := Parse(out, true)
	if err != nil {
		return true
	}
	n := d.Get(path...)
	return n == nil || n.Value != val
}

func keyLost(out []byte, path []string, _ string) bool {
	d, err := Parse(out, true)
	return err == nil && d.Get(path...) == nil
}

func TestKnownEditFailures(t *testing.T) {
	for _, k := range knownEditFailures {
		d, err := Parse([]byte(k.doc), true)
		if err != nil {
			t.Fatalf("%q: %v", k.doc, err)
		}
		if k.del {
			d.Delete(k.path...)
		} else if err := d.Set(String(k.val), k.path...); err != nil {
			t.Fatalf("%q: Set: %v", k.doc, err)
		}
		out, err := d.Bytes()
		if err != nil {
			t.Fatalf("%q: Bytes: %v", k.doc, err)
		}
		if !k.broken(out, k.path, k.val) {
			t.Errorf("%q edited at %q (delete=%t, value %q) came out right: %q; the bug is fixed, so drop it from knownEditFailures (%s) and from knownEditClass", k.doc, k.path, k.del, k.val, out, k.why)
		}
	}
}

func FuzzEdit(f *testing.F) {
	for _, s := range docSeeds {
		for _, op := range []uint8{0, 1, 2, 3} {
			f.Add([]byte(s), true, op, "a", "b", "v")
			f.Add([]byte(s), false, op, "a", "b", "v")
		}
	}
	f.Add([]byte(docSeeds[5]), false, uint8(1), "routing", "strategy", "fill-first")
	f.Add([]byte(docSeeds[10]), true, uint8(1), "access", "api-keys", "true")
	f.Add([]byte(docSeeds[11]), true, uint8(1), "use", "y", "x: y")
	f.Add([]byte(docSeeds[11]), true, uint8(1), "base", "x", "9")
	f.Fuzz(func(t *testing.T, data []byte, isYAML bool, op uint8, k1, k2, val string) {
		if !utf8.ValidString(k1) || !utf8.ValidString(k2) || !utf8.ValidString(val) {
			return
		}
		d, err := Parse(data, isYAML)
		if err != nil {
			return
		}
		path := []string{k1}
		if op&1 != 0 {
			path = append(path, k2)
		}
		del := op&2 != 0
		if knownEditClass(d, path, val, del) {
			return
		}
		var model map[string]any
		if !isYAML {
			model = decodeJSONObject(t, bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
		}
		setOK := true
		if del {
			d.Delete(path...)
			if model != nil {
				modelDelete(model, path)
			}
		} else {
			setOK = d.Set(String(val), path...) == nil
			if model != nil && setOK != modelSet(model, path, val) {
				t.Fatalf("%q: Set(%q, %q) ok=%t, model disagrees", data, path, val, setOK)
			}
		}
		out, err := d.Bytes()
		if err != nil {
			t.Fatalf("%q: Bytes after edit: %v", data, err)
		}
		again, err := Parse(out, isYAML)
		if err != nil {
			t.Fatalf("%q: edited output %q does not parse: %v", data, out, err)
		}
		if reencoded, err := again.Bytes(); err != nil || !bytes.Equal(reencoded, bytes.TrimPrefix(out, []byte("\xef\xbb\xbf"))) {
			t.Fatalf("%q: edited output %q does not hold still: %q, %v", data, out, reencoded, err)
		}
		if model != nil {
			if got := decodeJSONObject(t, out); !reflect.DeepEqual(got, model) {
				t.Fatalf("%q: after %v %q set=%t:\n got %v\nwant %v\n(output %q)", data, path, val, !del, got, model, out)
			}
		}
		if !del && setOK {
			if n := again.Get(path...); n == nil || n.Kind != yaml.ScalarNode || n.Value != val {
				t.Fatalf("%q: after Set(%q, %q) the output %q reads %+v", data, path, val, out, n)
			}
		}
		if del && again.Get(path...) != nil {
			t.Fatalf("%q: after Delete(%q) the output %q still has the key", data, path, out)
		}
	})
}

var hostChars = regexp.MustCompile(`^[A-Za-z0-9.:%_-]*$`)

func FuzzCheckListen(f *testing.F) {
	for _, s := range []string{"127.0.0.1:8317", ":8317", "[::1]:80", " 0.0.0.0:0 ", "host:65535", "host:65536", "a:b:1", "", "[::1]", "x:-1", "x:+1", "x:0x10", "[]:5", "[fe80::1%eth0]:9"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		host, port, err := CheckListen(s)
		if err != nil {
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("%q: error %v does not wrap ErrInvalid", s, err)
			}
			return
		}
		if !hostChars.MatchString(host) {
			return
		}
		h2, p2, err := CheckListen(net.JoinHostPort(host, strconv.Itoa(int(port))))
		if err != nil || h2 != host || p2 != port {
			t.Fatalf("%q: (%q, %d) joined and checked again gives (%q, %d, %v)", s, host, port, h2, p2, err)
		}
	})
}
