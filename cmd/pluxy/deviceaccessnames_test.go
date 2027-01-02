package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestDeviceAccessDistinguishesAccountsWithTheSameName(t *testing.T) {
	o := &overview{}
	o.keep([]management.Account{
		person("codex-1", "Spare", "codex", func(a *management.Account) { a.PublicID = "acc_alias" }),
		person("claude-2", "Spare", "claude"),
		person("claude-9f", "Side project", "claude"),
	})
	for _, tc := range []struct {
		ids, want, omit []string
	}{
		{[]string{"codex-1"}, []string{"Spare", "codex-1"}, []string{"claude-2"}},
		{[]string{"acc_alias"}, []string{"Spare", "codex-1"}, []string{"acc_alias", "claude-2"}},
		{[]string{"codex-1", "claude-2"}, []string{"Spare", "codex-1", "claude-2"}, nil},
		{[]string{"claude-9f", "retired"}, []string{"Side project", "retired"}, []string{"claude-9f"}},
	} {
		o.devices = []management.Device{{ID: "one", Name: "Laptop", Online: true, LimitedTo: &tc.ids}}
		v := &live{seen: o}
		v.press("d")
		v.press("\r")
		for _, lines := range [][]line{
			v.body(screen{width: 60, height: 24}),
			o.deviceLines(management.DevicesReply{Devices: o.devices}, 120),
		} {
			got := strings.Join(strings.Fields(plainLines(lines)), " ")
			mustContain(t, "saved access", got, tc.want...)
			for _, word := range tc.omit {
				if strings.Contains(got, word) {
					t.Errorf("unexpected %q in %s", word, got)
				}
			}
		}
	}
}
