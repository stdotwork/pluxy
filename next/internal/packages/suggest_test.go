package packages

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexSuggestTakesSetupWordsAndSlots(t *testing.T) {
	cases := []struct {
		suggest string
		refused bool
	}{
		{"setup", false},
		{"home.card", false},
		{"account.detail", false},
		{"routing.strategy", false},
		{"home.card.big", true},
		{"Home.card", true},
		{"home.", true},
		{".card", true},
		{"home card", true},
	}
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), "index.json")
		body := `{"registry_version":1,"packages":{"acme/one":{"title":"One","suggest":["` + tc.suggest + `"],"releases":[]},"acme/two":{"title":"Two","releases":[]}}}`
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		ix, err := ReadIndex(context.Background(), nil, Registry{Name: "test", URL: path}, Verifier{})
		switch {
		case tc.refused && (err == nil || !strings.Contains(err.Error(), "suggest")):
			t.Errorf("suggest %q: read with error %v, want it refused", tc.suggest, err)
		case !tc.refused && err != nil:
			t.Errorf("suggest %q: %v", tc.suggest, err)
		case !tc.refused && !ix.Packages["acme/one"].Suggests(tc.suggest):
			t.Errorf("suggest %q: the package does not suggest itself there", tc.suggest)
		}
	}
}
