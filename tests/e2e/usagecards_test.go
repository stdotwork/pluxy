package e2e

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	mgmt "github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestUsageCardsRunOnlyAfterInstall(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "daily-summary,quota-pool,reply-speed")
	pkg := testPackageID(t, "test/cards", "1.0.0")
	base, env := secretGuardCore(t, filepath.Join(out, "bundled", "index.json"), map[string]any{
		"manifest": filepath.Join(pkg, "pluxy-extension.json"),
		"accounts": []any{map[string]any{"id": "work", "models": []string{"fake-model"}, "settings": map[string]any{"five_hour_percent": 85}}},
	})
	read := func(slot string) []mgmt.Piece {
		t.Helper()
		var reply mgmt.PiecesReply
		if code := manage(t, base, http.MethodGet, "/pieces?slot="+slot, nil, &reply); code != http.StatusOK {
			t.Fatalf("%s: %d", slot, code)
		}
		for _, p := range reply.Pieces {
			if p.Error != nil || p.Bad != "" || protocol.CheckPiece(p.Shape, p.Data) != nil {
				t.Fatalf("invalid piece %+v", p)
			}
		}
		return reply.Pieces
	}
	if len(read("home.card"))+len(read("usage.chart")) != 0 {
		t.Fatal("unexpected installed cards")
	}
	for _, name := range []string{"daily-summary", "quota-pool", "reply-speed"} {
		if r := runCLIAgreeing(t, env, "ext", "install", "pluxy/"+name); r.code != 0 {
			t.Fatal(r)
		}
	}
	if code := manage(t, base, http.MethodGet, "/accounts/work/quota", nil, nil); code != 200 {
		t.Fatalf("quota: %d", code)
	}
	resp := post(t, t.Context(), base, clientKey, `{"model":"fake-model","messages":[{"role":"user","content":"hi"}]}`)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	home := read("home.card")
	if len(home) != 2 {
		t.Fatalf("home: %+v", home)
	}
	var list protocol.List
	var meters protocol.Meters
	if json.Unmarshal(home[0].Data, &list) != nil || len(list.Items) != 1 || list.Items[0].Title != "fake-model" {
		t.Fatal(string(home[0].Data))
	}
	if json.Unmarshal(home[1].Data, &meters) != nil || len(meters.Items) == 0 {
		t.Fatal(string(home[1].Data))
	}
	if usage := read("usage.chart"); len(usage) != 1 || usage[0].ID != "reply-speed" {
		t.Fatalf("usage: %+v", usage)
	}
}
