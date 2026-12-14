package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func statusCore(api int, version string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api > 0 {
			w.Header().Set(management.APIHeader, strconv.Itoa(api))
		}
		if version != "" {
			w.Header().Set(management.VersionHeader, version)
		}
		w.Write([]byte(`{"version":"` + version + `","management_api":` + strconv.Itoa(api) + `}` + "\n"))
	}))
}

func TestCLIWarnsWhenCoreSpeaksAnotherManagementAPI(t *testing.T) {
	for _, c := range []struct {
		name    string
		api     int
		warning string
	}{
		{"core newer", management.APIVersion + 1, "is newer than this pluxy"},
		{"core older", management.OldestAPIVersion - 1, "is older than this pluxy"},
		{"same", management.APIVersion, ""},
		{"no header", 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := statusCore(c.api, "9.9.9")
			defer srv.Close()
			_, errOut, code := runLogs(srv, false, "status")
			if code != 0 {
				t.Fatalf("status exited %d: %q", code, errOut)
			}
			if c.warning == "" {
				if errOut != "" {
					t.Fatalf("stderr = %q, want nothing", errOut)
				}
				return
			}
			if strings.Count(errOut, "\n") != 1 || !strings.HasPrefix(errOut, "pluxy: warning: the core at "+srv.URL) ||
				!strings.Contains(errOut, c.warning) || !strings.Contains(errOut, "pluxy 9.9.9, management API "+strconv.Itoa(c.api)) ||
				!strings.Contains(errOut, "management API "+strconv.Itoa(management.APIVersion)) {
				t.Errorf("stderr = %q, want one warning line naming both sides and that %s", errOut, c.warning)
			}
		})
	}
}

func TestCLIWarnsOncePerCommandAndKeepsJSONStdoutPure(t *testing.T) {
	srv := statusCore(management.APIVersion+1, "9.9.9")
	defer srv.Close()
	out, errOut, code := runLogs(srv, false, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json exited %d: %q", code, errOut)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil || v["management_api"] == nil {
		t.Errorf("stdout %q is not core's JSON reply: %v", out, err)
	}
	var w struct {
		Warning struct{ Code, Message string }
	}
	if err := json.Unmarshal([]byte(errOut), &w); err != nil || w.Warning.Code != "management_api_mismatch" ||
		!strings.Contains(w.Warning.Message, "is newer than this pluxy") || strings.Count(errOut, "\n") != 1 {
		t.Errorf("stderr %q is not one JSON warning object: %v", errOut, err)
	}
}

func TestStatusNamesThisPluxyWhenItIsNotCores(t *testing.T) {
	for _, c := range []struct {
		own, core string
		want      bool
	}{
		{"1.2.3", "1.2.4", true},
		{"1.2.3", "1.2.3", false},
		{"", "1.2.3", false},
	} {
		var out strings.Builder
		printStatus(&invocation{stdout: &out, ownVersion: c.own}, management.Status{Version: c.core})
		if got := strings.Contains(out.String(), "this pluxy is "+c.own+"\n"); got != c.want {
			t.Errorf("own %q, core %q: status %q, names this pluxy = %v, want %v", c.own, c.core, out.String(), got, c.want)
		}
	}
}
