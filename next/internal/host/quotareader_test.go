package host

import (
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestAProgramThatReadsQuotaButDoesNotGenerateIsAQuotaReader(t *testing.T) {
	for _, c := range []struct {
		name string
		info protocol.Info
		want bool
	}{
		{"quota and no generate", protocol.Info{ProtocolMinor: 5, Operations: []string{protocol.OpLogin, protocol.OpQuota}}, true},
		{"quota and generate", protocol.Info{ProtocolMinor: 5, Operations: []string{protocol.OpGenerate, protocol.OpQuota}}, false},
		{"no quota", protocol.Info{ProtocolMinor: 5, Operations: []string{protocol.OpLogin}}, false},
		{"quota before minor 5", protocol.Info{ProtocolMinor: 4, Operations: []string{protocol.OpQuota}}, false},
	} {
		if got := ReadsOnlyQuota(c.info); got != c.want {
			t.Errorf("%s: ReadsOnlyQuota = %v, want %v", c.name, got, c.want)
		}
	}
	kinds := []string{KindProvider, KindTheme}
	if got := AsQuotaReader(kinds); !slices.Equal(got, []string{KindQuotaReader, KindTheme}) || kinds[0] != KindProvider {
		t.Errorf("AsQuotaReader(%v) = %v, want the provider kind replaced in a copy", kinds, got)
	}
	if got := AsQuotaReader([]string{KindHook}); !slices.Equal(got, []string{KindHook}) {
		t.Errorf("AsQuotaReader of a hook = %v", got)
	}
}
