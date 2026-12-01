package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func TestSearchMatchesEveryWordInAnyField(t *testing.T) {
	codex := management.RegistryPackage{ID: "pluxy/codex", Title: "Codex", Summary: "ChatGPT plans through the Codex API.", Kind: "provider", Kinds: []string{"provider"}}
	themes := management.RegistryPackage{ID: "acme/themes", Title: "Acme themes", Summary: "A dark theme called Dusk.", Kind: "theme"}
	both := management.RegistryPackage{ID: "acme/kit", Title: "Kit", Summary: "A provider with a theme.", Kinds: []string{"provider", "theme"}}
	for _, c := range []struct {
		words []string
		kind  string
		want  string
	}{
		{[]string{"codex"}, "", "pluxy/codex"},
		{[]string{"CHATGPT"}, "", "pluxy/codex"},
		{[]string{"pluxy"}, "", "pluxy/codex"},
		{[]string{"acme"}, "", "acme/themes acme/kit"},
		{[]string{"acme", "dusk"}, "", "acme/themes"},
		{[]string{"dusk", "codex"}, "", ""},
		{[]string{"theme"}, "", "acme/themes acme/kit"},
		{[]string{"acme"}, "provider", "acme/kit"},
		{[]string{"acme"}, "theme", "acme/themes acme/kit"},
		{[]string{"a"}, "hook", ""},
	} {
		var got []string
		for _, p := range []management.RegistryPackage{codex, themes, both} {
			if searchMatches(p, c.words, c.kind) {
				got = append(got, p.ID)
			}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("search %v kind %q = %v, want %q", c.words, c.kind, got, c.want)
		}
	}
}

func TestSearchKeepsUnreadableRegistriesSoTheyAreReported(t *testing.T) {
	r := management.RegistriesReply{Registries: []management.Registry{
		{Packages: []management.RegistryPackage{{ID: "acme/themes"}, {ID: "acme/other"}}},
		{Error: "unreachable"},
		{Packages: []management.RegistryPackage{{ID: "pluxy/codex"}}},
	}}
	got := searchRegistries(r, []string{"themes"}, "")
	if len(got.Registries) != 2 || len(got.Registries[0].Packages) != 1 || got.Registries[0].Packages[0].ID != "acme/themes" || got.Registries[1].Error != "unreachable" {
		t.Errorf("searchRegistries = %+v", got)
	}
}
