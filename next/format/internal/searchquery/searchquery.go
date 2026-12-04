package searchquery

import (
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

type List struct {
	queries []string
	seen    map[string]bool
}

func (l *List) Add(query string, budget *llm.CiteBudget) {
	query = strings.TrimSpace(query)
	if query == "" || l.seen[query] || !budget.AddQuery(query) {
		return
	}
	if l.seen == nil {
		l.seen = map[string]bool{}
	}
	l.seen[query] = true
	l.queries = append(l.queries, query)
}

func (l *List) All() []string { return l.queries }
