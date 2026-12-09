package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestJSONErrorsAreAlwaysTheEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		want       string
		exit       int
	}{
		{"an HTML page from a proxy", "<html><body>502 Bad Gateway</body></html>", http.StatusBadGateway,
			`{"error":{"code":"failed","message":"core answered 502 Bad Gateway"}}`, exitFailed},
		{"JSON that is not core's error", `{"error":"upstream down"}`, http.StatusServiceUnavailable,
			`{"error":{"code":"failed","message":"core answered 503 Service Unavailable"}}`, exitFailed},
		{"an empty 401", "", http.StatusUnauthorized,
			`{"error":{"code":"failed","message":"core answered 401 Unauthorized"}}`, exitRefused},
		{"core's error with more members, on several lines", "{\n  \"error\": {\"code\": \"quota\", \"message\": \"used up\", \"retry_after_ms\": 5}\n}\n", http.StatusBadGateway,
			`{"error":{"code":"quota","message":"used up","retry_after_ms":5}}`, exitFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, errOut, code := runAgainstReply(t, tc.status, tc.body, "status", "--json")
			if code != tc.exit || out != "" || errOut != tc.want+"\n" {
				t.Errorf("exit %d (want %d), stdout %q, stderr %q, want %q", code, tc.exit, out, errOut, tc.want)
			}
			var env struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal([]byte(errOut), &env); err != nil || env.Error.Code == "" || env.Error.Message == "" {
				t.Errorf("stderr %q is not an error envelope with a code and a message: %v", errOut, err)
			}
		})
	}
}

func TestHumanErrorsCarryNoMachineCode(t *testing.T) {
	_, errOut, code := runAgainstReply(t, http.StatusConflict, apiError("conflict", "the config changed since it was read"), "settings", "set", "routing.strategy=fill-first")
	if code != exitChange || errOut != "pluxy: the config changed since it was read\n" {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}

func TestARefusedKeyIsToldApartByWhetherOneWasSent(t *testing.T) {
	_, errOut, code := runAgainstReply(t, http.StatusUnauthorized, apiError("unauthorized", "that key opens nothing here"), "status")
	if code != exitRefused || !strings.Contains(errOut, "wrong management key for ") || strings.Contains(errOut, "opens nothing") {
		t.Errorf("exit %d, stderr %q, want the wrong-key hint whatever core's sentence says", code, errOut)
	}
}

func TestAChainStepNoAccountServesPointsAtTheModelList(t *testing.T) {
	_, errOut, code := runAgainstReply(t, http.StatusUnprocessableEntity, apiError("unserved", "chain c: step 1, m: no account serves it"), "chain", "set", "c", "m")
	if code != exitChange || errOut != "pluxy: chain c: step 1, m: no account serves it; pluxy model list shows the models and the accounts that serve them\n" {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	_, errOut, _ = runAgainstReply(t, http.StatusUnprocessableEntity, apiError("refused", "chain c: step 1 names the provider \"x\""), "chain", "set", "c", "m")
	if strings.Contains(errOut, "pluxy model list") {
		t.Errorf("a refusal for another reason got the model list hint: %q", errOut)
	}
}
