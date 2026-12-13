package host

import (
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestSettingsSecretsAreReadOncePerSettingsValue(t *testing.T) {
	reads := 0
	e := &Extension{opts: Options{SettingsSecrets: func(b []byte) []string {
		reads++
		return configdoc.SettingsSecrets(b)
	}}}
	a := protocol.Account{ID: "a", Settings: []byte(`{"headers":{"Authorization":"Bearer fake-header-token-123"}}`)}
	want := configdoc.SettingsSecrets(a.Settings)
	if len(want) == 0 {
		t.Fatal("the test settings hold no secret")
	}
	for range 3 {
		if got := e.settingsSecrets(a); !slices.Equal(got, want) {
			t.Fatalf("settingsSecrets = %q, want %q", got, want)
		}
	}
	if reads != 1 {
		t.Errorf("settings were read %d times for 3 calls with the same settings, want 1", reads)
	}

	changed := protocol.Account{ID: "a", Settings: []byte(`{"headers":{"Authorization":"Bearer fake-other-token-456"}}`)}
	got := e.settingsSecrets(changed)
	if slices.Equal(got, want) || !slices.Equal(got, configdoc.SettingsSecrets(changed.Settings)) {
		t.Errorf("after the settings changed settingsSecrets = %q, want %q", got, configdoc.SettingsSecrets(changed.Settings))
	}
	if reads != 2 {
		t.Errorf("settings were read %d times after one change, want 2", reads)
	}

	other := protocol.Account{ID: "b", Settings: a.Settings}
	e.settingsSecrets(other)
	if reads != 3 {
		t.Errorf("a second account with the same settings was served from the first account's entry: %d reads, want 3", reads)
	}
}

func BenchmarkHoldSettings(b *testing.B) {
	settings := []byte(`{"base_url":"https://api.example.com/v1?api_key=fake-query-key-12345","headers":{"Authorization":"Bearer fake-header-token-123","X-Team":"blue"},"proxy_url":"http://user:fake-proxy-pass@proxy.example:8080"}`)
	e := &Extension{opts: Options{SettingsSecrets: configdoc.SettingsSecrets}}
	a := protocol.Account{ID: "a", Settings: settings}
	b.ReportAllocs()
	for b.Loop() {
		if e.holdSettings(a) == nil {
			b.Fatal("no settings secrets")
		}
	}
}
