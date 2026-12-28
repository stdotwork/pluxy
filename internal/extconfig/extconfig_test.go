package extconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/testenv"
)

const schemaText = `{
  "type": "object",
  "properties": {
    "greeting": {"type": "string", "title": "Greeting", "maxLength": 5, "default": "hi"},
    "interval": {"type": "integer", "minimum": 1, "maximum": 10, "default": 2},
    "ratio": {"type": "number", "minimum": 0, "maximum": 1},
    "unit": {"type": "string", "enum": ["a", "b"]},
    "on": {"type": "boolean", "default": false},
    "token": {"type": "string", "writeOnly": true},
    "name": {"type": "string"}
  },
  "required": ["name"]
}`

func mustParse(t *testing.T, text string) *Schema {
	t.Helper()
	s, err := Parse(json.RawMessage(text))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestParseKeepsFieldOrder(t *testing.T) {
	s := mustParse(t, schemaText)
	var names []string
	for _, f := range s.Fields {
		names = append(names, f.Name)
	}
	if want := []string{"greeting", "interval", "ratio", "unit", "on", "token", "name"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("fields %v, want %v", names, want)
	}
	if f, _ := s.Field("name"); !f.Required {
		t.Fatal("name is not required")
	}
	if !strings.Contains(string(s.Raw()), `"greeting"`) {
		t.Fatal("raw schema lost")
	}
}

func TestParseRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"not an object":       `[]`,
		"unknown top keyword": `{"type": "object", "properties": {"a": {"type": "string"}}, "$ref": "x"}`,
		"not type object":     `{"type": "array", "properties": {"a": {"type": "string"}}}`,
		"no fields":           `{"type": "object", "properties": {}}`,
		"nested object":       `{"type": "object", "properties": {"a": {"type": "object"}}}`,
		"pattern":             `{"type": "object", "properties": {"a": {"type": "string", "pattern": "x"}}}`,
		"bound on a string":   `{"type": "object", "properties": {"a": {"type": "string", "minimum": 1}}}`,
		"enum on a number":    `{"type": "object", "properties": {"a": {"type": "integer", "enum": ["1"]}}}`,
		"bad field name":      `{"type": "object", "properties": {"A-b": {"type": "string"}}}`,
		"duplicate field":     `{"type": "object", "properties": {"a": {"type": "string"}, "a": {"type": "boolean"}}}`,
		"required unknown":    `{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["b"]}`,
		"bad default":         `{"type": "object", "properties": {"a": {"type": "integer", "maximum": 3, "default": 4}}}`,
		"null default":        `{"type": "object", "properties": {"a": {"type": "string", "default": null}}}`,
		"default off enum":    `{"type": "object", "properties": {"a": {"type": "string", "enum": ["x"], "default": "y"}}}`,
		"min above max":       `{"type": "object", "properties": {"a": {"type": "number", "minimum": 3, "maximum": 1}}}`,
		"decimal bounds":      `{"type":"object","properties":{"a":{"type":"number","minimum":0.100000000000000001,"maximum":0.1}}}`,
		"overflowing bound":   `{"type":"object","properties":{"a":{"type":"number","minimum":1e400}}}`,
		"excessive exponent":  `{"type":"object","properties":{"a":{"type":"number","maximum":1e-9999999999999999999999}}}`,
		"duplicate enum":      `{"type": "object", "properties": {"a": {"type": "string", "enum": ["x", "x"]}}}`,
	} {
		if _, err := Parse(json.RawMessage(text)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func values(t *testing.T, text string) Values {
	t.Helper()
	var v Values
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMergeChecksEveryField(t *testing.T) {
	s := mustParse(t, schemaText)
	for change, want := range map[string]string{
		`{"name": "n", "greeting": "toolong"}`: "greeting must be at most 5 characters",
		`{"name": "n", "interval": 11}`:        "interval must be at most 10",
		`{"name": "n", "interval": 1.5}`:       "interval must be a whole number from -(2^53) to 2^53",
		`{"name": "n", "interval": "3"}`:       "interval must be a number",
		`{"name": "n", "ratio": -0.5}`:         "ratio must be at least 0",
		`{"name": "n", "unit": "c"}`:           "unit must be one of a, b",
		`{"name": "n", "on": "yes"}`:           "on must be true or false",
		`{"name": "n", "other": 1}`:            "other is not a setting of this extension",
		`{"greeting": "x"}`:                    "name must have a value",
	} {
		_, err := s.Merge(Stored{}, values(t, change))
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", change, err, want)
		}
	}
}

func TestMergeNullClearsAndViewHidesSecrets(t *testing.T) {
	s := mustParse(t, schemaText)
	v, err := s.Merge(Stored{Values: Values{"stale": json.RawMessage(`1`)}}, values(t, `{"name": "n", "interval": 7, "token": "secret-value"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Values["stale"]; ok {
		t.Fatal("a field the schema no longer has was kept")
	}
	view := s.View(v)
	b, _ := json.Marshal(view)
	if strings.Contains(string(b), "secret-value") {
		t.Fatalf("view shows the secret: %s", b)
	}
	if want := `{"values":{"greeting":"hi","interval":7,"name":"n","on":false},"set":["token"]}`; string(b) != want {
		t.Fatalf("view %s, want %s", b, want)
	}
	v, err = s.Merge(v, values(t, `{"interval": null, "token": null}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(s.View(v))
	if want := `{"values":{"greeting":"hi","interval":2,"name":"n","on":false},"set":[]}`; string(b) != want {
		t.Fatalf("after clearing: %s, want %s", b, want)
	}
}

func TestMergeChecksKeptValuesAgainstANewSchema(t *testing.T) {
	s := mustParse(t, schemaText)
	if _, err := s.Merge(Stored{Values: Values{"name": json.RawMessage(`"n"`), "interval": json.RawMessage(`50`)}}, values(t, `{"on": true}`)); err == nil || err.Error() != "interval must be at most 10" {
		t.Fatalf("kept out-of-range value: %v", err)
	}
}

func TestStoreSavesPrivatelyAndRefusesWithoutSaving(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(filepath.Join(dir, "config"))
	s := mustParse(t, schemaText)
	if v, err := st.Load("pub/ext"); err != nil || len(v.Values) != 0 {
		t.Fatalf("empty store: %v %v", v, err)
	}
	if _, err := st.Change("pub/ext", s, values(t, `{"name": "n", "token": "token-text"}`)); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "config", "pub", "ext.json")
	if private, err := testenv.PrivateFile(p); err != nil || !private {
		t.Fatalf("settings file private: %v, %v", private, err)
	}
	_, err := st.Change("pub/ext", s, values(t, `{"interval": 99}`))
	var invalid *Invalid
	if !errors.As(err, &invalid) {
		t.Fatalf("refused change: %v", err)
	}
	got, err := st.Load("pub/ext")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Stored{Values: Values{"name": json.RawMessage(`"n"`), "token": json.RawMessage(`"token-text"`)}, WriteOnly: []string{"token"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("after a refused change: %s", got)
	}
	for _, id := range []string{"../x", "pub/../../x", "pub", "/abs", "pub/a/b", "Pub/ext", "pub/Ext", "pub/ext_x", "pub/.x", "pub/ext x", "pub/ext\\x"} {
		if _, err := st.Load(id); err == nil {
			t.Errorf("Load(%q) accepted", id)
		}
	}
}

func TestASecretIsNeverShownAfterTheSchemaDeclassifiesIt(t *testing.T) {
	secret := mustParse(t, `{"type": "object", "properties": {"phrase": {"type": "string", "writeOnly": true}, "on": {"type": "boolean"}}}`)
	plain := mustParse(t, `{"type": "object", "properties": {"phrase": {"type": "string", "default": "d"}, "on": {"type": "boolean"}}}`)
	st := NewStore(t.TempDir())
	if _, err := st.Change("pub/ext", secret, values(t, `{"phrase": "review-canary"}`)); err != nil {
		t.Fatal(err)
	}
	stored, err := st.Load("pub/ext")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(plain.View(stored)); strings.Contains(string(b), "review-canary") {
		t.Fatalf("the new schema shows the old secret: %s", b)
	}
	next, err := st.Change("pub/ext", plain, values(t, `{"on": true}`))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(next); strings.Contains(string(b), "review-canary") {
		t.Fatalf("the old secret is kept after a change under the new schema: %s", b)
	}
}

func fieldNames(s *Schema, writeOnly bool) []string {
	var names []string
	for _, f := range s.Fields {
		if f.WriteOnly == writeOnly {
			names = append(names, f.Name)
		}
	}
	return names
}

func TestParseTreatsSecretNamedStringsAsWriteOnly(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {
		"api_key": {"type": "string"},
		"client_secret": {"type": "string", "title": "Secret"},
		"password": {"type": "string", "writeOnly": false},
		"access_token": {"type": "string", "maxLength": 80},
		"session": {"type": "string", "default": "d"},
		"token": {"type": "string", "writeOnly": true},
		"max_tokens": {"type": "string"},
		"key_id": {"type": "string"},
		"secret_name": {"type": "string"},
		"token_url": {"type": "string"},
		"greeting": {"type": "string"},
		"key_mode": {"type": "string", "enum": ["a", "b"]},
		"secret_count": {"type": "integer"},
		"token_limit": {"type": "number"},
		"secret": {"type": "number"},
		"key": {"type": "boolean"}
	}}`)
	if got, want := fieldNames(s, true), []string{"api_key", "client_secret", "password", "access_token", "session", "token"}; !reflect.DeepEqual(got, want) {
		t.Errorf("write-only fields %v, want %v", got, want)
	}
	if got, want := fieldNames(s, false), []string{"max_tokens", "key_id", "secret_name", "token_url", "greeting", "key_mode", "secret_count", "token_limit", "secret", "key"}; !reflect.DeepEqual(got, want) {
		t.Errorf("visible fields %v, want %v", got, want)
	}
}

func TestParseKeepsAnEnumNamedLikeASecretVisible(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {"token": {"type": "string", "enum": ["a", "b"]}, "key": {"type": "string", "enum": ["x"], "writeOnly": true}}}`)
	if f, _ := s.Field("token"); f.WriteOnly {
		t.Error("an enum named token is write-only")
	}
	if f, _ := s.Field("key"); !f.WriteOnly {
		t.Error("an enum the manifest marks writeOnly is not write-only")
	}
}

func rawProperties(t *testing.T, raw json.RawMessage) ([]string, map[string][]string, map[string]json.RawMessage) {
	t.Helper()
	top, topValues, err := orderedObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"type", "properties", "required"}; !reflect.DeepEqual(top, want) {
		t.Fatalf("top-level keywords %v, want %v", top, want)
	}
	names, props, err := orderedObject(topValues[1])
	if err != nil {
		t.Fatal(err)
	}
	keywords := map[string][]string{}
	values := map[string]json.RawMessage{}
	for i, name := range names {
		keys, vals, err := orderedObject(props[i])
		if err != nil {
			t.Fatal(err)
		}
		keywords[name] = keys
		for j, k := range keys {
			if k == "writeOnly" {
				values[name] = vals[j]
			}
		}
	}
	return names, keywords, values
}

func TestParseRewritesTheRawSchemaForPromotedFields(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {
		"zeta": {"type": "string", "title": "Zeta"},
		"api_key": {"type": "string", "title": "Key", "default": "d", "maxLength": 50},
		"password": {"type": "string", "writeOnly": false, "title": "Password"},
		"client_secret": {"type": "string", "writeOnly": true, "title": "Secret"},
		"max_tokens": {"type": "string"},
		"alpha": {"type": "integer", "minimum": 1}
	}, "required": ["zeta"]}`)
	names, keywords, writeOnly := rawProperties(t, s.Raw())
	if want := []string{"zeta", "api_key", "password", "client_secret", "max_tokens", "alpha"}; !reflect.DeepEqual(names, want) {
		t.Errorf("properties %v, want %v", names, want)
	}
	for name, want := range map[string][]string{
		"zeta":          {"type", "title"},
		"api_key":       {"type", "title", "default", "maxLength", "writeOnly"},
		"password":      {"type", "writeOnly", "title"},
		"client_secret": {"type", "writeOnly", "title"},
		"max_tokens":    {"type"},
		"alpha":         {"type", "minimum"},
	} {
		if !reflect.DeepEqual(keywords[name], want) {
			t.Errorf("%s keywords %v, want %v", name, keywords[name], want)
		}
	}
	for _, name := range []string{"api_key", "password", "client_secret"} {
		if string(writeOnly[name]) != "true" {
			t.Errorf("%s writeOnly in the raw schema is %s, want true", name, writeOnly[name])
		}
	}
	if _, ok := writeOnly["max_tokens"]; ok {
		t.Error("max_tokens got a writeOnly in the raw schema")
	}
	again := mustParse(t, string(s.Raw()))
	if !reflect.DeepEqual(again.Fields, s.Fields) || string(again.Raw()) != string(s.Raw()) {
		t.Errorf("the raw schema does not parse back to the same schema:\n%s\n%s", s.Raw(), again.Raw())
	}
}

func TestParseLeavesTheRawSchemaAloneWhenNothingIsPromoted(t *testing.T) {
	for _, text := range []string{
		schemaText,
		`{ "type" : "object", "properties" : { "token" : { "type" : "string", "writeOnly" : true }, "max_tokens": {"type": "string"} } }`,
	} {
		if got := string(mustParse(t, text).Raw()); got != text {
			t.Errorf("raw schema changed:\n%s\n%s", got, text)
		}
	}
}

func TestSecretNamedSettingsAreHiddenAndGoToTheProgram(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {"api_key": {"type": "string"}, "max_tokens": {"type": "string", "default": "100"}}}`)
	v, err := s.Merge(Stored{}, values(t, `{"api_key": "sk-secret-value", "max_tokens": "200"}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(s.View(v))
	if strings.Contains(string(b), "sk-secret-value") {
		t.Fatalf("view shows the secret: %s", b)
	}
	if want := `{"values":{"max_tokens":"200"},"set":["api_key"]}`; string(b) != want {
		t.Fatalf("view %s, want %s", b, want)
	}
	if !reflect.DeepEqual(v.WriteOnly, []string{"api_key"}) {
		t.Fatalf("write-only record %v, want api_key", v.WriteOnly)
	}
	program := s.Program(v)
	if secrets := s.Secrets(program); !reflect.DeepEqual(secrets, []string{"sk-secret-value"}) {
		t.Fatalf("secrets %q, want the key", secrets)
	}
	if b, _ := json.Marshal(program); string(b) != `{"api_key":"sk-secret-value","max_tokens":"200"}` {
		t.Fatalf("program settings %s", b)
	}
}

func TestWriteOnlyMinimumIsWhatCoreScrubs(t *testing.T) {
	if minWriteOnly != configdoc.MinTextSecret {
		t.Fatalf("a write-only value must be at least %d bytes, but core scrubs from %d", minWriteOnly, configdoc.MinTextSecret)
	}
}

func TestMergeRefusesAWriteOnlyValueUnder8Bytes(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {"api_key": {"type": "string"}, "token": {"type": "string", "writeOnly": true}, "note": {"type": "string"}}}`)
	for change, want := range map[string]string{
		`{"api_key": "1234567"}`:       "api_key must be at least 8 bytes",
		`{"token": "short"}`:           "token must be at least 8 bytes",
		`{"api_key": ""}`:              "api_key must be at least 8 bytes",
		`{"token": "ééé"}`:             "token must be at least 8 bytes",
		`{"api_key": 12345678}`:        "api_key must be text",
		`{"note": "ok", "token": "x"}`: "token must be at least 8 bytes",
	} {
		_, err := s.Merge(Stored{}, values(t, change))
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", change, err, want)
		}
	}
	for _, change := range []string{`{"api_key": "12345678"}`, `{"token": "éééé"}`, `{"note": "x"}`, `{"note": ""}`, `{"api_key": null, "token": null}`} {
		if _, err := s.Merge(Stored{}, values(t, change)); err != nil {
			t.Errorf("%s refused: %v", change, err)
		}
	}
}

