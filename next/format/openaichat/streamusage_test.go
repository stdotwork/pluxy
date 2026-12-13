package openaichat

import "testing"

func TestParseRequestReadsStreamUsage(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts string
		want bool
	}{
		{"absent", ``, false},
		{"asked", `,"stream_options":{"include_usage":true}`, true},
		{"refused", `,"stream_options":{"include_usage":false}`, false},
		{"without the member", `,"stream_options":{}`, false},
		{"null options", `,"stream_options":null`, false},
		{"other member", `,"stream_options":{"include_obfuscation":true}`, false},
		{"key in another case", `,"Stream_Options":{"Include_Usage":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := ParseRequest([]byte(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]` + tc.opts + `}`))
			if err != nil {
				t.Fatal(err)
			}
			if req.StreamUsage != tc.want {
				t.Errorf("StreamUsage = %v, want %v", req.StreamUsage, tc.want)
			}
		})
	}
}

func TestCompletionsRequestAsksNoStreamUsage(t *testing.T) {
	req, err := ParseCompletionsRequest([]byte(`{"model":"m","prompt":"hi","stream":true,"stream_options":{"include_usage":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if req.StreamUsage {
		t.Error("a legacy completions request asked for stream usage")
	}
}
