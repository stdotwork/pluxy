package host

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestAbilityGatesNeedTheMinorAndEveryOperationTheyNameAndNothingElse(t *testing.T) {
	gates := []struct {
		name     string
		can      func(protocol.Info) bool
		minor    int
		needs    []string
		excludes []string
	}{
		{"ChecksAccounts", ChecksAccounts, 4, []string{protocol.OpCheck}, nil},
		{"Attaches", Attaches, AttachMinor, []string{protocol.OpAttach}, nil},
		{"ServesCommands", ServesCommands, protocol.CommandMinor, []string{protocol.OpCommand}, nil},
		{"Leases", Leases, protocol.LeaseMinor, []string{protocol.OpLease}, nil},
		{"CountsTokens", CountsTokens, 2, []string{protocol.OpCountTokens}, nil},
		{"ServesEndpoints", ServesEndpoints, 7, []string{protocol.OpEndpoint}, nil},
		{"ServesHooks", ServesHooks, HookMinor, []string{protocol.OpHook}, nil},
		{"ServesRoutes", ServesRoutes, protocol.RouteMinor, []string{protocol.OpHook, protocol.OpRoute}, nil},
		{"ListsModels", ListsModels, 3, []string{protocol.OpModels}, nil},
		{"ReportsQuota", ReportsQuota, 5, []string{protocol.OpQuota}, nil},
		{"ReadsOnlyQuota", ReadsOnlyQuota, 5, []string{protocol.OpQuota}, []string{protocol.OpGenerate}},
		{"HoldsSessions", HoldsSessions, 1, []string{protocol.OpSession}, nil},
		{"ReadsLoginFiles", ReadsLoginFiles, protocol.DeclaresMinor, []string{protocol.OpLoginFile}, nil},
		{"ServesHostCalls", ServesHostCalls, max(AttachMinor, protocol.HostMinor), []string{protocol.OpAttach}, nil},
		{"ServesPieces", ServesPieces, max(AttachMinor, protocol.UIMinor), []string{protocol.OpAttach}, nil},
	}
	all := []string{protocol.OpGenerate, protocol.OpSession, protocol.OpCountTokens, protocol.OpModels, protocol.OpCheck, protocol.OpQuota,
		protocol.OpEndpoint, protocol.OpAttach, protocol.OpLoginFile, protocol.OpLease, protocol.OpHook, protocol.OpRoute, protocol.OpCommand}
	r := rand.New(rand.NewPCG(15, 16))
	for _, g := range gates {
		t.Run(g.name, func(t *testing.T) {
			sets := [][]string{nil, g.needs, all, slices.DeleteFunc(slices.Clone(all), func(op string) bool { return slices.Contains(g.excludes, op) })}
			for _, missing := range g.needs {
				sets = append(sets, slices.DeleteFunc(slices.Clone(all), func(op string) bool { return op == missing }))
			}
			for range 40 {
				var random []string
				for _, op := range all {
					if r.IntN(2) == 0 {
						random = append(random, op)
					}
				}
				sets = append(sets, random)
			}
			for _, ops := range sets {
				want := func(minor int) bool {
					return minor >= g.minor && !slices.ContainsFunc(g.needs, func(op string) bool { return !slices.Contains(ops, op) }) &&
						!slices.ContainsFunc(g.excludes, func(op string) bool { return slices.Contains(ops, op) })
				}
				turnedOn := false
				for minor := 0; minor <= g.minor+10; minor++ {
					got := g.can(protocol.Info{ProtocolMinor: minor, Operations: ops})
					if got != want(minor) {
						t.Fatalf("minor %d with operations %v: %v, want %v (needs minor %d and %v, not %v)", minor, ops, got, want(minor), g.minor, g.needs, g.excludes)
					}
					if turnedOn && !got {
						t.Fatalf("minor %d with operations %v: the ability went away as the minor grew", minor, ops)
					}
					turnedOn = turnedOn || got
				}
			}
		})
	}
}
