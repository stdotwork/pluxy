package e2e

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func TestQuotaHistoryIsSuggestedOnAnAccountPageAndInstalls(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "quota-history")
	u := newMessagesUpstream(t)
	base, env := secretGuardCore(t, filepath.Join(out, "bundled", "index.json"), messagesAccount(u))
	const path = "/pieces?slot=account.detail&account=messages-1"

	var before mgmt.PiecesReply
	if code := manage(t, base, http.MethodGet, path, nil, &before); code != http.StatusOK {
		t.Fatalf("GET %s: %d", path, code)
	}
	if len(before.Pieces) != 0 || !slices.ContainsFunc(before.Suggestions, func(s mgmt.PieceSuggestion) bool { return s.ID == "pluxy/quota-history" && s.Title == "Quota history" }) {
		t.Fatalf("before the install account.detail holds %+v and suggests %+v, want no pieces and Quota history suggested", before.Pieces, before.Suggestions)
	}

	r := runCLIAgreeing(t, env, "ext", "install", "pluxy/quota-history")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy/quota-history ") || !strings.Contains(r.stdout, "active") {
		t.Fatalf("installing Quota history from a packed registry: %s", r)
	}

	var after mgmt.PiecesReply
	if code := manage(t, base, http.MethodGet, path, nil, &after); code != http.StatusOK {
		t.Fatalf("GET %s: %d", path, code)
	}
	if len(after.Pieces) != 1 || len(after.Suggestions) != 0 {
		t.Fatalf("after the install account.detail holds %+v and suggests %+v, want the one piece and no suggestion", after.Pieces, after.Suggestions)
	}
	p := after.Pieces[0]
	if p.Package != "pluxy/quota-history" || p.ID != "history" || p.Shape != "chart" || p.Source != "quota.history" || p.RefreshSeconds != 300 || p.Error != nil {
		t.Errorf("the piece is %+v, want pluxy/quota-history's history chart read from quota.history every 300 s", p)
	}
}
