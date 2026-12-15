package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestLinkSaysHowManyMachinesItLookedAtWhenItFindsNoHome(t *testing.T) {
	for _, tc := range []struct {
		name, reply, says, never string
	}{
		{"every machine looked at", `{"homes":[],"online":3,"checked":3,"complete":true}`,
			"found no pluxy home on the 3 other machines online", "looked at"},
		{"time ran out first", `{"homes":[],"online":120,"checked":100,"complete":false}`,
			"found no pluxy home on the 100 machines pluxy looked at, of the 120 online, and stopped there: to reach another one, give its address", "on the 120 other machines online"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := runAgainstReply(t, http.StatusOK, tc.reply, "link")
			if code != exitOK || !strings.Contains(stderr, tc.says) || strings.Contains(stderr, tc.never) {
				t.Errorf("pluxy link exited %d:\n%s\nwant it to say %q, never %q", code, stderr, tc.says, tc.never)
			}
		})
	}
}
