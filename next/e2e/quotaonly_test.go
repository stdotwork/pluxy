package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func quotaReaderPackage(t *testing.T, id string) string {
	t.Helper()
	return quotaReaderPackageAt(t, id, "0.1.0", "")
}

func quotaReaderPackageAt(t *testing.T, id, version, title string) string {
	t.Helper()
	dir := testPackageID(t, id, version)
	if err := os.WriteFile(filepath.Join(dir, "quota-reader"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if title != "" {
		path := filepath.Join(dir, "pluxy-extension.json")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		m["title"] = title
		if b, err = json.Marshal(m); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func accountListed(t *testing.T, base, id string) (mgmt.Account, bool) {
	t.Helper()
	var listed mgmt.AccountsReply
	if code := manage(t, base, http.MethodGet, "/accounts", nil, &listed); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	i := slices.IndexFunc(listed.Accounts, func(a mgmt.Account) bool { return a.ID == id })
	if i < 0 {
		return mgmt.Account{}, false
	}
	return listed.Accounts[i], true
}

func waitListedAccount(t *testing.T, base, id string) mgmt.Account {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if a, ok := accountListed(t, base, id); ok {
			return a
		}
		if time.Now().After(deadline) {
			t.Fatalf("account %s was never listed", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestQuotaOnlyAccountsShowQuotaAndTakeNoRequests(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/quota", "0.1.0")
	reader := quotaReaderPackage(t, "test/reader")
	logPath := filepath.Join(t.TempDir(), "generate.log")
	settings := map[string]any{"generate_log": logPath}
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{
			map[string]any{"id": "watched", "quota_only": true, "priority": 5, "models": []string{"plain"}, "settings": settings},
			map[string]any{"id": "working", "models": []string{"plain"}, "settings": settings},
			map[string]any{"id": "solo", "quota_only": true, "models": []string{"solo-model"}, "settings": settings},
		}},
	})
	served := func() []string {
		b, err := os.ReadFile(logPath)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Fields(string(b))
	}

	for _, id := range []string{"watched", "solo"} {
		a, ok := accountListed(t, base, id)
		if !ok || !a.QuotaOnly {
			t.Errorf("GET /accounts lists %s as %+v, want quota_only", id, a)
		}
		var q mgmt.QuotaReply
		if code := manage(t, base, http.MethodGet, "/accounts/"+id+"/quota", nil, &q); code != http.StatusOK || q.Quota == nil || len(q.Quota.Limits) == 0 {
			t.Errorf("GET /accounts/%s/quota: %d %+v", id, code, q)
		}
	}
	if a, _ := accountListed(t, base, "working"); a.QuotaOnly {
		t.Errorf("working is listed as quota_only")
	}

	for range 3 {
		postOK(t, base, `{"model":"plain","messages":[{"role":"user","content":"hi"}]}`)
	}
	if got := served(); !slices.Equal(got, []string{"working", "working", "working"}) {
		t.Errorf("requests went to %v, want working alone", got)
	}
	code, body := ask(t, base, "solo-model")
	if code != http.StatusNotFound || !strings.Contains(body, `no account serves model \"solo-model\"`) {
		t.Errorf("a model only a quota-only account lists: %d %s, want 404 as for an unknown model", code, body)
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	listed, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(listed), `"plain"`) || strings.Contains(string(listed), "solo-model") {
		t.Errorf("GET /v1/models: %d %s, want plain and no solo-model", resp.StatusCode, listed)
	}
	type leftOut struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	var plan struct {
		LeftOut []leftOut `json:"left_out"`
	}
	if code := manage(t, base, http.MethodGet, "/route?model=plain", nil, &plan); code != http.StatusOK ||
		!slices.Contains(plan.LeftOut, leftOut{ID: "watched", State: "quota_only"}) {
		t.Errorf("GET /route?model=plain: %d %+v, want watched left out as quota_only", code, plan)
	}

	var installed struct {
		Package struct {
			Kinds []string `json:"kinds"`
			State string   `json:"state"`
		} `json:"package"`
	}
	if code := manage(t, base, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": reader},
		"enable": true, "allow_unverified": true}, &installed); code != http.StatusOK {
		t.Fatalf("installing the quota reader: %d %+v", code, installed)
	}
	var pkgs struct {
		Packages []struct {
			ID    string   `json:"id"`
			Kinds []string `json:"kinds"`
		} `json:"packages"`
	}
	if code := manage(t, base, http.MethodGet, "/packages", nil, &pkgs); code != http.StatusOK {
		t.Fatalf("GET /packages: %d", code)
	}
	for _, p := range pkgs.Packages {
		want := "provider"
		if p.ID == "test/reader" {
			want = "quota_reader"
		}
		if !slices.Equal(p.Kinds, []string{want}) {
			t.Errorf("package %s has kinds %v, want [%s]", p.ID, p.Kinds, want)
		}
	}

	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	signIn := []string{"--method", "browser", "--input", "redirect_url=https://localhost:1455/auth/callback?code=ok"}
	if r := runCLIStdin(t, env, "", append([]string{"account", "add", "test/reader", "--id", "read-1"}, signIn...)...); r.code != 0 {
		t.Fatalf("account add for the quota reader: %s", r)
	}
	if a := waitListedAccount(t, base, "read-1"); !a.QuotaOnly {
		t.Errorf("the quota reader's account is listed as %+v, want quota_only", a)
	}
	if code := manage(t, base, http.MethodGet, "/accounts/read-1/quota", nil, nil); code != http.StatusOK {
		t.Errorf("GET /accounts/read-1/quota: %d", code)
	}
	var refused mgmt.ErrorBody
	if code := manage(t, base, http.MethodPatch, "/accounts/read-1", map[string]any{"quota_only": false}, &refused); code != http.StatusBadRequest ||
		!strings.Contains(refused.Error.Message, "only reads quota") {
		t.Errorf("PATCH quota_only=false on the reader's account: %d %+v", code, refused)
	}
	if r := runCLI(t, env, "account", "set", "read-1", "quota_only=false"); r.code == 0 || !strings.Contains(r.stderr, "only reads quota") {
		t.Errorf("account set quota_only=false on the reader's account: %s", r)
	}
	for _, id := range []string{"watched", "read-1"} {
		if r := runCLI(t, env, "account", "test", id); r.code != 2 || !strings.Contains(r.stderr, "only shows its quota and takes no requests") {
			t.Errorf("account test %s: %s, want exit 2 and the refusal", id, r)
		}
	}
	if got := served(); len(got) != 3 {
		t.Errorf("requests went to %v, want the three to working alone", got)
	}

	var started mgmt.LoginReply
	if code := manage(t, base, http.MethodPost, "/accounts", map[string]any{"id": "later", "extension": "test/quota", "method": "api_key",
		"input": map[string]string{"api_key": "made-up-key-later"}, "quota_only": true,
		"models": []string{"plain"}, "priority": 9, "settings": settings}, &started); code != http.StatusAccepted {
		t.Fatalf("POST /accounts with quota_only: %d %+v", code, started)
	}
	if a := waitListedAccount(t, base, "later"); !a.QuotaOnly {
		t.Errorf("an account added with quota_only is listed as %+v", a)
	}
	postOK(t, base, `{"model":"plain","messages":[{"role":"user","content":"hi"}]}`)
	if got := served(); len(got) != 4 || got[3] != "working" {
		t.Errorf("requests went to %v, want working again", got)
	}
	if r := runCLI(t, env, "account", "set", "later", "quota_only=false"); r.code != 0 {
		t.Fatalf("account set later quota_only=false: %s", r)
	}
	if a, _ := accountListed(t, base, "later"); a.QuotaOnly {
		t.Errorf("later is still quota_only after account set")
	}
	postOK(t, base, `{"model":"plain","messages":[{"role":"user","content":"hi"}]}`)
	if got := served(); len(got) != 5 || got[4] != "later" {
		t.Errorf("requests went to %v, want later, the top priority, once it takes requests", got)
	}
}

func wantReaderKind(t *testing.T, base, when string) {
	t.Helper()
	var pkgs struct {
		Packages []struct {
			ID    string   `json:"id"`
			Kinds []string `json:"kinds"`
		} `json:"packages"`
	}
	if code := manage(t, base, http.MethodGet, "/packages", nil, &pkgs); code != http.StatusOK {
		t.Fatalf("GET /packages: %d", code)
	}
	if i := slices.IndexFunc(pkgs.Packages, func(p struct {
		ID    string   `json:"id"`
		Kinds []string `json:"kinds"`
	}) bool {
		return p.ID == "test/reader"
	}); i < 0 || !slices.Equal(pkgs.Packages[i].Kinds, []string{"quota_reader"}) {
		t.Errorf("%s: GET /packages = %+v, want test/reader as a quota_reader", when, pkgs.Packages)
	}
}

func wantQuotaReader(t *testing.T, base, when string) {
	t.Helper()
	wantReaderKind(t, base, when)
	if a, ok := accountListed(t, base, "read-1"); !ok || !a.QuotaOnly {
		t.Errorf("%s: read-1 is listed as %+v, want quota_only", when, a)
	}
	var refused mgmt.ErrorBody
	if code := manage(t, base, http.MethodPatch, "/accounts/read-1", map[string]any{"quota_only": false}, &refused); code != http.StatusBadRequest ||
		!strings.Contains(refused.Error.Message, "only reads quota") {
		t.Errorf("%s: PATCH quota_only=false: %d %+v", when, code, refused)
	}
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	if r := runCLI(t, env, "account", "set", "read-1", "quota_only=false"); r.code == 0 || !strings.Contains(r.stderr, "only reads quota") {
		t.Errorf("%s: account set quota_only=false: %s", when, r)
	}
}

func TestATurnedOffQuotaReaderStaysAQuotaReader(t *testing.T) {
	t.Parallel()
	reader := quotaReaderPackage(t, "test/reader")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeConfig(t, path, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
	})
	bin := filepath.Join(binDir, "pluxy")
	base, _, stop, err := startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	if code := manage(t, base, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": reader},
		"enable": true, "allow_unverified": true}, nil); code != http.StatusOK {
		t.Fatalf("installing the quota reader: %d", code)
	}
	signIn := []string{"--method", "browser", "--input", "redirect_url=https://localhost:1455/auth/callback?code=ok"}
	if r := runCLIStdin(t, []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}, "",
		append([]string{"account", "add", "test/reader", "--id", "read-1"}, signIn...)...); r.code != 0 {
		t.Fatalf("account add for the quota reader: %s", r)
	}
	waitListedAccount(t, base, "read-1")
	if code := manage(t, base, http.MethodPost, "/packages/test/reader/disable", nil, nil); code != http.StatusOK {
		t.Fatalf("turning the quota reader off: %d", code)
	}
	var route struct {
		Account      string `json:"account"`
		ProvidersOff []struct {
			Provider, State string
			Accounts        []string
		} `json:"providers_off"`
	}
	if code := manage(t, base, http.MethodGet, "/route?model=m&account=read-1", nil, &route); code != http.StatusOK ||
		route.Account != "read-1" || len(route.ProvidersOff) != 1 || route.ProvidersOff[0].Provider != "test/reader" ||
		route.ProvidersOff[0].State != "turned_off" || !slices.Equal(route.ProvidersOff[0].Accounts, []string{"read-1"}) {
		t.Errorf("GET /route pinned to an account whose provider is off: %d %+v", code, route)
	}
	wantQuotaReader(t, base, "turned off")
	stop()
	base, _, _, err = startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	wantQuotaReader(t, base, "turned off, after a restart")
}

