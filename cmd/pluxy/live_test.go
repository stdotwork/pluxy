package main

import (
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestLiveViewOffersToStartAStoppedPluxy(t *testing.T) {
	down := &management.UnreachableError{URL: "http://127.0.0.1:1"}
	view := func(x *invocation) *live {
		x.client = &management.Client{URL: "http://127.0.0.1:1"}
		return &live{x: x, seen: &overview{at: time.Now()}, lost: down, lostAt: time.Now()}
	}
	here := view(&invocation{})
	if got := plainLines(here.body(screen{width: 60, height: 30})); !strings.Contains(got, "pluxy does not answer") || !strings.Contains(got, "→ pluxy start") {
		t.Errorf("a stopped pluxy shows\n%s", got)
	}
	if p := here.fixNow(); p == nil || p.command() != "pluxy start" {
		t.Errorf("f fixes %v, want pluxy start", p)
	}
	if p := view(&invocation{urlGiven: true}).fixNow(); p != nil {
		t.Errorf("a pluxy named by its address is started here: %v", p)
	}
	here.lost = nil
	if p := here.fixNow(); p == nil || p.command() != "pluxy setup" {
		t.Errorf("an empty pluxy that answers offers %v, want pluxy setup", p)
	}
	if got := (target{configFrom: fromFlag, config: "/tmp/a b.json"}).startCommand(); got != "pluxy start --config "+quoteArg("/tmp/a b.json") {
		t.Errorf("another config starts with %q", got)
	}
}
