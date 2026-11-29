package main

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

type source struct {
	path    string
	lang    string
	text    string
	lines   []string
	targets map[int]bool
	public  bool
}

type tokenAllowance struct {
	name string
	test func(c comment) bool
}

type groupAllowance struct {
	name string
	test func(g group, f *source, firstCode int) bool
}

type fileAllowance struct {
	name string
	test func(f *source) bool
}

type policy struct {
	tokens []tokenAllowance
	groups []groupAllowance
	files  []fileAllowance
}

func (p policy) without(names ...string) policy {
	var q policy
	for _, a := range p.tokens {
		if !slices.Contains(names, a.name) {
			q.tokens = append(q.tokens, a)
		}
	}
	for _, a := range p.groups {
		if !slices.Contains(names, a.name) {
			q.groups = append(q.groups, a)
		}
	}
	for _, a := range p.files {
		if !slices.Contains(names, a.name) {
			q.files = append(q.files, a)
		}
	}
	return q
}

func (p policy) names() []string {
	var names []string
	for _, a := range p.tokens {
		names = append(names, a.name)
	}
	for _, a := range p.groups {
		names = append(names, a.name)
	}
	for _, a := range p.files {
		names = append(names, a.name)
	}
	return names
}

type form struct {
	name  string
	langs []string
	re    string
	first bool
}

var forms = []form{
	{name: "go-directive", langs: []string{"go"}, re: `^//(go:[a-z]|line |export |extern )|^// \+build `},
	{name: "go-generated-line", langs: []string{"go"}, re: `^// Code generated .* DO NOT EDIT\.$`},
	{name: "go-nolint", langs: []string{"go"}, re: `^//nolint(:|\s|$)`},
	{name: "go-lint-ignore", langs: []string{"go"}, re: `^//lint:(file-)?ignore `},
	{name: "biome-ignore", langs: []string{"ts", "css"}, re: `^(//|/\*+)\s*biome-ignore(-all|-start|-end)?\b`},
	{name: "eslint-disable", langs: []string{"ts"}, re: `^(//|/\*+)\s*eslint-(disable|enable)(-next-line|-line)?\b`},
	{name: "ts-expect-error", langs: []string{"ts"}, re: `^(//|/\*+)\s*@ts-expect-error\b`},
	{name: "prettier-ignore", langs: []string{"ts", "css", "yaml"}, re: `^(//|/\*+|#)\s*prettier-ignore\b`},
	{name: "ts-pragma", langs: []string{"ts"}, re: `^///\s*<reference |^(//|/\*+)\s*@(ts-check|jsxImportSource|jsx|vitest-environment|vite-ignore)\b`},
	{name: "stylelint", langs: []string{"css"}, re: `^/\*\s*stylelint-(disable|enable)\b`},
	{name: "shebang", langs: []string{"sh"}, re: `^#!`, first: true},
	{name: "shellcheck", langs: []string{"sh"}, re: `^#\s*shellcheck\s+(disable|enable|source|source-path|shell)=`},
	{name: "yaml-pragma", langs: []string{"yaml"}, re: `^#\s*(yaml-language-server:|yamllint\s+(disable|enable))`},
}

