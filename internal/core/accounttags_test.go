package core

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestAccountTagsStayLocalAndFollowTheAccount(t *testing.T) {
	h := newHistoryHarness(t)
	before := addSignedIn(t, h, "one")
	addSignedIn(t, h, "two")
	patch := func(body string, status int) {
		t.Helper()
		rec := h.do(http.MethodPatch, "/accounts/one", body, "cli")
		if rec.Code != status {
			t.Fatalf("patch %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	for _, bad := range []string{`{"add_tag":" "}`, `{"add_tag":"a\nb"}`, `{"remove_tag":null}`, `{"add_tag":"Work","disabled":true}`, `{"add_tag":"Work","remove_tag":"Home"}`} {
		patch(bad, 400)
	}
	patch(`{"add_tag":"  Work  "}`, 200)
	patch(`{"add_tag":"Work"}`, 200)
	patch(`{"add_tag":"Personal"}`, 200)
	after, _ := h.core.creds.Record("one")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("tagging changed the sign-in record")
	}
	if len(h.ofKind(t, management.HistoryAccount)) != 0 {
		t.Fatal("tags entered settings history")
	}
	if got := newAccountTags(StateDir(h.path)).get("one", before.Registration); strings.Join(got, ",") != "Work,Personal" {
		t.Fatalf("tags read back from disk: %v", got)
	}
	for _, a := range h.core.newManagement().Views() {
		if len(a.Tags) != 0 {
			t.Fatal("tags in internal views used by extensions")
		}
	}
	list := func(query string) []management.Account {
		t.Helper()
		rec := h.do(http.MethodGet, "/accounts"+query, "", "cli")
		var out management.AccountsReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		return out.Accounts
	}
	if got := list("?tag=Work"); len(got) != 1 || got[0].ID != "one" || strings.Join(got[0].Tags, ",") != "Work,Personal" {
		t.Fatalf("Work: %+v", got)
	}
	if got := list("?tag=Wor"); len(got) != 0 {
		t.Fatalf("partial match: %+v", got)
	}
	patch(`{"remove_tag":"Work"}`, 200)
	if got := list("?tag=Work"); len(got) != 0 {
		t.Fatalf("after removal: %+v", got)
	}
	if rec := h.do(http.MethodDelete, "/accounts/one", "", "cli"); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	addSignedIn(t, h, "one")
	if got := list("?tag=Personal"); len(got) != 0 {
		t.Fatalf("reused ID: %+v", got)
	}
}
