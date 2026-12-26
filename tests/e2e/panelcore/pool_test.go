package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestPanelcorePoolUsage(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 3, 14, 30, 0, 0, time.UTC)
	setup := &demoSetup{now: now, keys: []string{"key-a", "key-b", "key-c"}, pool: true}
	if err := writePoolUsage(dir, setup); err != nil {
		t.Fatalf("writePoolUsage: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(dir, "usage"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 8 {
		t.Fatalf("%d usage files, want 8", len(entries))
	}

	var (
		pricedSub     int
		pricedAPIKey  int
		noPrice       int
		packageEvents int
		twoTried      int
		cacheReads    int
		cacheWrites   int
		whyValues     = map[string]int{}
		failureCodes  = map[string]int{}
	)

	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, "usage", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.TrimSpace(string(raw))
		if text == "" {
			continue
		}
		for _, line := range strings.Split(text, "\n") {
			var row struct {
				usage.Event
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatalf("%s: %v", entry.Name(), err)
			}
			e := row.Event

			if e.Account != "" {
				wantKind := poolAccountKinds[e.Account]
				if e.AccountKind == "" || e.AccountKind != wantKind {
					t.Errorf("account %q has AccountKind %q, want %q", e.Account, e.AccountKind, wantKind)
				}
			}

			if e.Failed {
				failureCodes[e.ErrorCode]++
				if e.TTFTMS != nil {
					t.Errorf("failed event (%s) has TTFTMS %d, want nil", e.ErrorCode, *e.TTFTMS)
				}
				if e.Account != "" {
					if e.Provider == "" || e.AccountKind == "" || len(e.Tried) == 0 {
						t.Errorf("failed event on %q missing provider/kind/tried: %+v", e.Account, e)
					}
				}
				if e.ErrorCode == llm.CodeInvalidRequest {
					if e.Status != http.StatusBadRequest || e.Account != "" || e.Attempts != 0 || len(e.Tried) != 0 {
						t.Errorf("invalid_request event = %+v, want status 400 and no account tried", e)
					}
				}
				if e.ErrorCode == llm.CodeAuth {
					if e.Status != http.StatusUnauthorized || e.Account != "codex-old" {
						t.Errorf("auth failure = %+v, want status 401 on codex-old", e)
					}
				}
				continue
			}

			var lost int64
			if len(e.Tried) == 2 {
				lost = e.Tried[1].StartMS
			}
			if e.TTFTMS == nil {
				t.Errorf("successful event on %s/%s has nil TTFTMS", e.Provider, e.Model)
			} else if first, took := *e.TTFTMS-lost, e.LatencyMS-lost; first < 150 || first > took*40/100 {
				t.Errorf("TTFTMS %d outside [150, %d] for an attempt of %d ms", first, took*40/100, took)
			}

			if e.CostUSD != nil {
				switch e.AccountKind {
				case usage.KindSubscription:
					pricedSub++
				case "api_key":
					pricedAPIKey++
				}
			}
			if e.CostMissing == usage.MissingPrice {
				noPrice++
			}
			if e.Tokens.Cached != nil && *e.Tokens.Cached > 0 {
				cacheReads++
			}
			if e.Tokens.CacheWrite != nil && *e.Tokens.CacheWrite > 0 {
				cacheWrites++
			}
			if e.Tokens.Input != nil {
				var cached, written int64
				if e.Tokens.Cached != nil {
					cached = *e.Tokens.Cached
				}
				if e.Tokens.CacheWrite != nil {
					written = *e.Tokens.CacheWrite
				}
				if cached+written > *e.Tokens.Input {
					t.Errorf("cached (%d) + cache_write (%d) > input (%d)", cached, written, *e.Tokens.Input)
				}
			}
			if e.Package != "" {
				packageEvents++
				if e.Package != poolPackageID || e.Endpoint != packageEndpoint || e.KeyID != "" || e.Label != "" ||
					e.Provider != "demo/claude" || e.AccountKind != usage.KindSubscription {
					t.Errorf("unexpected package event: %+v", e)
				}
			}
			if len(e.Tried) == 2 && e.Attempts == 2 {
				twoTried++
			}
			if e.Why != "" {
				whyValues[e.Why]++
			}
		}
	}

	if pricedSub == 0 {
		t.Error("no priced subscription events")
	}
	if pricedAPIKey == 0 {
		t.Error("no priced api_key events")
	}
	if noPrice == 0 {
		t.Error("no unpriced (no_price) events")
	}
	if packageEvents == 0 {
		t.Error("no package events")
	}
	if twoTried == 0 {
		t.Error("no successful event with two Tried entries")
	}
	if cacheReads == 0 {
		t.Error("no events with cached input tokens")
	}
	if cacheWrites == 0 {
		t.Error("no events with cache write tokens")
	}
	for _, why := range []string{"session", "first", "backup"} {
		if whyValues[why] == 0 {
			t.Errorf("no event with Why %q", why)
		}
	}
	wantFailures := []string{
		llm.CodeRateLimit,
		llm.CodeUpstream,
		llm.CodeQuota,
		llm.CodeNotFound,
		llm.CodeAuth,
		llm.CodeAccountClosed,
		llm.CodeExtensionTimeout,
		llm.CodeCancelled,
		llm.CodeUnavailable,
		llm.CodeInvalidRequest,
	}
	for _, code := range wantFailures {
		if failureCodes[code] == 0 {
			t.Errorf("no failed event with error code %q", code)
		}
	}
}

func TestSeededRequestsOfTheLastHourAllWorkedAtAnyTimeOfDay(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 10, 0, 0, time.UTC)
	for now := day; now.Before(day.Add(24 * time.Hour)); now = now.Add(20 * time.Minute) {
		dir := t.TempDir()
		if err := writePoolUsage(dir, &demoSetup{now: now, keys: []string{"key-a", "key-b", "key-c"}, pool: true}); err != nil {
			t.Fatal(err)
		}
		for _, back := range []time.Duration{0, 24 * time.Hour} {
			b, err := os.ReadFile(filepath.Join(dir, "usage", now.Add(-back).Format("2006-01-02")+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			for line := range strings.Lines(string(b)) {
				var e usage.Event
				if err := json.Unmarshal([]byte(line), &e); err != nil {
					t.Fatal(err)
				}
				if e.Failed && now.Sub(e.Timestamp) < time.Hour {
					t.Errorf("seeded at %s, %s failed %s earlier, so Home may say a tool is failing", now.Format("15:04"), e.Model, now.Sub(e.Timestamp))
				}
			}
		}
	}
}
