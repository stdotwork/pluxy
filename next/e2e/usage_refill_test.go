package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestRestartedCoreListsTheUsageOfItsWholeHistoryWindow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	usageDir := filepath.Join(dir, "usage")
	if err := os.MkdirAll(usageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, r := range []struct {
		model string
		age   time.Duration
	}{
		{"older-than-the-window", 100 * time.Hour},
		{"three-days-ago", 60 * time.Hour},
		{"yesterday", 30 * time.Hour},
		{"today", time.Minute},
	} {
		at := now.Add(-r.age)
		line, err := json.Marshal(map[string]any{"v": 1, "seq": i + 1, "timestamp": at, "endpoint": "/v1/chat/completions", "model": r.model})
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(usageDir, at.Format("2006-01-02")+".jsonl")
		f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	cfg, err := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"usage":          map[string]any{"max_age_ms": int64(72 * time.Hour / time.Millisecond)},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := runCoreFile(t, path)

	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	r := runCLI(t, env, "usage", "events", "--json")
	var page usagePage
	if err := json.Unmarshal([]byte(r.stdout), &page); r.code != 0 || err != nil {
		t.Fatalf("usage events --json: %v: %s", err, r)
	}
	var got []string
	for _, e := range page.Events {
		got = append(got, e.Model)
	}
	if want := []string{"three-days-ago", "yesterday", "today"}; !slices.Equal(got, want) {
		t.Errorf("a core started with a 72 hour history window lists %v, want %v", got, want)
	}
}
