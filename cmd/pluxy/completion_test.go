package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func completions(line string) []string {
	var out []string
	for _, c := range completeLine(line, nil) {
		out = append(out, c.word)
	}
	return out
}

func TestCompletionAsksForTheKindTheLineWants(t *testing.T) {
	for line, want := range map[string]string{
		"pluxy use ":                          "account",
		"pluxy use wo":                        "account",
		"pluxy account show ":                 "account",
		"pluxy accounts show ":                "account",
		"pluxy off --until 5h ":               "account",
		"pluxy off --json ":                   "account",
		"pluxy off work ":                     "",
		"pluxy usage --account ":              "account",
		"pluxy usage --account=wo":            "account",
		"pluxy usage events --client-key ":    "key",
		"pluxy route ":                        "model",
		"pluxy why ":                          "request",
		"pluxy connect ":                      "tool",
		"pluxy connect codex ":                "",
		"pluxy tool connect codex --model g":  "model",
		"pluxy device show ":                  "device",
		"pluxy key show ":                     "key",
		"pluxy settings get ":                 "setting",
		"pluxy session pin abc ":              "account",
		"pluxy accounts --since ":             "",
		"pluxy --url http://127.0.0.1:1 use ": "",
	} {
		asked := ""
		completeLine(line, func(_ []string, kind string) []candidate { asked = kind; return nil })
		if asked != want {
			t.Errorf("%q asks for %q, want %q", line, asked, want)
		}
	}
}

func TestCompletionOffersOnlyAccountsThatCanChange(t *testing.T) {
	read := func([]string, string) []candidate {
		return []candidate{{"home", "Claude, off"}, {"work", "Claude"}}
	}
	for line, want := range map[string]string{"pluxy on ": "home", "pluxy off ": "work"} {
		if got := completeLine(line, read); len(got) != 1 || got[0].word != want {
			t.Errorf("%q offers %v, want %s", line, got, want)
		}
	}
	if got := completeLine("pluxy usage --account=w", read); len(got) != 1 || got[0].word != "--account=work" {
		t.Errorf("a joined flag offers %v", got)
	}
}

func TestCompletionOffersFiles(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sign-ins.json"), nil, 0o600)
	_ = os.Mkdir(filepath.Join(dir, "saved"), 0o700)
	got := completions("pluxy account import " + dir + "/s")
	if want := []string{dir + "/saved/", dir + "/sign-ins.json"}; !slices.Equal(got, want) {
		t.Errorf("files offered: %v, want %v", got, want)
	}
}
