package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/devin/devintest"
)

type leakRun struct {
	status    int
	body      string
	logs      *coreLog
	lastError string
	reqLog    string
}

func (r leakRun) shows(s string, inLog bool) []string {
	var where []string
	if strings.Contains(r.body, s) {
		where = append(where, "the client's error")
	}
	if r.logs.contains(s) {
		where = append(where, "core's log")
	}
	if strings.Contains(r.lastError, s) {
		where = append(where, "the account's last error")
	}
	if inLog && strings.Contains(r.reqLog, s) {
		where = append(where, "the request log")
	}
	return where
}

func (r leakRun) wantNoPart(t *testing.T, parts ...string) {
	t.Helper()
	r.want(t, false, parts)
}

func (r leakRun) wantNoSecret(t *testing.T, secrets ...string) {
	t.Helper()
	r.want(t, true, secrets)
}

func (r leakRun) want(t *testing.T, inLog bool, parts []string) {
	t.Helper()
	for _, p := range parts {
		if where := r.shows(p, inLog); len(where) > 0 {
			t.Errorf("%q reaches %s\nclient: %.600s\nlast error: %s", p, strings.Join(where, ", "), r.body, r.lastError)
		}
	}
}

func runLeak(t *testing.T, manifest, model string, credential, fields, settings map[string]any) leakRun {
	t.Helper()
	account := map[string]any{"id": "leak-1", "models": []string{model}, "settings": settings, "credential": credential}
	for k, v := range fields {
		account[k] = v
	}
	base, path, logs := runCoreArgs(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"logs":           map[string]any{"request_log": true},
		"extension":      map[string]any{"manifest": manifest, "accounts": []any{account}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r := leakRun{status: resp.StatusCode, body: string(b), logs: logs}
	if a := getAccount(t, base, "leak-1"); a.LastError != nil {
		r.lastError = a.LastError.Code + ": " + a.LastError.Message
	}
	logs.settle(t, base)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "logs", "v1-chat-completions-*.log"))
		if len(matches) == 1 {
			raw, _ := os.ReadFile(matches[0])
			if r.reqLog = string(raw); strings.Contains(r.reqLog, "=== RESPONSE ===") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("request logs: %v", matches)
		}
	}
	if !strings.Contains(r.reqLog, "=== UPSTREAM") {
		t.Fatalf("the request log has no upstream capture:\n%s", r.reqLog)
	}
	return r
}

func runDevinLeak(t *testing.T, token string, fields map[string]any, answer http.HandlerFunc) leakRun {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		answer(w, r)
	}))
	t.Cleanup(up.Close)
	return runLeak(t, filepath.Join(binDir, "devin", "pluxy-extension.json"), "m-devin",
		map[string]any{"kind": "api_key", "api_key": token}, fields, map[string]any{"base_url": up.URL})
}

func jsonRefusal(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func trailerRefusal(code, message string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		devintest.Reply(w, devintest.End(code, message))
	}
}

func TestDevinBareJWTStaysSecret(t *testing.T) {
	t.Parallel()
	token := "devin-session-token$" + devinJWT
	for _, tc := range []struct {
		name   string
		answer http.HandlerFunc
	}{
		{"refusal body", jsonRefusal(http.StatusUnauthorized, `{"code":"unauthenticated","message":"invalid JWT `+devinJWT+`"}`)},
		{"end frame", trailerRefusal("unauthenticated", "invalid JWT "+devinJWT)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runDevinLeak(t, token, nil, tc.answer)
			if r.status != http.StatusServiceUnavailable {
				t.Errorf("status %d, want 503: %s", r.status, r.body)
			}
			r.wantNoSecret(t, devinJWT, devinJWT[40:80])
			if !strings.Contains(r.body, "invalid JWT [redacted]") {
				t.Errorf("the client's error does not say what Devin said: %s", r.body)
			}
		})
	}
}

func TestDevinConnectMessageIsCleaned(t *testing.T) {
	t.Parallel()
	token := "devin-session-token$" + devinJWT
	piece := devinJWT[37:57]
	for _, tc := range []struct {
		name   string
		answer http.HandlerFunc
	}{
		{"refusal body", jsonRefusal(http.StatusBadRequest, `{"code":"invalid_argument","message":"bad token `+piece+`... (truncated)"}`)},
		{"end frame", trailerRefusal("invalid_argument", "bad token "+piece+"... (truncated)")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runDevinLeak(t, token, nil, tc.answer)
			if r.status != http.StatusBadRequest {
				t.Errorf("status %d, want 400: %s", r.status, r.body)
			}
			r.wantNoPart(t, piece[:12], piece[8:])
			if !strings.Contains(r.body, "bad token [redacted] (truncated)") {
				t.Errorf("the client's error does not carry the cleaned message: %s", r.body)
			}
		})
	}
}

