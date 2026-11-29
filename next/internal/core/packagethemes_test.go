package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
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
	st.swap(func() {
		if st.mu.TryLock() {
			st.mu.Unlock()
			t.Error("the snapshot was stored without the theme store's lock held, so a list could see the old selection with the new themes")
		}
	}, nil)
	r, err := st.list()
	if err != nil {
		t.Fatal(err)
	}
	if r.Current != "" {
		t.Fatalf("after the swap current is %q, a theme the new snapshot does not have", r.Current)
	}
}
