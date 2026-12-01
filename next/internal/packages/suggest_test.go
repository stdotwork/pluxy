package packages

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readOnePackage(t *testing.T, fields string) (Package, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.json")
	body := `{"registry_version":1,"packages":{"acme/one":{"title":"One",` + fields + `,"releases":[]},"acme/two":{"title":"Two","releases":[]}}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ix, err := ReadIndex(context.Background(), nil, Registry{Name: "test", URL: path}, Verifier{})
	if err != nil {
		return Package{}, err
	}
	return ix.Packages["acme/one"], nil
}

func TestIndexSuggestTakesLowerCaseWords(t *testing.T) {
	for _, tc := range []struct {
		suggest string
		refused bool
	}{
		{"setup", false},
		{"later-on", false},
		{"home.card", true},
		{"Setup", true},
		{"set up", true},
	} {
		p, err := readOnePackage(t, `"suggest":["`+tc.suggest+`"]`)
		switch {
		case tc.refused && (err == nil || !strings.Contains(err.Error(), "suggest")):
			t.Errorf("suggest %q: read with error %v, want it refused", tc.suggest, err)
		case !tc.refused && err != nil:
			t.Errorf("suggest %q: %v", tc.suggest, err)
		case tc.suggest == SuggestSetup && !p.Suggests(SuggestSetup):
			t.Errorf("suggest %q: the package is not suggested at setup", tc.suggest)
		}
	}
}

func TestIndexSlotsTakeSlotNames(t *testing.T) {
	for _, tc := range []struct {
		slot    string
		refused bool
	}{
		{"home.card", false},
		{"account.detail", false},
		{"routing.strategy", false},
		{"sidebar", false},
		{"home.card.big", true},
		{"Home.card", true},
		{"home.", true},
		{".card", true},
		{"home card", true},
	} {
		p, err := readOnePackage(t, `"slots":["`+tc.slot+`"]`)
		switch {
		case tc.refused && (err == nil || !strings.Contains(err.Error(), "slots")):
			t.Errorf("slot %q: read with error %v, want it refused", tc.slot, err)
		case !tc.refused && err != nil:
			t.Errorf("slot %q: %v", tc.slot, err)
		case !tc.refused && !p.Suggests(tc.slot):
			t.Errorf("slot %q: the package is not suggested there", tc.slot)
		}
	}
}

func TestSuggestsReadsSetupFromSuggestAndSlotsFromSlots(t *testing.T) {
	p, err := readOnePackage(t, `"suggest":["setup"],"slots":["home.card"]`)
	if err != nil {
		t.Fatal(err)
	}
	for place, want := range map[string]bool{SuggestSetup: true, "home.card": true, "usage.chart": false} {
		if got := p.Suggests(place); got != want {
			t.Errorf("Suggests(%q) = %v, want %v", place, got, want)
		}
	}
	p, err = readOnePackage(t, `"slots":["setup"]`)
	if err != nil {
		t.Fatal(err)
	}
	if p.Suggests(SuggestSetup) {
		t.Error("a slot named setup offers the package at setup; only suggest does")
	}
}

func TestSlotsNeedIndexVersionOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.json")
	body := `{"registry_version":0,"packages":{"acme/one":{"title":"One","slots":["home.card"],"releases":[]}}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIndex(context.Background(), nil, Registry{Name: "test", URL: path}, Verifier{}); err == nil || !strings.Contains(err.Error(), "slots") {
		t.Errorf("a version 0 index with slots: %v, want it refused", err)
	}
}
