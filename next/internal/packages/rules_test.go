package packages

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const slowRuleMatch = `aaa[a]{0,120}[a]{0,120}b`

func maskDecl(id string) map[string]any {
	return map[string]any{"id": id, "phase": "request", "match": "sk-planted-[0-9]{10}", "replace": "[removed]", "on_error": "pass"}
}

func rulesManifest(rules ...any) string {
	m := map[string]any{"manifest_version": 2, "id": "test/ext", "version": "1.0.0", "title": "Rules", "summary": "Some rules.",
		"contributes": map[string]any{"rules": rules}}
	b, _ := json.Marshal(m)
	return string(b)
}

func rulesFolder(t *testing.T, rules ...any) string {
	return writeFolder(t, map[string]string{"pluxy-extension.json": rulesManifest(rules...)})
}

func fetchFolder(t *testing.T, dir string) (*Staged, string, error) {
	t.Helper()
	in, root := installer(t, "")
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceFolder, Path: dir}})
	return s, root, err
}

func TestFolderInstallsARulesOnlyPackage(t *testing.T) {
	dir := rulesFolder(t, maskDecl("mask-key"))
	s, root, err := fetchFolder(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "test/ext" || p.Version != "1.0.0" || p.Fingerprint == "" || len(p.SHA256) != 64 {
		t.Fatalf("record = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(p.Dir(root), "pluxy-extension.json")); err != nil {
		t.Fatal(err)
	}
}

func TestFolderRefusesARuleTheInstallFilterRejects(t *testing.T) {
	dir := rulesFolder(t, maskDecl("fine"), map[string]any{"id": "slowpoke", "phase": "request", "match": slowRuleMatch, "replace": "[x]", "on_error": "pass"})
	s, root, err := fetchFolder(t, dir)
	if err == nil {
		s.Discard()
		t.Fatal("a rule the install filter rejects was installed")
	}
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "slowpoke") || !strings.Contains(err.Error(), "too slow") {
		t.Fatalf("error = %v, want a refusal naming slowpoke as too slow", err)
	}
	nothingInstalled(t, root)
}

func TestFolderRefusesARuleThatDoesNotCompile(t *testing.T) {
	dir := rulesFolder(t, maskDecl("fine"), map[string]any{"id": "open", "phase": "request", "match": "sk-[a-z]+", "replace": "[x]", "on_error": "pass"})
	s, root, err := fetchFolder(t, dir)
	if err == nil {
		s.Discard()
		t.Fatal("a rule that does not compile was installed")
	}
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "contributes.rules[1] (open)") {
		t.Fatalf("error = %v, want a refusal naming contributes.rules[1] (open)", err)
	}
	nothingInstalled(t, root)
}

func rulesRegistry(t *testing.T, arc []byte, kinds ...string) string {
	return themeRegistry(t, arc, Package{Kinds: kinds})
}

func TestFetchRulesOnlyPackageFromARegistry(t *testing.T) {
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: rulesManifest(maskDecl("mask-key"))}})
	in, root := installer(t, rulesRegistry(t, arc, KindRules))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "1.0.0" || p.Fingerprint == "" || p.SHA256 != digest(arc) {
		t.Fatalf("record = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(root, "test", "ext", "1.0.0", "pluxy-extension.json")); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRulesAndThemesTogetherFromARegistry(t *testing.T) {
	m := map[string]any{"manifest_version": 2, "id": "test/ext", "version": "1.0.0", "title": "Both", "summary": "Both.",
		"contributes": map[string]any{"themes": []string{"themes/*.json"}, "rules": []any{maskDecl("mask-key")}}}
	b, _ := json.Marshal(m)
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: string(b)}, {name: "themes/a.json", body: `{}`}})
	in, _ := installer(t, rulesRegistry(t, arc, KindTheme, KindRules))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Discard()
}

func TestFetchRefusesRulesListedWithAProviderKind(t *testing.T) {
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: rulesManifest(maskDecl("mask-key"))}})
	in, _ := installer(t, rulesRegistry(t, arc, KindProvider, KindRules))
	_, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "adds provider, which needs a program") {
		t.Fatalf("error = %v", err)
	}
}

func TestFetchRefusesARegistryRulesPackageWhoseRuleFailsTheInstallFilter(t *testing.T) {
	slow := map[string]any{"id": "slowpoke", "phase": "reply", "match": slowRuleMatch, "replace": "[x]", "on_error": "pass"}
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: rulesManifest(slow)}})
	in, root := installer(t, rulesRegistry(t, arc, KindRules))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err == nil {
		s.Discard()
		t.Fatal("installed")
	}
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "slowpoke") {
		t.Fatalf("error = %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, stagingDir)); len(entries) != 0 {
		t.Fatalf("staging left %v", entries)
	}
	if _, err := os.Stat(filepath.Join(root, "test")); !os.IsNotExist(err) {
		t.Fatalf("installed files: %v", err)
	}
}
