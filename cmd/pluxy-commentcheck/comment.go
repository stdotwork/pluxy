package main

import (
	"path"
	"sort"
	"strings"
)

type comment struct {
	lang  string
	start int
	end   int
	text  string
	own   bool
}

type group struct {
	comments []comment
	lang     string
	start    int
	end      int
	own      bool
}

func (g group) text() string {
	parts := make([]string, len(g.comments))
	for i, c := range g.comments {
		parts[i] = c.text
	}
	return strings.Join(parts, "\n")
}

func isLineComment(c comment) bool {
	return (strings.HasPrefix(c.text, "//") || strings.HasPrefix(c.text, "#")) && !strings.HasPrefix(c.text, "#!")
}

func groupComments(cs []comment) []group {
	sorted := append([]comment(nil), cs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].start < sorted[j].start })
	var groups []group
	for _, c := range sorted {
		if n := len(groups); n > 0 {
			g := &groups[n-1]
			last := g.comments[len(g.comments)-1]
			if g.own && c.own && c.lang == g.lang && c.start == last.end+1 && isLineComment(last) && isLineComment(c) {
				g.comments = append(g.comments, c)
				g.end = c.end
				continue
			}
		}
		groups = append(groups, group{comments: []comment{c}, lang: c.lang, start: c.start, end: c.end, own: c.own})
	}
	return groups
}

type span struct{ from, to int }

type spans []span

func (s spans) touches(from, to int) bool {
	return s.first(from, to) != 0
}

func (s spans) first(from, to int) int {
	best := 0
	for _, r := range s {
		lo, hi := max(r.from, from), min(r.to, to)
		if lo <= hi && (best == 0 || lo < best) {
			best = lo
		}
	}
	return best
}

func languageOf(p, text string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".go":
		return "go"
	case ".rs":
		return "rust"
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts":
		return "ts"
	case ".css":
		return "css"
	case ".sh", ".bash":
		return "sh"
	case ".yml", ".yaml":
		if strings.HasPrefix(p, ".github/") {
			return "yaml"
		}
	case "":
		first, _, _ := strings.Cut(text, "\n")
		if strings.HasPrefix(first, "#!") && (strings.HasSuffix(first, "sh") || strings.HasSuffix(first, "bash") || strings.Contains(first, "sh ")) {
			return "sh"
		}
	}
	return ""
}

func skippedPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "node_modules", "target", "dist", "vendor", "testdata":
			return true
		}
	}
	return strings.Contains(path.Base(p), ".min.")
}
