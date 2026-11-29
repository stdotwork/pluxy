package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/management"
)

func TestSwapClearsAPackageThemeThatIsNotLoaded(t *testing.T) {
	dusk := packageThemes("acme/themes", []host.Theme{{Name: "dusk", Raw: []byte(`{}`)}})
	for _, tc := range []struct {
		current string
		themes  []packageTheme
		want    string
	}{
		{"acme/themes/dusk", nil, ""},
		{"acme/themes/dusk", dusk, "acme/themes/dusk"},
		{"acme/themes/gone", dusk, ""},
		{"my/paper", nil, "my/paper"},
		{"pluxy/terminal", nil, "pluxy/terminal"},
	} {
		dir := filepath.Join(t.TempDir(), "themes")
		st := newThemeStore(dir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, themeCurrentFile), []byte(tc.current+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stored := false
		st.swap(func() { stored = true }, tc.themes)
		reply, err := st.list()
		if err != nil {
			t.Fatal(err)
		}
		if !stored || reply.Current != tc.want {
			t.Errorf("current %q with themes %v: now %q, want %q (stored %v)", tc.current, tc.themes, reply.Current, tc.want, stored)
		}
	}
}

func TestSwapHoldsListsUntilTheSelectionIsChecked(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "themes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, themeCurrentFile), []byte("acme/themes/dusk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := newThemeStore(dir)
	seen := make(chan management.ThemesReply, 1)
	st.swap(func() {
		go func() {
			r, _ := st.list()
			seen <- r
		}()
		time.Sleep(50 * time.Millisecond)
	}, nil)
	if r := <-seen; r.Current != "" {
		t.Fatalf("a list during the swap saw current %q, a theme the new snapshot does not have", r.Current)
	}
}
