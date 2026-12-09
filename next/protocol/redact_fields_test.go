package protocol

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/secretshapes"
	"github.com/stdotwork/pluxy/next/llm"
)

const walkSecret = "sk-walk-secret-4f8e2b9d1c7a"

var unredactedEventFields = []struct {
	path   string
	reason string
}{
	{"Type", "a closed protocol enum that llm.Sequence validates"},
	{"Delta", "generated content, the reply itself"},
	{"Item.Kind", "a closed enum that llm.Sequence validates"},
	{"Item.Name", "a tool name, generated content the reply itself (the redactor's doc says so)"},
}

func secretAt(path string) string { return path + "=" + walkSecret + "!" }

func TestRedactorEventRemovesTheSecretFromEveryField(t *testing.T) {
	exempt := map[string]string{}
	_, paths := filledEvent[llm.Event](t, secretAt)
	for _, e := range unredactedEventFields {
		exempt[e.path] = e.reason
		if !slices.Contains(paths, e.path) {
			t.Errorf("exempt field %s is not an llm.Event field any more: drop it from the list", e.path)
		}
	}
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 1, Secrets: 3}, func(c secretshapes.LeakCase) []string {
		r := NewRedactor(credentialHolding(t, c))
		ev, paths := filledEvent[llm.Event](t, func(string) string { return c.Text })
		var outs []string
		var texts int
		walkText(reflect.ValueOf(r.Event(ev)), "", func(path, text string) {
			texts++
			if _, ok := exempt[path]; ok {
				if text != c.Text {
					t.Errorf("%s is exempt and must reach the client as it was, got %q", path, text)
				}
				return
			}
			if !strings.Contains(text, Redacted) {
				t.Errorf("%s has no redaction mark: %q", path, text)
			}
			outs = append(outs, text)
		})
		if texts != len(paths) {
			t.Fatalf("the redacted event has %d texts, the filled one %d: a field lost its text", texts, len(paths))
		}
		return outs
	})
}

func credentialHolding(t *testing.T, c secretshapes.LeakCase) *Credential {
	t.Helper()
	cr := &Credential{Kind: CredentialOAuth, ExpiresAt: 1767225600}
	data := map[string]any{}
	for i, s := range c.Secrets {
		switch field := c.Rand.IntN(5); {
		case field == 0 && cr.APIKey == "":
			cr.APIKey = s
		case field == 1 && cr.AccessToken == "":
			cr.AccessToken = s
		case field == 2 && cr.RefreshToken == "":
			cr.RefreshToken = s
		case field == 3:
			data[fmt.Sprintf("id_token_%d", i)] = s
		default:
			data[fmt.Sprintf("nested_%d", i)] = map[string]any{"keys": []any{s}}
		}
	}
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	cr.Data = b
	return cr
}

func TestRedactorEventLeavesItsInputUnchanged(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: walkSecret})
	ev, _ := filledEvent[llm.Event](t, secretAt)
	r.Event(ev)
	fresh, _ := filledEvent[llm.Event](t, secretAt)
	if !reflect.DeepEqual(ev, fresh) {
		t.Errorf("Event changed the event it was given:\n got %+v\nwant %+v", ev, fresh)
	}
}
