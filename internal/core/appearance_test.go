package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func appearanceOf(t *testing.T, do func(method, target, body string) *httptest.ResponseRecorder) management.Appearance {
	t.Helper()
	rec := do(http.MethodGet, "/appearance", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /appearance = %d (%s)", rec.Code, rec.Body)
	}
	var a management.Appearance
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAppearanceIsKeptByCoreAndRefusesWhatTheUICannotShow(t *testing.T) {
	do, themesDir := themeAPI(t)
	stateDir := filepath.Dir(themesDir)

	if a := appearanceOf(t, do); a.Saved || a.Mode != "" || len(a.Layout) != 0 {
		t.Fatalf("a new core's appearance = %+v, want nothing saved", a)
	}

	rec := do(http.MethodPatch, "/appearance", `{"theme":"pluxy/paper","mode":"dark","plans":"metal","density":"0.8","layout":{"list":"cards","nav":"rail"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /appearance = %d (%s)", rec.Code, rec.Body)
	}
	want := management.Appearance{Theme: "pluxy/paper", Mode: "dark", Plans: "metal", Density: "0.8", Layout: map[string]string{"list": "cards", "nav": "rail"}, Saved: true}
	if got := appearanceOf(t, do); !reflect.DeepEqual(got, want) {
		t.Errorf("appearance = %+v, want %+v", got, want)
	}
	if got := currentTheme(t, do); got != "pluxy/paper" {
		t.Errorf("the selected theme = %q, want pluxy/paper", got)
	}

	if rec := do(http.MethodPatch, "/appearance", `{"mode":"system","layout":{"nav":null}}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /appearance = %d (%s)", rec.Code, rec.Body)
	}
	want.Mode, want.Layout = "system", map[string]string{"list": "cards"}
	if got := appearanceOf(t, do); !reflect.DeepEqual(got, want) {
		t.Errorf("after a partial change, appearance = %+v, want %+v", got, want)
	}

	for body, why := range map[string]string{
		`{"mode":"midnight"}`:           "mode",
		`{"plans":"gold"}`:              "plans",
		`{"density":"9"}`:               "density",
		`{"layout":{"sparkle":"on"}}`:   "layout option",
		`{"layout":{"list":"grid"}}`:    "layout value",
		`{"theme":"pluxy/nonexistent"}`: "unknown theme",
		`{"colour":"red"}`:              "unknown field",
	} {
		if rec := do(http.MethodPatch, "/appearance", body); rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("PATCH /appearance %s (%s) = %d (%s), want a 4xx", body, why, rec.Code, rec.Body)
		}
	}
	if got := appearanceOf(t, do); !reflect.DeepEqual(got, want) {
		t.Errorf("refused changes altered the appearance: %+v", got)
	}

	b, err := os.ReadFile(filepath.Join(stateDir, appearanceFileName))
	if err != nil || !strings.Contains(string(b), `"cards"`) {
		t.Errorf("appearance file = %q, %v", b, err)
	}
	again := newAppearanceStore(stateDir)
	if got := again.view("pluxy/paper"); !reflect.DeepEqual(got, want) {
		t.Errorf("a core that starts again reads %+v, want %+v", got, want)
	}
}

func TestThemeListNamesTheBuiltInThemes(t *testing.T) {
	do, _ := themeAPI(t)
	rec := do(http.MethodGet, "/themes", "")
	var reply management.ThemesReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	var built []string
	for _, th := range reply.Themes {
		if th.Source == themeSourceBuiltIn {
			built = append(built, th.ID)
		}
	}
	if !slices.Equal(built, builtInThemeIDs) {
		t.Errorf("built-in themes listed = %v, want %v", built, builtInThemeIDs)
	}
	if rec := do(http.MethodPut, "/theme", `{"id":"pluxy/nonexistent"}`); rec.Code != http.StatusNotFound {
		t.Errorf("PUT /theme pluxy/nonexistent = %d, want 404", rec.Code)
	}
}

func TestAppearanceChoicesMatchTheUIKit(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "ui", "kit", "theme", "contract.ts"))
	if err != nil {
		t.Skipf("the UI kit is not here: %v", err)
	}
	quoted := regexp.MustCompile(`"([a-z0-9-]+)"`)
	values := func(list string) []string {
		var out []string
		for _, m := range quoted.FindAllStringSubmatch(list, -1) {
			out = append(out, m[1])
		}
		return out
	}
	looks := regexp.MustCompile(`TIER_LOOKS = \[([^\]]*)\]`).FindSubmatch(src)
	if looks == nil || !slices.Equal(values(string(looks[1])), planLooks) {
		t.Errorf("plan looks in contract.ts = %q, core has %v", looks, planLooks)
	}
	layout := regexp.MustCompile(`(?s)export const LAYOUT = \{(.*?)\} as const`).FindSubmatch(src)
	if layout == nil {
		t.Fatal("LAYOUT is not in contract.ts")
	}
	found := map[string][]string{}
	for _, m := range regexp.MustCompile(`(\w+): \[([^\]]*)\]`).FindAllStringSubmatch(string(layout[1]), -1) {
		found[m[1]] = values(m[2])
	}
	if !reflect.DeepEqual(found, layoutChoices) {
		t.Errorf("layout options in contract.ts = %v, core has %v", found, layoutChoices)
	}
}

func TestAnAppearanceThatCannotBeSavedIsRefusedAndNamed(t *testing.T) {
	c, _ := startCoreWith(t, managementTestConfig)
	h := c.Management()
	patch := func(body string) *httptest.ResponseRecorder {
		return manageCall(t, h, http.MethodPatch, "/appearance", body)
	}
	if rec := patch(`{"theme":"pluxy/paper","mode":"dark","layout":{"list":"cards"}}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /appearance = %d (%s)", rec.Code, rec.Body)
	}
	state := StateDir(c.opts.ConfigPath)
	file := filepath.Join(state, appearanceFileName)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(file, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if rec := patch(`{"theme":"pluxy/terminal","mode":"light","layout":{"list":null}}`); rec.Code != http.StatusInternalServerError {
		t.Errorf("a change that could not be saved = %d (%s), want 500", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(state, "themes", themeCurrentFile)); err != nil || strings.TrimSpace(string(b)) != "pluxy/paper" {
		t.Errorf("saved theme after failed change = %q, %v, want pluxy/paper", b, err)
	}
	if a := c.appearance.view(""); a.Mode != "dark" || a.Layout["list"] != "cards" {
		t.Errorf("a change that could not be saved is shown: %+v", a)
	}
}
