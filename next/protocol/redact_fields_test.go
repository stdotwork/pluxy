package protocol

import (
	"reflect"
	"slices"
	"strings"
	"testing"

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
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: walkSecret})
	ev, paths := filledEvent[llm.Event](t, secretAt)
	got := r.Event(ev)

	exempt := map[string]string{}
	for _, e := range unredactedEventFields {
		exempt[e.path] = e.reason
		if !slices.Contains(paths, e.path) {
			t.Errorf("exempt field %s is not an llm.Event field any more: drop it from the list", e.path)
		}
	}

	var texts int
	walkText(reflect.ValueOf(got), "", func(path, text string) {
		texts++
		if _, ok := exempt[path]; ok {
			if text != secretAt(path) {
				t.Errorf("%s is exempt and must reach the client as it was, got %q", path, text)
			}
			return
		}
		if strings.Contains(text, walkSecret) {
			t.Errorf("%s still holds the secret: %q", path, text)
		}
	})
	if texts != len(paths) {
		t.Errorf("the redacted event has %d texts, the filled one %d: a field lost its text", texts, len(paths))
	}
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
