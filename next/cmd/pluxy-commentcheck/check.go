package main

import (
	"slices"
	"strings"
)

var nonPublicDirs = []string{"internal", "extensions", "examples", "e2e", "corpus", "cmd"}

func scanComments(lang, p, text string) []comment {
	switch lang {
	case "go":
		return scanGo(p, text)
	case "rust":
		return scanRust(text)
	case "ts":
		return scanTS(text)
	case "css":
		return scanCSS(text)
	case "sh":
		return scanShell(text, 1)
	case "yaml":
		return scanYAML(text)
	}
	return nil
}

func inspect(p policy, path, text string, added spans) (findings []finding, examined int) {
	lang := languageOf(path, text)
	if lang == "" || skippedPath(path) {
		return nil, 0
	}
	f := &source{
		path:  path,
		lang:  lang,
		text:  text,
		lines: strings.Split(text, "\n"),
	}
	if lang == "go" {
		f.targets = goDocTargets(path, text)
		f.public = !strings.HasSuffix(path, "_test.go") && !slices.ContainsFunc(nonPublicDirs, func(d string) bool { return hasPathElement(path, d) })
	}
	comments := scanComments(lang, path, text)
	for _, c := range comments {
		if added.touches(c.start, c.end) {
			examined++
		}
	}
	return checkSource(p, f, added, comments), examined
}

func hasPathElement(p, name string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == name {
			return true
		}
	}
	return false
}
