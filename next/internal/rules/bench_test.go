package rules

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/contrib"
)

func secretGuard(tb testing.TB) *Set {
	tb.Helper()
	raw, err := os.ReadFile("../../extensions/secret-guard/pluxy-extension.json")
	if err != nil {
		tb.Fatal(err)
	}
	var m struct {
		Contributes struct {
			Rules         []Decl `json:"rules"`
			RulesBudgetMS *int   `json:"rules_budget_ms"`
		} `json:"contributes"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		tb.Fatal(err)
	}
	s, err := Compile("pluxy/secret-guard", "Secret guard", m.Contributes.Rules, m.Contributes.RulesBudgetMS)
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

func messagesBody(tb testing.TB, text string) []byte {
	tb.Helper()
	b, err := json.Marshal(map[string]any{
		"model":      "claude-test",
		"max_tokens": 64,
		"messages":   []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}},
	})
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

func codeText(tb testing.TB, size int) string {
	tb.Helper()
	var b strings.Builder
	for _, pattern := range []string{"../../../docs/*.md", "../server/*.go", "../route/*.go"} {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				tb.Fatal(err)
			}
			b.Write(raw)
			if b.Len() >= size {
				return b.String()[:size]
			}
		}
	}
	tb.Fatalf("the docs and code found give %d bytes, want %d", b.Len(), size)
	return ""
}

func benchBody(b *testing.B, s *Set, body []byte) {
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		if e := s.Body(context.Background(), &contrib.Body{Entry: contrib.EntryGenerate, Bytes: body}); e != nil {
			b.Fatal(e)
		}
	}
}

func BenchmarkSecretGuardBody(b *testing.B) {
	s := secretGuard(b)
	b.Run("code-100KB", func(b *testing.B) { benchBody(b, s, messagesBody(b, codeText(b, 100<<10))) })
	b.Run("prose-100KB", func(b *testing.B) {
		benchBody(b, s, messagesBody(b, strings.Repeat("the quick brown fox jumps over the lazy dog ", 100<<10/44)))
	})
	b.Run("keys-100KB", func(b *testing.B) {
		benchBody(b, s, messagesBody(b, strings.Repeat("use sk-"+strings.Repeat("Ab3", 10)+" then ", 100<<10/44)))
	})
	b.Run("near-miss-1MiB", func(b *testing.B) {
		benchBody(b, s, messagesBody(b, strings.Repeat("sk-abcdefghij ", 1<<20/14)))
	})
}

func BenchmarkOneKeyRuleBody(b *testing.B) {
	s := mustSet(b, request("sk", `\bsk-[A-Za-z0-9_-]{20,250}`, "[key removed]"))
	b.Run("code-100KB", func(b *testing.B) { benchBody(b, s, messagesBody(b, codeText(b, 100<<10))) })
}

func BenchmarkSecretGuardFilter(b *testing.B) {
	s := secretGuard(b)
	for b.Loop() {
		if err := s.Filter(); err != nil {
			b.Fatal(err)
		}
	}
}
