package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestPickingTheAccountsAHomeGets(t *testing.T) {
	here := []management.AccountHere{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	for answer, want := range map[string]string{"": "", "none": "", "N": "", "all": "a b c", "yes": "a b c", "1,3": "a c", "3 1": "a c", "2, 2": "b",
		"4": "again", "0": "again", "b": "again", "1-3": "again"} {
		picked, ok := pickAccounts(answer, here)
		got := make([]string, 0, len(picked))
		for _, a := range picked {
			got = append(got, a.ID)
		}
		if !ok {
			got = []string{"again"}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("answering %q picks %v, want %q", answer, got, want)
		}
	}
}
