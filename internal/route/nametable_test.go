package route

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func scannedNames(names []Name, model, thinking string) []Name {
	for _, suffix := range spellings(thinking) {
		var out []Name
		for _, n := range names {
			if nameIs(n.Public, model, suffix) {
				out = append(out, n)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func TestTheNameTableAnswersAsAScanOfTheNamesDoes(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pick := func(from []string) string { return from[rng.IntN(len(from))] }
	words := []string{"m", "M", "m(high)", "m(HIGH)", "m( high )", "m(8192)", "m(x)", "n", "n(low)", "N", "p/m", "k", "K", "é(high)", "É"}
	thinkings := []string{"", "", "high", "low", "8192", "auto"}
	some := func(most int) (out []string) {
		for range rng.IntN(most + 1) {
			out = append(out, pick(words))
		}
		return out
	}
	found := 0
	for range 4000 {
		a := Account{ID: "a", table: new(nameTable), ExcludedModels: some(1)}
		if rng.IntN(2) == 0 {
			for _, w := range some(5) {
				a.Models = append(a.Models, ModelEntry{Name: w, Alias: pick(append([]string{""}, words...))})
			}
		}
		for _, w := range some(3) {
			a.ModelAlias = append(a.ModelAlias, ModelAlias{Name: w, Alias: pick(words), Fork: rng.IntN(2) == 0})
		}
		for range 3 {
			catalog := some(5)
			for range 4 {
				model, thinking := pick(words), pick(thinkings)
				want := scannedNames(a.baseNames(catalog), model, thinking)
				got := a.nameIndex(catalog).named(model, thinking)
				if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
					t.Fatalf("%+v with %q: %q thinking %q = %+v, want %+v", a, catalog, model, thinking, got, want)
				}
				if len(want) > 0 {
					found++
				}
			}
		}
	}
	if found < 5000 {
		t.Errorf("only %d lookups found a name", found)
	}
}

func TestAnAccountsListedModelsFollowItsLatestList(t *testing.T) {
	a := &Account{ID: "a", table: new(nameTable)}
	for i := range 3 {
		id := fmt.Sprintf("m%d", i)
		list := &protocol.ModelList{Models: []protocol.Model{{ID: id}, {ID: id}}}
		for range 2 {
			if got := a.listedIDs(listRead{list: list}); !reflect.DeepEqual(got, []string{id}) {
				t.Fatalf("list %d: %q", i, got)
			}
		}
	}
	if got := a.listedIDs(listRead{unread: true}); got == nil || len(got) != 0 {
		t.Errorf("an unread list = %#v, want empty and not nil", got)
	}
	if got := a.listedIDs(listRead{list: &protocol.ModelList{}}); got != nil {
		t.Errorf("an empty list = %#v, want nil", got)
	}
}
