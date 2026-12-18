package e2e

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestQuotaAlertsWarnsAndFillsItsHomeCardOnceInstalled(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "quota-alerts")
	index := filepath.Join(out, "bundled", "index.json")
	pkg := testPackageID(t, "test/alerted", "1.0.0")
	base, env := secretGuardCore(t, index, map[string]any{
		"manifest": filepath.Join(pkg, "pluxy-extension.json"),
		"accounts": []any{map[string]any{"id": "work", "models": []string{"fake-model"}, "settings": map[string]any{"five_hour_percent": 85}}},
	})

	card := homeCard(t, base)
	suggested := false
	for _, s := range card.Suggestions {
		suggested = suggested || s.ID == "pluxy/quota-alerts" && s.Title == "Quota alerts"
	}
	if !suggested || len(card.Pieces) != 0 {
		t.Fatalf("before the install home.card holds %+v and suggests %+v; want no piece and Quota alerts suggested", card.Pieces, card.Suggestions)
	}

	r := runCLIAgreeing(t, env, "ext", "install", "pluxy/quota-alerts")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy/quota-alerts ") {
		t.Fatalf("installing Quota alerts from a packed registry: %s", r)
	}

	var note mgmt.Notification
	for deadline := time.Now().Add(20 * time.Second); note.ID == ""; {
		if time.Now().After(deadline) {
			t.Fatal("no Running low notification after reading the account's quota")
		}
		if code := manage(t, base, http.MethodGet, "/accounts/work/quota", nil, nil); code != http.StatusOK {
			t.Fatalf("GET /accounts/work/quota: %d", code)
		}
		var listed mgmt.NotificationsReply
		if code := manage(t, base, http.MethodGet, "/notifications", nil, &listed); code != http.StatusOK {
			t.Fatalf("GET /notifications: %d", code)
		}
		for _, n := range listed.Notifications {
			if n.Package == "pluxy/quota-alerts" {
				note = n
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if note.Title != "Running low" || note.Tone != protocol.ToneWarn || note.Account != "work" || !strings.HasPrefix(note.Body, "work: 15% of the 5-hour limit left, resets ") {
		t.Fatalf("notification %+v", note)
	}

	card = homeCard(t, base)
	if len(card.Pieces) != 1 || card.Pieces[0].Package != "pluxy/quota-alerts" || card.Pieces[0].ID != "running-low" || card.Pieces[0].Shape != "list" {
		t.Fatalf("home.card holds %+v, want Quota alerts' list", card.Pieces)
	}
	var list protocol.List
	if err := json.Unmarshal(card.Pieces[0].Data, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Title != "work" || list.Items[0].Badge != "15% left" || list.Items[0].Href != "#/accounts/work" {
		t.Fatalf("the card lists %+v", list.Items)
	}
}
