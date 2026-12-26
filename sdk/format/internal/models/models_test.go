package models

import "testing"

func TestParseClaudeVersion(t *testing.T) {
	for _, c := range []struct {
		model        string
		major, minor int
		ok           bool
	}{
		{"claude-opus-4-7[1m]", 4, 7, true},
		{"claude-opus-4-7@20260416", 4, 7, true},
		{"claude-opus-4-6[1m]", 4, 6, true},
		{"claude-opus-4@20250514", 4, 0, true},
		{"claude-sonnet-4@20250514", 4, 0, true},
		{"claude-3-7-sonnet@20250219", 3, 7, true},
		{"claude-3-5-haiku@20241022", 3, 5, true},
		{"claude-sonnet-4-20250514", 4, 0, true},
		{"claude-sonnet-4-5-20250929", 4, 5, true},
		{"claude-opus-4-1-20250805", 4, 1, true},
		{"claude-haiku-4-5-20251001", 4, 5, true},
		{"claude-3-7-sonnet-20250219", 3, 7, true},
		{"claude-sonnet-5-5-20261001", 5, 5, true},
		{"claude-opus-4-7", 4, 7, true},
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", 4, 5, true},
		{"us.anthropic.claude-opus-4-7", 4, 7, true},
		{"global.anthropic.claude-fable-5-2", 5, 2, true},
		{"CLAUDE-OPUS-4-7", 4, 7, true},
		{"claude-mythos-5", 5, 0, true},
		{"claude-mythos-5-2", 5, 2, true},
		{"claude-5-fable", 5, 0, true},
		{"claude-opus-4-7x", 0, 0, false},
		{"claude-aria-6-1", 6, 1, true},
		{"claude-mythos-preview", 0, 0, false},
		{"claude-test", 0, 0, false},
		{"my-claude-model", 0, 0, false},
	} {
		major, minor, ok := ParseClaudeVersion(c.model)
		if major != c.major || minor != c.minor || ok != c.ok {
			t.Errorf("ParseClaudeVersion(%q) = %d, %d, %v; want %d, %d, %v", c.model, major, minor, ok, c.major, c.minor, c.ok)
		}
	}
}

func TestClaudeVersionAndCaps(t *testing.T) {
	if _, _, ok := ClaudeVersion("claude-3-5-haiku@20241022"); ok {
		t.Error("ClaudeVersion accepted 3.5, want >= 3.7")
	}
	if maj, min, ok := ClaudeVersion("claude-3-7-sonnet-20250219"); !ok || maj != 3 || min != 7 {
		t.Errorf("ClaudeVersion(3.7) = %d, %d, %v", maj, min, ok)
	}
	for _, c := range []struct {
		model string
		want  Caps
	}{
		{"claude-3-5-sonnet-20241022", Caps{Claude: true}},
		{"claude-sonnet-4-20250514", Caps{Claude: true}},
		{"claude-sonnet-4-5-20250929", Caps{Claude: true, CodeExecution: true, WebSearch: true, StructuredOutput: true}},
		{"claude-opus-4-6", Caps{Claude: true, CodeExecution: true, WebSearch: true, StructuredOutput: true, RefusesPrefill: true}},
		{"us.anthropic.claude-opus-4-8", Caps{Claude: true, CodeExecution: true, WebSearch: true, StructuredOutput: true, RefusesPrefill: true, MidSystem: true}},
		{"claude-mythos-5", Caps{Claude: true, CodeExecution: true, WebSearch: true, StructuredOutput: true, RefusesPrefill: true, MidSystem: true}},
		{"claude-sonnet-5-4", Caps{Claude: true, CodeExecution: true, WebSearch: true, StructuredOutput: true, RefusesPrefill: true}},
		{"claude-sonnet-5-5", Caps{Claude: true, CodeExecution: true, WebSearch: true, StructuredOutput: true, RefusesPrefill: true, MidSystem: true}},
		{"claude-mythos-preview", Caps{Claude: true, CodeExecution: true, WebSearch: true, StructuredOutput: true, RefusesPrefill: true}},
		{"claude-test", Caps{Claude: true, StructuredOutput: true, RefusesPrefill: true}},
		{"gpt-5.2", Caps{StructuredOutput: true}},
	} {
		if got := Claude(c.model); got != c.want {
			t.Errorf("Claude(%q) = %+v, want %+v", c.model, got, c.want)
		}
	}
}