func TestAnUpdatedTurnedOffQuotaReaderStaysAQuotaReader(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeConfig(t, path, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
	})
	bin := filepath.Join(binDir, "pluxy")
	base, _, stop, err := startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	install := func(source string) {
		t.Helper()
		if code := manage(t, base, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": source},
			"enable": false, "replace": true, "allow_unverified": true}, nil); code != http.StatusOK {
			t.Fatalf("installing %s: %d", source, code)
		}
	}
	if code := manage(t, base, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": quotaReaderPackage(t, "test/reader")},
		"enable": true, "allow_unverified": true}, nil); code != http.StatusOK {
		t.Fatalf("installing the quota reader: %d", code)
	}
	signIn := []string{"--method", "browser", "--input", "redirect_url=https://localhost:1455/auth/callback?code=ok"}
	if r := runCLIStdin(t, []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}, "",
		append([]string{"account", "add", "test/reader", "--id", "read-1"}, signIn...)...); r.code != 0 {
		t.Fatalf("account add for the quota reader: %s", r)
	}
	waitListedAccount(t, base, "read-1")
	if code := manage(t, base, http.MethodPost, "/packages/test/reader/disable", nil, nil); code != http.StatusOK {
		t.Fatalf("turning the quota reader off: %d", code)
	}
	wantQuotaReader(t, base, "turned off")

	install(quotaReaderPackageAt(t, "test/reader", "0.2.0", ""))
	wantQuotaReader(t, base, "turned off and updated to a new version")

	install(quotaReaderPackageAt(t, "test/reader", "0.2.0", "Reader, changed"))
	wantQuotaReader(t, base, "turned off and replaced by a changed copy of the same version")

	stop()
	base, _, _, err = startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	wantQuotaReader(t, base, "turned off, updated and restarted")
}

