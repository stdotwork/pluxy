package geminigenerate

import (
	"slices"
	"testing"
)

func TestUsedResources(t *testing.T) {
	for _, c := range []struct {
		body string
		want []string
	}{
		{`{"contents":[{"parts":[{"text":"hi"}]}]}`, nil},
		{`{"cachedContent":"cachedContents/c1","contents":[{"parts":[{"text":"hi"}]}]}`, []string{"cachedContents/c1"}},
		{`{"contents":[{"parts":[{"fileData":{"mimeType":"text/plain","fileUri":"https://generativelanguage.googleapis.com/v1beta/files/abc"}},` +
			`{"fileData":{"fileUri":"files/def"}},{"fileData":{"fileUri":"https://www.youtube.com/watch?v=files/x"}},{"fileData":{"fileUri":"gs://b/files/y"}}]}]}`,
			[]string{"files/abc", "files/def"}},
		{`{"cached_content":"cachedContents/c2","system_instruction":{"parts":[{"file_data":{"file_uri":"https://generativelanguage.googleapis.com/v1/files/s1"}}]}}`,
			[]string{"cachedContents/c2", "files/s1"}},
		{`{"generateContentRequest":{"model":"models/m","cachedContent":"cachedContents/c3","contents":[{"parts":[{"fileData":{"fileUri":"files/g1"}}]}]}}`,
			[]string{"cachedContents/c3", "files/g1"}},
		{`{"cachedContent":"projects/p/locations/l/cachedContents/v1","contents":[{"parts":[{"fileData":{"fileUri":"files/a/b"}}]}]}`, nil},
		{`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"files/a"}},` +
			`{"functionResponse":{"name":"lookup","response":{"fileData":{"fileUri":"files/ignored"}},` +
			`"parts":[{"fileData":{"fileUri":"files/a"}},{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/b"}}]}}]}]}`,
			[]string{"files/a", "files/b"}},
		{`{"generateContentRequest":{"contents":[{"parts":[{"function_response":{"name":"lookup","response":{},"parts":[{"file_data":{"file_uri":"files/c"}}]}}]}]}}`,
			[]string{"files/c"}},
		{`{"systemInstruction":{"parts":[{"functionResponse":{"name":"lookup","parts":[{"fileData":{"fileUri":"files/s2"}}]}}]}}`, []string{"files/s2"}},
		{`{"contents":"files"}`, nil},
	} {
		if got := UsedResources([]byte(c.body)); !slices.Equal(got, c.want) {
			t.Errorf("UsedResources(%s) = %q, want %q", c.body, got, c.want)
		}
	}
}
