package core

import (
	"runtime"
	"strings"
)

func displayPathOn(goos, p string) string {
	if goos != "windows" {
		return p
	}
	if p == "~" {
		return `%USERPROFILE%`
	}
	rest, ok := strings.CutPrefix(p, "~/")
	if !ok {
		return p
	}
	return `%USERPROFILE%\` + strings.ReplaceAll(rest, "/", `\`)
}

func displayPath(p string) string { return displayPathOn(runtime.GOOS, p) }