func TestAQuotaReaderInstalledTurnedOffIsAQuotaReader(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeConfig(t, path, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
	})
	bin := filepath.Join(binDir, "pluxy")
	base, _, stop, err := startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	if code := manage(t, base, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": quotaReaderPackage(t, "test/reader")},
		"enable": false, "allow_unverified": true}, nil); code != http.StatusOK {
		t.Fatalf("installing the quota reader turned off: %d", code)
	}
	wantReaderKind(t, base, "installed turned off")
	stop()
	base, _, _, err = startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	wantReaderKind(t, base, "installed turned off, after a restart")
}

func TestTurningAQuotaReaderOnChecksItAgain(t *testing.T) {
	t.Parallel()
	reader := quotaReaderPackage(t, "test/reader")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeConfig(t, path, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
	})
	base, _, _, err := startCoreStoppable(t, filepath.Join(binDir, "pluxy"), "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	if code := manage(t, base, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": reader},
		"enable": true, "allow_unverified": true}, nil); code != http.StatusOK {
		t.Fatalf("installing the quota reader: %d", code)
	}
	if code := manage(t, base, http.MethodPost, "/packages/test/reader/disable", nil, nil); code != http.StatusOK {
		t.Fatalf("turning the quota reader off: %d", code)
	}
	if err := os.Remove(filepath.Join(dir, "packages", "test", "reader", "0.1.0", "quota-reader")); err != nil {
		t.Fatal(err)
	}
	var turnedOn struct {
		Package struct {
			Kinds []string `json:"kinds"`
		} `json:"package"`
	}
	if code := manage(t, base, http.MethodPost, "/packages/test/reader/enable", nil, &turnedOn); code != http.StatusOK {
		t.Fatalf("turning the package on: %d", code)
	}
	if !slices.Equal(turnedOn.Package.Kinds, []string{"provider"}) {
		t.Errorf("the package turned on after its program began to generate has kinds %v, want [provider]", turnedOn.Package.Kinds)
	}
}
