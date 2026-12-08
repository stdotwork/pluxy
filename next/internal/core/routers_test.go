package core

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/routers"
)

func routersOf(t *testing.T, id string, models ...string) packageRouters {
	t.Helper()
	var d routers.Decls
	for _, m := range models {
		d.Models = append(d.Models, routers.ModelDecl{ID: m, Title: m, Summary: "Picks a model."})
	}
	p, err := routers.New(id, id, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	return packageRouters{pkg: p}
}

func TestModelClashSaysWhoAlsoAddsTheNameAndWhoGetsIt(t *testing.T) {
	pkgs := []packageRouters{routersOf(t, "acme/a", "auto", "fast"), routersOf(t, "acme/b", "auto"), routersOf(t, "zed/c", "auto", "solo")}
	for id, want := range map[string]string{
		"acme/a": "acme/a adds the model auto, which acme/b and zed/c also add: requests for auto go to acme/a.",
		"zed/c":  "zed/c adds the model auto, which acme/a and acme/b also add: requests for auto go to acme/a.",
	} {
		if got := modelClash(id, pkgs); got != want {
			t.Errorf("modelClash(%s) = %q, want %q", id, got, want)
		}
	}
	if got, want := modelClash("acme/b", pkgs[:2]), "acme/b adds the model auto, which acme/a also adds: requests for auto go to acme/a."; got != want {
		t.Errorf("modelClash(acme/b) = %q, want %q", got, want)
	}
	if got := modelClash("acme/a", pkgs[:1]); got != "" {
		t.Errorf("a package alone: %q, want no notice", got)
	}
	if got := modelClash("acme/missing", pkgs); got != "" {
		t.Errorf("a package with no routers: %q, want no notice", got)
	}
	if got := modelClash("zed/c", pkgs); strings.Contains(got, "solo") {
		t.Errorf("a name only one package adds is named: %q", got)
	}
}
