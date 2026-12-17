package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestLinkSaysHowManyMachinesItLookedAtOrDidNotHearFromWhenItFindsNoHome(t *testing.T) {
	for _, tc := range []struct {
		name, reply, says, never string
	}{
		{"every machine looked at", `{"homes":[],"online":3,"checked":3,"complete":true}`,
			"found no pluxy home on the 3 other machines online", "looked at"},
		{"time ran out first", `{"homes":[],"online":120,"checked":100,"complete":false}`,
			"found no pluxy home on the 100 machines pluxy looked at, of the 120 online, and stopped there: to reach another one, give its address", "on the 120 other machines online"},
		{"no machine answered in time", `{"homes":[],"online":3,"checked":3,"unanswered":3,"complete":false}`,
			"none of the 3 machines online answered in time, so pluxy cannot tell whether a home runs there: try again in a moment, or give your home's address", "found no pluxy home"},
		{"one of several did not answer in time", `{"homes":[],"online":3,"checked":3,"unanswered":1,"complete":false}`,
			"1 machine of the 3 online did not answer in time, so pluxy cannot tell whether a home runs there: try again in a moment", "found no pluxy home"},
		{"the one machine online did not answer in time", `{"homes":[],"online":1,"checked":1,"unanswered":1,"complete":false}`,
			"the one machine online did not answer in time", "looked at"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := runAgainstReply(t, http.StatusOK, tc.reply, "link")
			if code != exitOK || !strings.Contains(stderr, tc.says) || strings.Contains(stderr, tc.never) {
				t.Errorf("pluxy link exited %d:\n%s\nwant it to say %q, never %q", code, stderr, tc.says, tc.never)
			}
		})
	}
}
