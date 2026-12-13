package main

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var clientVersionShape = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z.]{1,32})?$`)

type seenVersions struct {
	mu     sync.Mutex
	newest string
}

var codexClients = &seenVersions{}

func (c *seenVersions) note(v string) {
	v = strings.TrimSpace(v)
	if !clientVersionShape.MatchString(v) || !withinReach(v) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.newest == "" || newerRelease(v, c.newest) {
		c.newest = v
	}
}

func (c *seenVersions) current() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.newest != "" && newerRelease(c.newest, codexClientVersion) {
		return c.newest
	}
	return codexClientVersion
}

const clientMinorsAhead = 50

func withinReach(v string) bool {
	got, built := releaseParts(v), releaseParts(codexClientVersion)
	return got[0] == built[0] && got[1] <= built[1]+clientMinorsAhead
}

func newerRelease(a, b string) bool {
	x, y := releaseParts(a), releaseParts(b)
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func releaseParts(v string) [3]int {
	var out [3]int
	core, _, _ := strings.Cut(v, "-")
	for i, p := range strings.SplitN(core, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}
