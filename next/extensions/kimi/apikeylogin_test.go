package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func apiKeyCall(base, key string) sdk.LoginCall {
	raw, _ := json.Marshal(map[string]string{"base_url": base})
	return sdk.LoginCall{Method: "api_key", Account: protocol.Account{Settings: raw}, Input: map[string]string{"api_key": key}}
}

func TestAPIKeyLoginHost(t *testing.T) {
	for _, wire := range []string{"chat", "messages", "gemini"} {
		t.Run(wire, func(t *testing.T) {
			var requests, keys atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" || r.Header.Get("X-Goog-Api-Key") != "" {
					keys.Add(1)
				}
			}))
			defer other.Close()
			redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
			}))
			defer redirect.Close()
			call := apiKeyCall(redirect.URL, "made-up-login-key")
			call.Input["wire_api"] = wire
			_, err := login(context.Background(), call, nil)
			if err == nil || requests.Load() != 0 || keys.Load() != 0 {
				t.Fatalf("cross-port redirect: error %v, requests %d, keys %d", err, requests.Load(), keys.Load())
			}
		})
	}
	t.Run("same origin", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if !strings.HasSuffix(r.URL.Path, "/") {
				http.Redirect(w, r, r.URL.Path+"/", http.StatusTemporaryRedirect)
				return
			}
			if r.Header.Get("Authorization") != "Bearer made-up-login-key" {
				t.Error("redirect lost key")
			}
		}))
		defer srv.Close()
		_, err := login(context.Background(), apiKeyCall(srv.URL, "made-up-login-key"), nil)
		if err != nil || calls.Load() != 2 {
			t.Fatalf("same-origin redirect: error %v, requests %d", err, calls.Load())
		}
	})
}

func TestAPIKeyLoginError(t *testing.T) {
	const key = "made-up-login-key"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "rejected " + key + " " + strings.Repeat("filler ", 500), "type": "invalid_key"}})
	}))
	defer srv.Close()
	_, err := login(context.Background(), apiKeyCall(srv.URL, "  "+key+"  "), nil)
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeAuth {
		t.Fatalf("error = %v", err)
	}
	raw, _ := json.Marshal(e)
	if strings.Contains(string(raw), key) || len([]rune(e.Message)) > sdk.MaxLoginText+1 || !strings.Contains(e.Message, "rejected") {
		t.Fatalf("unsafe error: %s", raw)
	}
	if len(e.Raw) != 0 {
		t.Fatal("login error keeps raw upstream body")
	}
}

func TestAPIKeyLoginLimits(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	_, err := login(context.Background(), apiKeyCall(srv.URL, "   "), nil)
	if err == nil || calls.Load() != 0 {
		t.Fatal("empty key reached upstream")
	}
	_, err = login(context.Background(), apiKeyCall(srv.URL, "made-up-login-key"), nil)
	var e *llm.Error
	if !errors.As(err, &e) || e.Retryable {
		t.Fatalf("5xx login error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = login(ctx, apiKeyCall(srv.URL, "made-up-login-key"), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestAPIKeyLoginAnswerIsNotRetryable(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		code      string
		retryable bool
	}{
		{"rate limit", 429, `{"error":{"message":"Rate limit reached","type":"rate_limit_reached_error"}}`, llm.CodeRateLimit, false},
		{"quota", 429, `{"error":{"message":"You exceeded your current quota","type":"exceeded_current_quota_error"}}`, llm.CodeQuota, false},
		{"suspended account", 403, `{"error":{"message":"Your account has been suspended","type":"permission_error"}}`, llm.CodeAccountClosed, false},
		{"disabled account", 400, `{"error":{"message":"This account has been disabled"}}`, llm.CodeAccountClosed, false},
		{"model not found", 404, `{"error":{"message":"gone","code":"model_not_found"}}`, llm.CodeNotFound, false},
		{"overloaded", 503, `{"error":{"message":"overloaded"}}`, llm.CodeUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			_, err := login(context.Background(), apiKeyCall(srv.URL, "made-up-login-key"), nil)
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Retryable != tc.retryable {
				t.Fatalf("error = %+v, want code %s retryable %v", err, tc.code, tc.retryable)
			}
		})
	}
}
