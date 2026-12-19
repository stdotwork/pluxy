package main

import (
	"encoding/json"
	"testing"
)

func TestReadSettingsTrimsSpaceAroundTheBaseURL(t *testing.T) {
	for _, raw := range []string{"https://example.test/ ", " https://example.test/\n", "https://example.test"} {
		b, err := json.Marshal(map[string]string{"base_url": raw})
		if err != nil {
			t.Fatal(err)
		}
		s, err := readSettings(b)
		if err != nil {
			t.Fatal(err)
		}
		if s.BaseURL != "https://example.test" {
			t.Errorf("base_url %q reads as %q, want %q", raw, s.BaseURL, "https://example.test")
		}
	}
}
