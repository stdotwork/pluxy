package core

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
)

func TestGlanceNamesAProviderThatKeepsCrashing(t *testing.T) {
	window := autoRollbackWithin
	autoRollbackWithin = 0
	t.Cleanup(func() { autoRollbackWithin = window })
	h := startUpkeepCore(t, map[string]any{}, map[string]any{"extensions": map[string]any{crasherID: map[string]any{
		"accounts": []any{}, "restart": map[string]any{"quarantine_after": 5, "backoff_ms": 10}}}})
	src := testenv.Dir(t)
	h.expect(t, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": crasherFolder(t, src, testenv.Program(t, src, "ext"), "1.0.0", true)}, "enable": true, "allow_unverified": true}, http.StatusOK)
	named := func() bool {
		return slices.ContainsFunc(readGlanceReply(t, h.c).Notices, func(n string) bool { return strings.Contains(n, crasherID+" keeps stopping") })
	}
	if named() {
		t.Fatal("glance names the provider before it crashed")
	}
	deadline := time.Now().Add(20 * time.Second)
	for !named() {
		if time.Now().After(deadline) {
			t.Fatalf("glance does not name the crashing provider: %+v", []management.GlanceReply{readGlanceReply(t, h.c)})
		}
		callCrasher(t, h.c)
	}
}
