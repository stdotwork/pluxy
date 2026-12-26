package core

import (
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestAnUpdateIsSummedUpInPlainWords(t *testing.T) {
	added, changed, removed := management.ClientSettingAdded, management.ClientSettingChanged, management.ClientSettingRemoved
	setting := func(kind, from, to string, path ...string) settingChange {
		return settingChange{file: "~/tool.json", path: path, kind: kind, from: from, to: to}
	}
	byPerson := func(ch settingChange) settingChange { ch.edited = true; return ch }
	model := func(kind, id string, rest ...string) settingChange {
		return setting(kind, "", "x", append([]string{"provider", "pluxy", "models", id}, rest...)...)
	}
	for _, tc := range []struct {
		name    string
		changes []settingChange
		want    []management.ClientUpdateLine
	}{
		{"one line for settings that say the same", []settingChange{
			setting(changed, "200000", "1000000", "env", "CLAUDE_CODE_MAX_CONTEXT_TOKENS"),
			setting(changed, "200000", "1000000", "autoCompactWindow"),
		}, []management.ClientUpdateLine{{Text: "Conversation length before it is compacted: 200,000 tokens → 1,000,000 tokens"}}},
		{"different values under one label", []settingChange{
			setting(changed, "Opus", "Opus 5", "env", "ANTHROPIC_DEFAULT_OPUS_MODEL_NAME"),
			setting(added, "", "Haiku 5", "env", "ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME"),
		}, []management.ClientUpdateLine{{Text: "Names in the model list: changed"}}},
		{"what the person changed comes first", []settingChange{
			setting(changed, "gpt-5", "gpt-6", "model"),
			byPerson(setting(changed, "0", "1", "env", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY")),
		}, []management.ClientUpdateLine{{Text: "Get the model list from pluxy: off → on", Edited: true}, {Text: "Starting model: gpt-5 → gpt-6"}}},
		{"models by name, not setting by setting", []settingChange{
			model(added, "gpt-5.7", "name"), model(added, "gpt-5.7", "limit", "context"),
			model(removed, "gpt-4", "name"),
			model(added, "a", "provider", "npm"), model(changed, "b", "limit", "context"), model(changed, "c", "reasoning"),
			model(changed, "d", "reasoning"), model(changed, "e", "reasoning"),
		}, []management.ClientUpdateLine{{Text: "New models: gpt-5.7"}, {Text: "Models taken out: gpt-4"}, {Text: "Model details: a, b, c and 2 more"}}},
		{"a model the person changed is named once", []settingChange{
			byPerson(model(changed, "a", "reasoning")), model(changed, "a", "limit"), model(changed, "b", "limit"),
		}, []management.ClientUpdateLine{{Text: "Model details: a", Edited: true}, {Text: "Model details: b"}}},
		{"a value the add-on holds back", []settingChange{setting(changed, "", "", "env", "ANTHROPIC_AUTH_TOKEN")},
			[]management.ClientUpdateLine{{Text: "Key for pluxy: changed"}}},
		{"a setting without words of its own", []settingChange{setting(removed, "auto", "", "some", "thing")},
			[]management.ClientUpdateLine{{Text: "some.thing: removed, was auto"}}},
		{"a file that is not read setting by setting", []settingChange{setting(changed, "", "")},
			[]management.ClientUpdateLine{{Text: "~/tool.json: changed"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := updateSummary(tc.changes); !slices.Equal(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