func TestGeminiCaps(t *testing.T) {
	for _, c := range []struct {
		model string
		want  Caps
	}{
		{"models/gemini-2.5-pro", Caps{WebSearch: true, SearchWithCode: true, CodeExecution: true, CandidateCount: true}},
		{"gemini-2.0-flash", Caps{WebSearch: true, CodeExecution: true, CandidateCount: true}},
		{"gemini-2.0-flash-lite", Caps{CandidateCount: true}},
		{"gemini-3-flash-preview", Caps{WebSearch: true, SearchWithCode: true, CombinesStructuredOutput: true, CombinesFunctionTools: true, CodeExecution: true}},
		{"gemini-3.1-flash-image-preview", Caps{WebSearch: true, SearchWithCode: true, CombinesStructuredOutput: true, CombinesFunctionTools: true}},
		{"gemini-2.5-flash-image", Caps{SearchWithCode: true}},
		{"gemini-2.5-flash-tts", Caps{SearchWithCode: true}},
		{"gemini-2.5-pro-computer-use", Caps{WebSearch: true, SearchWithCode: true, CodeExecution: true}},
		{"gemini-4-neon", Caps{WebSearch: true, SearchWithCode: true, CombinesStructuredOutput: true, CombinesFunctionTools: true, CodeExecution: true}},
		{"gemini-helium", Caps{WebSearch: true, SearchWithCode: true, CombinesStructuredOutput: true, CombinesFunctionTools: true, CodeExecution: true}},
		{"gemini-5-radon", Caps{WebSearch: true, SearchWithCode: true, CombinesStructuredOutput: true, CombinesFunctionTools: true, CodeExecution: true}},
		{"gemini-transcribe-1", Caps{SearchWithCode: true, CombinesStructuredOutput: true, CombinesFunctionTools: true}},
		{"text-embedding-004", Caps{SearchWithCode: true}},
	} {
		if got := Gemini(c.model); got != c.want {
			t.Errorf("Gemini(%q) = %+v, want %+v", c.model, got, c.want)
		}
	}
}

func TestOpenAICapsAndStripDateSuffix(t *testing.T) {
	for _, c := range []struct {
		in   string
		base string
		ok   bool
	}{
		{"gpt-4o-2024-08-06", "gpt-4o", true},
		{"gpt-5.2-2026-01-15", "gpt-5.2", true},
		{"gpt-4o-2024-8-6", "", false},
		{"gpt-4o-2024-ab-06", "", false},
		{"2024-08-06", "", false},
		{"-2024-08-06", "", false},
	} {
		base, ok := stripDateSuffix(c.in)
		if base != c.base || ok != c.ok {
			t.Errorf("StripDateSuffix(%q) = %q, %v; want %q, %v", c.in, base, ok, c.base, c.ok)
		}
	}
	for _, c := range []struct {
		model string
		want  Caps
	}{
		{"gpt-4o-2024-08-06", Caps{CodeExecution: true, CandidateCount: true}},
		{"GPT-3.5-TURBO", Caps{CandidateCount: true}},
		{"gpt-5.2-2026-01-15", Caps{CodeExecution: true}},
		{"gpt-5-search-api", Caps{WebSearch: true}},
		{"gpt-4o-search-preview", Caps{WebSearch: true}},
		{"o1-mini", Caps{}},
		{"gpt-5.4-pro", Caps{}},
		{"gpt-6.2-sol", Caps{CodeExecution: true}},
		{"gpt-6.3-astra", Caps{CodeExecution: true}},
		{"gpt-7-2027-02-01", Caps{CodeExecution: true}},
		{"gpt-7-codex", Caps{}},
	} {
		if got := OpenAI(c.model); got != c.want {
			t.Errorf("OpenAI(%q) = %+v, want %+v", c.model, got, c.want)
		}
	}
}
