package secret

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"gopkg.in/yaml.v3"
)

const key = "sk-fake-secret-value-1234"

type config struct {
	Key    Value `json:"key" yaml:"key"`
	hidden Value
	Keys   []Value          `json:"keys" yaml:"keys"`
	ByName map[string]Value `json:"by_name" yaml:"by_name"`
}

func filled() *config {
	return &config{Key: New(key), hidden: New(key), Keys: []Value{New(key)}, ByName: map[string]Value{"a": New(key)}}
}

func TestPrintingNeverShowsTheSecret(t *testing.T) {
	c := filled()
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10v", "%T"} {
		for _, arg := range []any{c.Key, &c.Key, *c, c, c.Keys, c.ByName} {
			if out := fmt.Sprintf(format, arg); strings.Contains(out, key) || strings.Contains(out, "sk-fake") {
				t.Errorf("Sprintf(%q, %T) = %q shows the secret", format, arg, out)
			}
		}
	}
	if got := fmt.Sprint(c.Key); got != Mask || Mask != protocol.Redacted {
		t.Errorf("Sprint = %q, want %q (protocol.Redacted is %q)", got, Mask, protocol.Redacted)
	}
	if got := fmt.Sprintf("%q", c.Key); got != `"[redacted]"` {
		t.Errorf("%%q = %s", got)
	}
	var buf bytes.Buffer
	log.New(&buf, "", 0).Printf("config %+v", c)
	if strings.Contains(buf.String(), key) {
		t.Errorf("log shows the secret: %s", buf.String())
	}
}

func TestLoggingNeverShowsTheSecret(t *testing.T) {
	c := filled()
	var buf bytes.Buffer
	for _, h := range []slog.Handler{slog.NewTextHandler(&buf, nil), slog.NewJSONHandler(&buf, nil)} {
		slog.New(h).Info("loaded", "key", c.Key, "keys", c.Keys, "group", slog.GroupValue(slog.Any("k", c.Key)))
	}
	if strings.Contains(buf.String(), key) {
		t.Errorf("slog shows the secret: %s", buf.String())
	}
	if !strings.Contains(buf.String(), Mask) {
		t.Errorf("slog output lacks the mask: %s", buf.String())
	}
}

func TestEncodingFailsInsteadOfWritingTheSecretOrTheMask(t *testing.T) {
	c := filled()
	for name, enc := range map[string]func(any) ([]byte, error){"json": json.Marshal, "yaml": yaml.Marshal} {
		for _, arg := range []any{c.Key, c, c.Keys, c.ByName} {
			out, err := enc(arg)
			if !errors.Is(err, ErrEncode) && (err == nil || !strings.Contains(err.Error(), ErrEncode.Error())) {
				t.Errorf("%s of %T = %q, %v; want ErrEncode", name, arg, out, err)
			}
			if bytes.Contains(out, []byte(key)) || bytes.Contains(out, []byte(Mask)) {
				t.Errorf("%s of %T wrote %q", name, arg, out)
			}
		}
	}
}

func TestDecodingReadsTheSecret(t *testing.T) {
	var j config
	if err := json.Unmarshal([]byte(`{"key":"`+key+`","keys":["`+key+`"],"by_name":{"a":"`+key+`"}}`), &j); err != nil {
		t.Fatal(err)
	}
	var y config
	if err := yaml.Unmarshal([]byte("key: "+key+"\nkeys: ["+key+"]\nby_name: {a: "+key+"}\n"), &y); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]config{"json": j, "yaml": y} {
		if c.Key.Expose() != key || len(c.Keys) != 1 || c.Keys[0].Expose() != key || c.ByName["a"].Expose() != key {
			t.Errorf("%s decoded %q %d %q", name, c.Key.Expose(), len(c.Keys), c.ByName["a"].Expose())
		}
	}
	var n config
	if err := json.Unmarshal([]byte(`{"key":null}`), &n); err != nil || !n.Key.IsZero() {
		t.Errorf("null decoded to %v, %v", n.Key.IsZero(), err)
	}
	if err := json.Unmarshal([]byte(`{"key":42}`), &n); err == nil {
		t.Error("a number decoded as a secret")
	}
}

func TestValueSemantics(t *testing.T) {
	var zero Value
	if !zero.IsZero() || zero.Expose() != "" || !New("").IsZero() || New(key).IsZero() {
		t.Error("IsZero or Expose wrong for the zero value")
	}
	if !New(key).Equal(New(key)) || New(key).Equal(New(key+"x")) || !zero.Equal(New("")) || zero.Equal(New(key)) {
		t.Error("Equal compares wrongly")
	}
	if reflect.TypeFor[Value]().Comparable() {
		t.Error("Value is comparable with ==, which would compare pointers, not secrets")
	}
}
