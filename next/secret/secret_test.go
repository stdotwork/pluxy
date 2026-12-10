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

	"github.com/stdotwork/pluxy/next/internal/secretshapes"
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

func filled(secrets []string) *config {
	s := func(i int) Value { return New(secrets[i%len(secrets)]) }
	return &config{Key: s(0), hidden: s(1), Keys: []Value{s(2)}, ByName: map[string]Value{"a": s(3)}}
}

func TestPrintingLoggingAndEncodingNeverShowTheSecret(t *testing.T) {
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 16, Rounds: 50, Secrets: 4, Piece: 6}, func(lc secretshapes.LeakCase) []string {
		c := filled(lc.Secrets)
		var out []string
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10v", "%T"} {
			for _, arg := range []any{c.Key, &c.Key, *c, c, c.Keys, c.ByName} {
				out = append(out, fmt.Sprintf(format, arg))
			}
		}
		var printed bytes.Buffer
		log.New(&printed, "", 0).Printf("config %+v", c)
		var logged bytes.Buffer
		for _, h := range []slog.Handler{slog.NewTextHandler(&logged, nil), slog.NewJSONHandler(&logged, nil)} {
			slog.New(h).Info("loaded", "key", c.Key, "keys", c.Keys, "group", slog.GroupValue(slog.Any("k", c.Key)))
		}
		if !strings.Contains(logged.String(), Mask) {
			t.Fatalf("slog output lacks the mask: %s", logged.String())
		}
		out = append(out, printed.String(), logged.String())
		for name, enc := range map[string]func(any) ([]byte, error){"json": json.Marshal, "yaml": yaml.Marshal} {
			for _, arg := range []any{c.Key, c, c.Keys, c.ByName} {
				b, err := enc(arg)
				if !errors.Is(err, ErrEncode) && (err == nil || !strings.Contains(err.Error(), ErrEncode.Error())) {
					t.Fatalf("%s of %T = %q, %v; want ErrEncode", name, arg, b, err)
				}
				if bytes.Contains(b, []byte(Mask)) {
					t.Fatalf("%s of %T wrote the mask: %q", name, arg, b)
				}
				out = append(out, string(b), err.Error())
			}
		}
		return out
	})
}

func TestPrintingShowsTheMask(t *testing.T) {
	v := New(key)
	if got := fmt.Sprint(v); got != Mask || Mask != protocol.Redacted {
		t.Errorf("Sprint = %q, want %q (protocol.Redacted is %q)", got, Mask, protocol.Redacted)
	}
	if got := fmt.Sprintf("%q", v); got != `"[redacted]"` {
		t.Errorf("%%q = %s", got)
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
