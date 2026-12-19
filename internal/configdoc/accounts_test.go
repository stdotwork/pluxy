package configdoc

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const accountsJSON = `{
  "listen": "127.0.0.1:8318",
  "client_keys": ["kept-inline", "two"],
  "extensions": {
    "pluxy/claude": {
      "model_alias": [{"name": "a", "alias": "b"}],
      "accounts": [
        {
          "id": "claude-api-key-1",
          "credential": {"kind": "api_key", "api_key": "sk-fake"},
          "models": ["claude-x", {"name": "claude-y", "alias": "y"}],
          "priority": 2,
          "settings": {"base_url": "https://api.anthropic.com"}
        },
        {"id": "inline", "prefix": "in", "priority": 1}
      ]
    },
    "pluxy/codex": {"accounts": [
      {
        "id": "codex-1",
        "proxy_url": "socks5://127.0.0.1:1080"
      }
    ]}
  }
}
`

func setAccount(t *testing.T, src, id string, fields map[string]string) string {
	t.Helper()
	d, err := Parse([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	raw := map[string]json.RawMessage{}
	for k, v := range fields {
		if v == "" {
			raw[k] = nil
		} else {
			raw[k] = json.RawMessage(v)
		}
	}
	if err := d.SetAccount(id, raw); err != nil {
		t.Fatal(err)
	}
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSetAccountKeepsTheRestOfTheFile(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		fields   map[string]string
		want     string
	}{
		{"replace", "claude-api-key-1", map[string]string{"priority": "5"},
			strings.Replace(accountsJSON, `"priority": 2,`, `"priority": 5,`, 1)},
		{"replace a list with a multi-line one", "claude-api-key-1", map[string]string{"models": `["only"]`},
			strings.Replace(accountsJSON, `"models": ["claude-x", {"name": "claude-y", "alias": "y"}],`,
				"\"models\": [\n            \"only\"\n          ],", 1)},
		{"add at the end of the entry", "claude-api-key-1", map[string]string{"excluded_models": `["*-mini"]`, "prefix": `"cl"`},
			strings.Replace(accountsJSON, `"settings": {"base_url": "https://api.anthropic.com"}
        },`, `"settings": {"base_url": "https://api.anthropic.com"},
          "excluded_models": [
            "*-mini"
          ],
          "prefix": "cl"
        },`, 1)},
		{"remove from the middle", "claude-api-key-1", map[string]string{"priority": ""},
			strings.Replace(accountsJSON, "\n          \"priority\": 2,", "", 1)},
		{"remove the last member", "claude-api-key-1", map[string]string{"settings": ""},
			strings.Replace(accountsJSON, ",\n          \"settings\": {\"base_url\": \"https://api.anthropic.com\"}", "", 1)},
		{"remove the last two and add one", "claude-api-key-1", map[string]string{"settings": "", "priority": "", "weight": "3"},
			strings.Replace(accountsJSON, `,
          "priority": 2,
          "settings": {"base_url": "https://api.anthropic.com"}`, `,
          "weight": 3`, 1)},
		{"an entry on one line", "inline", map[string]string{"prefix": `"out"`, "models": `["m1", "m2"]`},
			strings.Replace(accountsJSON, `{"id": "inline", "prefix": "in", "priority": 1}`,
				`{"id": "inline", "prefix": "out", "priority": 1, "models": ["m1","m2"]}`, 1)},
		{"remove from an entry on one line", "inline", map[string]string{"priority": ""},
			strings.Replace(accountsJSON, `{"id": "inline", "prefix": "in", "priority": 1}`, `{"id": "inline", "prefix": "in"}`, 1)},
		{"another package", "codex-1", map[string]string{"proxy_url": `"http://proxy.example:3128"`, "headers": `{"X-Team": "a"}`},
			strings.Replace(accountsJSON, `"proxy_url": "socks5://127.0.0.1:1080"`, `"proxy_url": "http://proxy.example:3128",
        "headers": {
          "X-Team": "a"
        }`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := setAccount(t, accountsJSON, tc.id, tc.fields); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestSetAccountFallsBackToTheWholeDocument(t *testing.T) {
	d, err := Parse([]byte(accountsJSON), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Set(String("0.0.0.0:9"), "listen"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAccount("inline", map[string]json.RawMessage{"prefix": json.RawMessage(`"x"`)}); err != nil {
		t.Fatal(err)
	}
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Listen     string `json:"listen"`
		Extensions map[string]struct {
			Accounts []map[string]any `json:"accounts"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if v.Listen != "0.0.0.0:9" || v.Extensions["pluxy/claude"].Accounts[1]["prefix"] != "x" {
		t.Errorf("both edits should be in the document:\n%s", b)
	}
}

func TestSetAccountRefuses(t *testing.T) {
	d, err := Parse([]byte(accountsJSON), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetAccount("missing", map[string]json.RawMessage{"prefix": json.RawMessage(`"x"`)}); !errors.Is(err, ErrNoAccount) {
		t.Errorf("an unknown account: %v", err)
	}
	if err := d.SetAccount("inline", map[string]json.RawMessage{"id": json.RawMessage(`"x"`)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an id change: %v", err)
	}
	twice, err := Parse([]byte(`{"extension": {"manifest": "m.json", "accounts": [{"id": "a"}]}, "extensions": {"p/x": {"accounts": [{"id": "a"}]}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := twice.SetAccount("a", map[string]json.RawMessage{"prefix": json.RawMessage(`"x"`)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a duplicate ID: %v", err)
	}
	y, err := Parse([]byte("extensions:\n  pluxy/x:\n    accounts:\n      - id: a\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := y.SetAccount("a", map[string]json.RawMessage{"prefix": json.RawMessage(`"x"`)}); !errors.Is(err, ErrYAMLConflict) {
		t.Errorf("a config.yaml: %v", err)
	}
}

func TestSetAccountLegacySection(t *testing.T) {
	src := "{\n\t\"extension\": {\n\t\t\"manifest\": \"m.json\",\n\t\t\"accounts\": [\n\t\t\t{\n\t\t\t\t\"id\": \"a\"\n\t\t\t}\n\t\t]\n\t}\n}\n"
	want := "{\n\t\"extension\": {\n\t\t\"manifest\": \"m.json\",\n\t\t\"accounts\": [\n\t\t\t{\n\t\t\t\t\"id\": \"a\",\n\t\t\t\t\"excluded_models\": [\n\t\t\t\t\t\"x\"\n\t\t\t\t]\n\t\t\t}\n\t\t]\n\t}\n}\n"
	if got := setAccount(t, src, "a", map[string]string{"excluded_models": `["x"]`}); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}
