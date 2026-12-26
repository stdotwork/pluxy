package route

import (
	"slices"
	"sync/atomic"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type nameTable struct {
	list  atomic.Pointer[listedIDs]
	index atomic.Pointer[nameIndex]
}

type listedIDs struct {
	of  *protocol.ModelList
	ids []string
}

type nameIndex struct {
	catalog []string
	names   []Name
	by      map[nameKey][]Name
}

type nameKey struct{ model, thinking string }

func newNameIndex(catalog []string, names []Name) *nameIndex {
	x := &nameIndex{catalog: catalog, names: slices.Clip(names), by: make(map[nameKey][]Name, len(names))}
	for _, n := range x.names {
		whole := nameKey{model: modelKey(n.Public)}
		x.by[whole] = append(x.by[whole], n)
		if base, thinking := llm.SplitThinkingSuffix(n.Public); thinking != "" {
			k := nameKey{modelKey(base), modelKey(thinking)}
			x.by[k] = append(x.by[k], n)
		}
	}
	return x
}

func (x *nameIndex) named(model, thinking string) []Name {
	model = modelKey(model)
	if thinking != "" {
		if found := x.by[nameKey{model, modelKey(thinking)}]; len(found) > 0 {
			return found
		}
	}
	return x.by[nameKey{model: model}]
}

func (a *Account) nameIndex(catalog []string) *nameIndex {
	if len(a.Models) > 0 {
		catalog = nil
	}
	if a.table == nil {
		return newNameIndex(catalog, a.baseNames(catalog))
	}
	if x := a.table.index.Load(); x != nil && slices.Equal(x.catalog, catalog) {
		return x
	}
	x := newNameIndex(catalog, a.baseNames(catalog))
	a.table.index.Store(x)
	return x
}

func (a *Account) listedIDs(l listRead) []string {
	if a.table == nil || l.unread || l.list == nil {
		return l.ids()
	}
	if known := a.table.list.Load(); known != nil && known.of == l.list {
		return known.ids
	}
	ids := l.ids()
	a.table.list.Store(&listedIDs{of: l.list, ids: ids})
	return ids
}
