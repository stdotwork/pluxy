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
}

func TestKindsServedFollowWhatTheProgramDescribes(t *testing.T) {
	generates := protocol.Info{ProtocolMinor: 5, Operations: []string{protocol.OpGenerate, protocol.OpQuota, protocol.OpCommand}}
	readsQuota := protocol.Info{ProtocolMinor: 5, Operations: []string{protocol.OpLogin, protocol.OpQuota}}
	commands := protocol.Info{ProtocolMinor: 45, Operations: []string{protocol.OpCommand}}
	for _, c := range []struct {
		name  string
		kinds []string
		info  protocol.Info
		want  []string
	}{
		{"a provider", []string{KindProvider, KindTheme}, generates, []string{KindProvider, KindTheme}},
		{"a provider with commands", []string{KindCommand}, generates, []string{KindProvider, KindCommand}},
		{"a quota reader", []string{KindProvider, KindTheme}, readsQuota, []string{KindQuotaReader, KindTheme}},
		{"a quota reader with commands", []string{KindCommand}, readsQuota, []string{KindQuotaReader, KindCommand}},
		{"only commands", []string{KindCommand}, commands, []string{KindCommand}},
	} {
		kinds := slices.Clone(c.kinds)
		if got := KindsServed(kinds, c.info); !slices.Equal(got, c.want) || !slices.Equal(kinds, c.kinds) {
			t.Errorf("%s: KindsServed(%v) = %v, want %v in a copy", c.name, c.kinds, got, c.want)
		}
	}
}
