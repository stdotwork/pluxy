package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeModelValid(t *testing.T) {
	for _, c := range []struct {
		name string
		n    *NativeModel
		want bool
	}{
		{"none", nil, false},
		{"an Anthropic entry", &NativeModel{Format: NativeModelsAnthropic, Entry: json.RawMessage(`{"id":"claude-x"}`)}, true},
		{"a Codex entry", &NativeModel{Format: NativeModelsCodex, Entry: json.RawMessage(`{"slug":"gpt-x"}`)}, true},
		{"a Codex entry past the Anthropic limit", &NativeModel{Format: NativeModelsCodex, Entry: entryOfSize(MaxNativeModel + 1)}, true},
		{"a Codex entry at the size limit", &NativeModel{Format: NativeModelsCodex, Entry: entryOfSize(MaxNativeModelCodex)}, true},
		{"a Codex entry over the size limit", &NativeModel{Format: NativeModelsCodex, Entry: entryOfSize(MaxNativeModelCodex + 1)}, false},
		{"an unknown format", &NativeModel{Format: "openai.models", Entry: json.RawMessage(`{"id":"gpt-x"}`)}, false},
		{"no format", &NativeModel{Entry: json.RawMessage(`{"id":"claude-x"}`)}, false},
		{"an array", &NativeModel{Format: NativeModelsAnthropic, Entry: json.RawMessage(`["claude-x"]`)}, false},
		{"null", &NativeModel{Format: NativeModelsAnthropic, Entry: json.RawMessage(`null`)}, false},
		{"not JSON", &NativeModel{Format: NativeModelsAnthropic, Entry: json.RawMessage(`{"id":`)}, false},
		{"at the size limit", &NativeModel{Format: NativeModelsAnthropic, Entry: entryOfSize(MaxNativeModel)}, true},
		{"over the size limit", &NativeModel{Format: NativeModelsAnthropic, Entry: entryOfSize(MaxNativeModel + 1)}, false},
	} {
		if got := c.n.Valid(); got != c.want {
			t.Errorf("%s: Valid() = %v, want %v", c.name, got, c.want)
		}
	}
}

func entryOfSize(size int) json.RawMessage {
	const shell = `{"pad":""}`
	return json.RawMessage(`{"pad":"` + strings.Repeat("x", size-len(shell)) + `"}`)
}