var (
	licenceRe    = regexp.MustCompile(`(?i)copyright|spdx-license-identifier|licen[sc]ed under|permission is hereby granted|all rights reserved`)
	urlRe        = regexp.MustCompile(`https?://\S`)
	rustDocRe    = regexp.MustCompile(`^(///([^/]|$)|//!|/\*\*[^*]|/\*!)`)
	pinnedUsesRe = regexp.MustCompile(`^\s*(?:-\s+)?uses:\s+[\w./-]+@[0-9a-f]{40}\s+#\s+v?\d+(?:\.\d+)*(?:[-+][\w.]+)?\s*$`)
	generated    = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$|@generated\b`)
)

func defaultPolicy() policy {
	var p policy
	for _, fm := range forms {
		re := regexp.MustCompile(fm.re)
		p.tokens = append(p.tokens, tokenAllowance{name: fm.name, test: func(c comment) bool {
			return slices.Contains(fm.langs, c.lang) && re.MatchString(c.text) && (!fm.first || c.start == 1)
		}})
	}
	p.groups = []groupAllowance{
		{name: "licence-header", test: func(g group, f *source, firstCode int) bool {
			return g.own && (firstCode == 0 || g.start < firstCode) && licenceRe.MatchString(g.text())
		}},
		{name: "link", test: func(g group, f *source, firstCode int) bool {
			return urlRe.MatchString(g.text())
		}},
		{name: "uses-version-comment", test: func(g group, f *source, firstCode int) bool {
			return g.lang == "yaml" && !g.own && len(g.comments) == 1 && pinnedUsesRe.MatchString(f.lines[g.start-1])
		}},
		{name: "go-doc", test: func(g group, f *source, firstCode int) bool {
			return g.lang == "go" && g.own && f.public && f.targets[g.end+1]
		}},
		{name: "rust-doc", test: rustDoc},
		{name: "ts-doc", test: func(g group, f *source, firstCode int) bool {
			if g.lang != "ts" || !g.own || len(g.comments) != 1 || !strings.HasPrefix(g.comments[0].text, "/**") || strings.HasPrefix(g.comments[0].text, "/**/") {
				return false
			}
			return g.end < len(f.lines) && strings.HasPrefix(strings.TrimSpace(f.lines[g.end]), "export ")
		}},
	}
	p.files = []fileAllowance{
		{name: "generated-file", test: func(f *source) bool {
			head := f.text[:min(len(f.text), 2048)]
			return generated.MatchString(head)
		}},
	}
	return p
}

func rustDoc(g group, f *source, firstCode int) bool {
	if g.lang != "rust" || !g.own {
		return false
	}
	inner := true
	outer := true
	for _, c := range g.comments {
		if !rustDocRe.MatchString(c.text) {
			return false
		}
		isInner := strings.HasPrefix(c.text, "//!") || strings.HasPrefix(c.text, "/*!")
		inner = inner && isInner
		outer = outer && !isInner
	}
	if inner {
		return path.Base(f.path) == "lib.rs"
	}
	if !outer {
		return false
	}
	for n := g.end; n < len(f.lines); n++ {
		line := strings.TrimSpace(f.lines[n])
		if strings.HasPrefix(line, "#[") {
			continue
		}
		return strings.HasPrefix(line, "pub ")
	}
	return false
}

type finding struct {
	path  string
	line  int
	text  string
	extra int
}

func firstCodeLine(f *source, groups []group) int {
	covered := map[int]bool{}
	for _, g := range groups {
		if g.own {
			for n := g.start; n <= g.end; n++ {
				covered[n] = true
			}
		}
	}
	for i, l := range f.lines {
		if strings.TrimSpace(l) != "" && !covered[i+1] {
			return i + 1
		}
	}
	return 0
}

func checkSource(p policy, f *source, added spans, comments []comment) []finding {
	for _, a := range p.files {
		if a.test(f) {
			return nil
		}
	}
	groups := groupComments(comments)
	firstCode := firstCodeLine(f, groups)
	var out []finding
	for _, g := range groups {
		allowed := false
		for _, a := range p.groups {
			if a.test(g, f, firstCode) {
				allowed = true
				break
			}
		}
		if allowed {
			continue
		}
		var offenders []comment
		for _, c := range g.comments {
			if !added.touches(c.start, c.end) || tokenAllowed(p, c) {
				continue
			}
			offenders = append(offenders, c)
		}
		if len(offenders) == 0 {
			continue
		}
		first := offenders[0]
		out = append(out, finding{
			path:  f.path,
			line:  added.first(first.start, first.end),
			text:  firstLine(first.text),
			extra: len(offenders) - 1,
		})
	}
	return out
}

func tokenAllowed(p policy, c comment) bool {
	for _, a := range p.tokens {
		if a.test(c) {
			return true
		}
	}
	return false
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return s
}