func TestDevinAccountSecretPiecesAreCleaned(t *testing.T) {
	t.Parallel()
	const gwKey = "Gw5Rt8Yu1Io4Pa7Sd0Fg3Hj6Kl9"
	t.Run("header", func(t *testing.T) {
		r := runDevinLeak(t, "devin-session-token$"+devinJWT, map[string]any{"headers": map[string]string{"X-Gateway-Key": gwKey}},
			textRefusal("gateway rejected key "+gwKey[:14]+"... (truncated)"))
		r.wantNoPart(t, gwKey[:14])
		if !strings.Contains(r.body, "gateway rejected key [redacted] (truncated)") {
			t.Errorf("the client's error does not carry the cleaned text: %s", r.body)
		}
	})
	t.Run("proxy", func(t *testing.T) {
		const user, pass = "u3Rf6Tg9Yh2Uj5", "p8Ik1Ol4Pz7Xc0Vb3Nm"
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "proxy rejected credentials for "+user[:9]+": "+pass[:10]+"...")
		}))
		t.Cleanup(proxy.Close)
		proxyURL := "http://" + user + ":" + pass + "@" + strings.TrimPrefix(proxy.URL, "http://")
		r := runLeak(t, filepath.Join(binDir, "devin", "pluxy-extension.json"), "m-devin",
			map[string]any{"kind": "api_key", "api_key": "devin-session-token$" + devinJWT},
			map[string]any{"proxy_url": proxyURL},
			map[string]any{"base_url": "http://" + net.JoinHostPort(proxiedHost, "80")})
		r.wantNoPart(t, user[:9], pass[:10])
		if !strings.Contains(r.body, "proxy rejected credentials for [redacted]: [redacted]") {
			t.Errorf("the client's error does not carry the cleaned text: %s", r.body)
		}
	})
}

func TestDevinEscapedPieceIsCleaned(t *testing.T) {
	t.Parallel()
	piece := devinJWT[40:60]
	var pct, uni strings.Builder
	for i := range len(piece) {
		fmt.Fprintf(&pct, "%%%02X", piece[i])
		fmt.Fprintf(&uni, `\u%04x`, piece[i])
	}
	for _, tc := range []struct{ name, body, want string }{
		{"percent", "redirected to https://auth.example/?t=" + pct.String() + " and refused", "[redacted] and refused"},
		{"json escapes", "upstream said: bad token " + uni.String() + " refused", "bad token [redacted] refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runDevinLeak(t, "devin-session-token$"+devinJWT, nil, textRefusal(tc.body))
			r.wantNoPart(t, pct.String()[:30], uni.String()[:30])
			if !strings.Contains(r.body, tc.want) {
				t.Errorf("the client's error does not carry %q: %s", tc.want, r.body)
			}
		})
	}
}

func TestAccountHeaderTokenStaysSecret(t *testing.T) {
	t.Parallel()
	const gwToken = "gw0Bearer7Tk4Lm1Qz8Wx5Rv2"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		tok := strings.TrimPrefix(r.Header.Get("X-Gateway-Auth"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"gateway token `+tok+` is not valid","type":"invalid_request_error","code":"bad_gateway_token"}}`)
	}))
	t.Cleanup(up.Close)
	r := runLeak(t, filepath.Join(binDir, "pluxy-extension.json"), "gpt-leak",
		map[string]any{"kind": "api_key", "api_key": "sk-leak-e2e-0123456789"},
		map[string]any{"headers": map[string]string{"X-Gateway-Auth": "Bearer " + gwToken}},
		map[string]any{"base_url": up.URL + "/v1"})
	if r.status != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503: %s", r.status, r.body)
	}
	r.wantNoSecret(t, gwToken)
	if !strings.Contains(r.body, "gateway token [redacted] is not valid") {
		t.Errorf("the client's error does not say what the upstream said: %s", r.body)
	}
}