func TestStoreRefusesAShortWriteOnlyValueAsInvalid(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {"api_key": {"type": "string"}}}`)
	st := NewStore(t.TempDir())
	var invalid *Invalid
	if _, err := st.Change("pub/ext", s, values(t, `{"api_key": "short"}`)); !errors.As(err, &invalid) {
		t.Fatalf("short key: %v", err)
	}
	if got, err := st.Load("pub/ext"); err != nil || len(got.Values) != 0 {
		t.Fatalf("after the refusal: %v %v", got, err)
	}
}

func TestAShortValueStoredEarlierStaysUsable(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {"api_key": {"type": "string"}, "token": {"type": "string", "writeOnly": true}, "note": {"type": "string"}}}`)
	old := Stored{Values: Values{"api_key": json.RawMessage(`"abc"`), "token": json.RawMessage(`"def"`)}, WriteOnly: []string{"token"}}
	next, err := s.Merge(old, values(t, `{"note": "changed"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Stored{
		Values:    Values{"api_key": json.RawMessage(`"abc"`), "token": json.RawMessage(`"def"`), "note": json.RawMessage(`"changed"`)},
		WriteOnly: []string{"api_key", "token"},
	}
	if !reflect.DeepEqual(next, want) {
		t.Fatalf("after a change to another field: %+v, want %+v", next, want)
	}
	view := s.View(next)
	if !reflect.DeepEqual(view.Set, []string{"api_key", "token"}) || len(view.Values) != 1 {
		t.Fatalf("view %+v", view)
	}
	if secrets := s.Secrets(s.Program(next)); !reflect.DeepEqual(secrets, []string{"abc", "def"}) {
		t.Fatalf("secrets %q", secrets)
	}
	if next, err = s.Merge(next, values(t, `{"api_key": null}`)); err != nil || !reflect.DeepEqual(next.WriteOnly, []string{"token"}) {
		t.Fatalf("clearing the old key: %+v %v", next, err)
	}
}

func TestAValueStoredBeforeItsFieldWasPromotedIsKeptNotShown(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {"api_key": {"type": "string"}, "note": {"type": "string"}}}`)
	old := Stored{Values: Values{"api_key": json.RawMessage(`"stored-before-key"`)}}
	view, _ := json.Marshal(s.View(old))
	if want := `{"values":{},"set":["api_key"]}`; string(view) != want {
		t.Fatalf("view of the old stored value %s, want %s", view, want)
	}
	next, err := s.Merge(old, values(t, `{"note": "n"}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(next.Values["api_key"]) != `"stored-before-key"` || !reflect.DeepEqual(next.WriteOnly, []string{"api_key"}) {
		t.Fatalf("after the next change: %+v", next)
	}
}

func TestStoreSaysTheRealSizeLimitOfAFileItRefuses(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pub"), 0o700); err != nil {
		t.Fatal(err)
	}
	big := `{"values": {"name": "` + strings.Repeat("x", maxFile) + `"}}`
	if err := os.WriteFile(filepath.Join(dir, "pub", "ext.json"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewStore(dir).Load("pub/ext")
	if want := fmt.Sprintf("larger than %d MiB", maxFile>>20); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Load of a file over the limit = %v, want it to say %q", err, want)
	}
}

func TestStoreHoldsTheLargestAllowedSettings(t *testing.T) {
	props := map[string]any{}
	for i := range MaxFields {
		props[fmt.Sprintf("f%02d", i)] = map[string]any{"type": "string"}
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "properties": props})
	s := mustParse(t, string(b))
	st := NewStore(t.TempDir())
	big, _ := json.Marshal(strings.Repeat("\u0001", MaxString))
	for name := range props {
		if _, err := st.Change("pub/ext", s, Values{name: big}); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	if v, err := st.Load("pub/ext"); err != nil || len(v.Values) != MaxFields {
		t.Fatalf("load: %d values, %v", len(v.Values), err)
	}
}

func TestWriteOnlyOnlyOnText(t *testing.T) {
	for _, typ := range []string{"integer", "number", "boolean"} {
		if _, err := Parse(json.RawMessage(`{"type": "object", "properties": {"a": {"type": "` + typ + `", "writeOnly": true}}}`)); err == nil {
			t.Errorf("writeOnly %s accepted", typ)
		}
	}
}

func TestNumbersAreCheckedWithoutRounding(t *testing.T) {
	s := mustParse(t, `{"type": "object", "properties": {"i": {"type": "integer", "maximum": 1}, "n": {"type": "number", "maximum": 1}}}`)
	for _, change := range []string{`{"i": 1.0000000000000001}`, `{"n": 1.0000000000000001}`, `{"i": 1e400}`, `{"i": 9007199254740993}`} {
		if _, err := s.Merge(Stored{}, values(t, change)); err == nil {
			t.Errorf("%s accepted", change)
		}
	}
	for _, change := range []string{`{"i": 1}`, `{"i": 1.0}`, `{"i": -3}`, `{"n": 0.5}`, `{"n": 1e0}`} {
		if _, err := s.Merge(Stored{}, values(t, change)); err != nil {
			t.Errorf("%s refused: %v", change, err)
		}
	}
}

func TestDecimalBoundsAreInclusive(t *testing.T) {
	s := mustParse(t, `{"type":"object","properties":{"n":{"type":"number","minimum":0.1,"maximum":0.3}}}`)
	for _, change := range []string{`{"n":0.1}`, `{"n":0.3}`} {
		if _, err := s.Merge(Stored{}, values(t, change)); err != nil {
			t.Errorf("%s refused: %v", change, err)
		}
	}
	for _, change := range []string{`{"n":0.099999999999999999}`, `{"n":0.300000000000000001}`} {
		if _, err := s.Merge(Stored{}, values(t, change)); err == nil {
			t.Errorf("%s accepted", change)
		}
	}
	precise := mustParse(t, `{"type":"object","properties":{"n":{"type":"number","maximum":0.300000000000000001}}}`)
	if _, err := precise.Merge(Stored{}, values(t, `{"n":0.31}`)); err == nil || !strings.Contains(err.Error(), "0.300000000000000001") {
		t.Errorf("error %v, want the declared maximum", err)
	}
	mustParse(t, `{"type":"object","properties":{"n":{"type":"number","minimum":0.1,"default":0.1}}}`)
}

func TestLongDecimalBoundsKeepTheSettingsLimits(t *testing.T) {
	minimum := "0.1" + strings.Repeat("0", 98)
	maximum := "3" + strings.Repeat("0", 4096) + "e-4097"
	s := mustParse(t, fmt.Sprintf(`{"type":"object","properties":{"n":{"type":"number","minimum":%s,"maximum":%s,"default":0.2}}}`, minimum, maximum))
	for _, n := range []string{"0.1", "0.3"} {
		if _, err := s.Merge(Stored{}, Values{"n": json.RawMessage(n)}); err != nil {
			t.Errorf("%s refused: %v", n, err)
		}
	}
	for _, n := range []string{minimum, "0.099999999999999999", "0.300000000000000001"} {
		if _, err := s.Merge(Stored{}, Values{"n": json.RawMessage(n)}); err == nil {
			t.Errorf("%s accepted", n)
		}
	}
	mustParse(t, fmt.Sprintf(`{"type":"object","properties":{"n":{"type":"number","minimum":-3.1%sE+1,"maximum":-0.1,"default":-31}}}`, strings.Repeat("0", 100)))
}

func TestProgramGetsSecretsAndDefaults(t *testing.T) {
	s := mustParse(t, schemaText)
	v, err := s.Merge(Stored{}, values(t, `{"name": "n", "interval": 7, "token": "secret-value"}`))
	if err != nil {
		t.Fatal(err)
	}
	v.Values["stale"] = json.RawMessage(`1`)
	got := s.Program(v)
	b, _ := json.Marshal(got)
	if want := `{"greeting":"hi","interval":7,"name":"n","on":false,"token":"secret-value"}`; string(b) != want {
		t.Fatalf("program settings %s, want %s", b, want)
	}
	if secrets := s.Secrets(got); !reflect.DeepEqual(secrets, []string{"secret-value"}) {
		t.Fatalf("secrets %q, want the token", secrets)
	}
	plain := mustParse(t, `{"type": "object", "properties": {"token": {"type": "string", "enum": ["d"], "default": "d"}}}`)
	if b, _ := json.Marshal(plain.Program(v)); string(b) != `{"token":"d"}` {
		t.Fatalf("a secret the schema no longer marks writeOnly reached the program: %s", b)
	}
}

func TestStoreRemoveDeletesOnlyThatPackagesSettings(t *testing.T) {
	st := NewStore(t.TempDir())
	s := mustParse(t, schemaText)
	for _, id := range []string{"pub/ext", "pub/other"} {
		if _, err := st.Change(id, s, values(t, `{"name": "n"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if removed, err := st.Remove("pub/ext"); err != nil || !removed {
		t.Fatalf("Remove of settings that are there = %v, %v", removed, err)
	}
	if v, err := st.Load("pub/ext"); err != nil || len(v.Values) != 0 {
		t.Errorf("after Remove: %v, %v", v.Values, err)
	}
	if v, err := st.Load("pub/other"); err != nil || len(v.Values) != 1 {
		t.Errorf("another package's settings after Remove: %v, %v", v.Values, err)
	}
	if removed, err := st.Remove("pub/ext"); err != nil || removed {
		t.Errorf("Remove of settings that are not there = %v, %v", removed, err)
	}
	if removed, err := st.Remove("nobody/ext"); err != nil || removed {
		t.Errorf("Remove for a publisher with no folder = %v, %v", removed, err)
	}
	if _, err := st.Remove("../x"); err == nil {
		t.Error("Remove accepted ../x")
	}
}
