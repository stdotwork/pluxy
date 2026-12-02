package server

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
)

func TestQuotaOnlyIsShownAndPatched(t *testing.T) {
	a := route.Account{ID: "a"}
	if err := patchFields["quota_only"](&a, json.RawMessage("true")); err != nil || !a.QuotaOnly {
		t.Fatalf("PATCH quota_only true: %v %+v", err, a)
	}
	var view AccountView
	setFields(&view, a, nil, route.Hold{}, nil)
	if !view.QuotaOnly {
		t.Errorf("the view of a quota-only account = %+v", view)
	}
	if err := patchFields["quota_only"](&a, json.RawMessage("null")); err != nil || a.QuotaOnly {
		t.Errorf("PATCH quota_only null: %v %+v, want it back to false", err, a)
	}
	if err := patchFields["quota_only"](&a, json.RawMessage(`"yes"`)); err == nil {
		t.Error("PATCH quota_only \"yes\" was taken")
	}
	cfg := &Config{Extension: ExtensionConfig{ID: "acme/reader", Accounts: []route.Account{{ID: "r", Extension: "acme/reader"}}}}
	m := NewManagement(func() *Config { return cfg }, nil, route.NewState())
	if v, _ := m.View("r"); v.QuotaOnly {
		t.Errorf("an account is quota_only with no quota reader known: %+v", v)
	}
	m.ReadsOnlyQuota = func(extension string) bool { return extension == "acme/reader" }
	if v, _ := m.View("r"); !v.QuotaOnly {
		t.Errorf("a quota reader's account is not quota_only: %+v", v)
	}
}
