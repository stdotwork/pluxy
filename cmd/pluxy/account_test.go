package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type fakeAccountCore struct {
	mu           sync.Mutex
	srv          *httptest.Server
	logins       map[string]*fakeAccountLogin
	nextLogin    int
	historyQuery string
	starts       []map[string]any
	relogins     []map[string]any
	inputs       []map[string]string
	cancelled    []string
	patched      []map[string]any
	removed      []string
	imports      []management.AuthImportRequest
	vertices     []string
	failDelete   bool
	deleteDelay  time.Duration
	onCreate     func(*fakeAccountLogin)
	firstLabel   string
	resetCalls   []map[string]any
	resetStatus  int
	cancelsMove  bool
	linked       bool
}

type fakeAccountLogin struct {
	account, method, state string
	prompt                 map[string]any
	reason                 string
	polls                  int
	failPolls              int
	failInputs             int
	failStatus             int
	failMessage            string
	remote                 bool
	gone                   bool
	doneAfter              int
	expireAfter            int
	late                   func()
	onPoll                 func(*fakeAccountLogin)
	onInput                func(*fakeAccountLogin, map[string]string) bool
	sameAs, code           string
	updated                int
	moveCancelled, toHome  bool
}

func (l *fakeAccountLogin) view(id string) map[string]any {
	view := map[string]any{"id": id, "account": l.account, "extension": "test/ext", "method": l.method, "state": l.state, "from_this_computer": !l.remote}
	if l.prompt != nil {
		view["prompt"] = l.prompt
	}
	if l.reason != "" {
		view["error"] = map[string]any{"code": cmp.Or(l.code, "auth"), "message": l.reason}
	}
	if l.sameAs != "" {
		view["same_as"] = l.sameAs
		view["error"] = map[string]any{"code": "same_account", "message": l.reason}
	}
	if l.moveCancelled {
		view["move_cancelled"] = true
	}
	if l.toHome {
		view["to_home"] = true
	}
	return map[string]any{"login": view}
}

const fakeRefusal = "the test provider refused this sign-in"

func newFakeAccountCore(t *testing.T) *fakeAccountCore {
	t.Helper()
	f := &fakeAccountCore{logins: map[string]*fakeAccountLogin{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAccountCore) run(args ...string) (string, string, int) {
	return f.runIn("", false, args...)
}

func (f *fakeAccountCore) runIn(stdin string, tty bool, args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": f.srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, tty)
	return out.String(), errOut.String(), code
}

func (f *fakeAccountCore) start() ([]map[string]any, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, f.cancelled
}

func (f *fakeAccountCore) sent() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inputs
}

func (f *fakeAccountCore) newLogin(account, method string, state string) string {
	f.nextLogin++
	id := fmt.Sprintf("L%d", f.nextLogin)
	l := &fakeAccountLogin{account: account, method: method, state: state, prompt: fakePrompt(method)}
	if f.onCreate != nil {
		f.onCreate(l)
	}
	f.logins[id] = l
	return id
}

func fakePrompt(method string) map[string]any {
	switch method {
	case "browser_opt":
		p := fakePrompt("browser")
		p["inputs"] = []any{map[string]any{"name": "redirect_url", "label": "Address the browser ended on", "optional": true}}
		return p
	case "browser_port":
		return fakePrompt("browser")
	case "browser":
		return map[string]any{"kind": "browser", "message": "Open the link, sign in and paste the address the browser ends on.",
			"url":    "https://login.example.test/authorize",
			"inputs": []any{map[string]any{"name": "redirect_url", "label": "Address the browser ended on"}}}
	case "device":
		return map[string]any{"kind": "device", "message": "Open the link and enter the code.",
			"user_code": "TEST-1234", "verification_uri": "https://login.example.test/device"}
	case "input":
		return map[string]any{"kind": "input", "message": "Enter the code.",
			"inputs": []any{map[string]any{"name": "code", "label": "Code"}}}
	case "ask_later":
		return map[string]any{"kind": "input", "message": "Anything to add?",
			"inputs": []any{map[string]any{"name": "note", "label": "Note", "optional": true}}}
	case "optional":
		return map[string]any{"kind": "input", "message": "Anything to add?",
			"inputs": []any{map[string]any{"name": "note", "label": "Note", "optional": true}}}
	case "secret_prompt":
		return map[string]any{"kind": "input", "message": "Enter the key.",
			"inputs": []any{map[string]any{"name": "api_key", "label": "API key", "secret": true}}}
	case "secret_and_plain":
		return map[string]any{"kind": "input", "message": "Enter the key and the address.",
			"inputs": []any{map[string]any{"name": "api_key", "label": "API key", "secret": true},
				map[string]any{"name": "base_url", "label": "Base URL"}}}
	case "switch":
		return map[string]any{"kind": "input", "message": "Paste the address the browser ended on.",
			"inputs": []any{map[string]any{"name": "url", "label": "Address"}}}
	case "back":
		return fakeSwitchPrompt()
	case "changing":
		return fakeChangingPrompt(0)
	case "req_opt":
		return map[string]any{"kind": "input", "message": "Two values.", "inputs": []any{
			map[string]any{"name": "req", "label": "Required"},
			map[string]any{"name": "opt", "label": "Optional", "optional": true}}}
	case "repeat":
		return map[string]any{"kind": "input", "message": "Enter the code.",
			"inputs": []any{map[string]any{"name": "code", "label": "Code"}}}
	case "opt_then_secret":
		return fakeSwitchPrompt()
	case "opt_then_browser":
		return fakePrompt("browser")
	case "opt_then_passphrase":
		return map[string]any{"kind": "input", "message": "Enter the passphrase.",
			"inputs": []any{map[string]any{"name": "passphrase", "label": "Passphrase", "secret": true, "optional": true}}}
	}
	return nil
}

func fakeSwitchPrompt() map[string]any {
	return map[string]any{"kind": "input", "message": "Enter the key.",
		"inputs": []any{map[string]any{"name": "api_key", "label": "API key", "secret": true}}}
}

func fakeChangingPrompt(n int) map[string]any {
	return map[string]any{"kind": "input", "message": fmt.Sprintf("Step %d.", n),
		"inputs": []any{map[string]any{"name": fmt.Sprintf("step_%d", n), "label": fmt.Sprintf("Step %d", n)}}}
}

func fakeInput(body map[string]any) map[string]string {
	out := map[string]string{}
	in, _ := body["input"].(map[string]any)
	for name, v := range in {
		if s, ok := v.(string); ok {
			out[name] = s
		}
	}
	return out
}

func (f *fakeAccountCore) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer k" {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
		return
	}
	if r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/logins/") {
		f.mu.Lock()
		delay := f.deleteDelay
		f.mu.Unlock()
		time.Sleep(delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v0/management")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	decode := func() map[string]any {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		return body
	}
	switch {
	case r.Method == http.MethodGet && path == "/login-methods":
		write(map[string]any{"extensions": []any{map[string]any{"extension": "test/ext", "methods": []any{
			map[string]any{"method": "api_key", "kind": "api_key", "label": "API key",
				"inputs": []any{map[string]any{"name": "api_key", "label": "API key", "secret": true}}},
			map[string]any{"method": "browser", "kind": "browser", "label": "Browser"},
			map[string]any{"method": "device", "kind": "device", "label": "Device"},
			map[string]any{"method": "browser_opt", "kind": "browser", "label": "Browser that can finish by itself"},
			map[string]any{"method": "browser_port", "kind": "browser", "label": "Browser with a port",
				"inputs": []any{map[string]any{"name": "callback_port", "label": "Callback port", "optional": true}}},
			map[string]any{"method": "input", "kind": "input", "label": "Code"},
			map[string]any{"method": "ask_later", "kind": "input", "label": "Asks later"},
			map[string]any{"method": "triple", "kind": "api_key", "label": "Three values",
				"inputs": []any{
					map[string]any{"name": "one", "label": cmpOr(f.firstLabel, "First")},
					map[string]any{"name": "two", "label": "Second", "optional": true},
					map[string]any{"name": "three", "label": "Third"},
				}},
			map[string]any{"method": "optional", "kind": "input", "label": "Optional note"},
			map[string]any{"method": "secret_prompt", "kind": "input", "label": "Secret prompt"},
			map[string]any{"method": "secret_and_plain", "kind": "input", "label": "A secret and a plain value"},
			map[string]any{"method": "switch", "kind": "input", "label": "Two prompts"},
			map[string]any{"method": "back", "kind": "input", "label": "A secret, then a plain value"},
			map[string]any{"method": "changing", "kind": "input", "label": "A prompt that keeps changing"},
			map[string]any{"method": "req_opt", "kind": "input", "label": "A required and an optional value"},
			map[string]any{"method": "repeat", "kind": "input", "label": "The same prompt after a wrong answer"},
			map[string]any{"method": "service_account", "kind": "api_key", "label": "Service account",
				"inputs": []any{map[string]any{"name": "service_account", "label": "Service account key", "secret": true}}},
			map[string]any{"method": "url_key", "kind": "api_key", "label": "Address and key",
				"inputs": []any{
					map[string]any{"name": "base_url", "label": "Base URL"},
					map[string]any{"name": "api_key", "label": "API key", "secret": true},
					map[string]any{"name": "quota", "label": "Quota", "optional": true},
				}},
			map[string]any{"method": "kept", "kind": "api_key", "label": "Base URL",
				"inputs": []any{map[string]any{"name": "base_url", "label": "Base URL"}}},
			map[string]any{"method": "opt_secret", "kind": "api_key", "label": "Optional then secret",
				"inputs": []any{
					map[string]any{"name": "note", "label": "Note", "optional": true},
					map[string]any{"name": "api_key", "label": "API key", "secret": true},
				}},
			map[string]any{"method": "opt_then_secret", "kind": "input", "label": "Optional start then secret prompt",
				"inputs": []any{
					map[string]any{"name": "note", "label": "Note", "optional": true},
				}},
			map[string]any{"method": "opt_then_browser", "kind": "input", "label": "Optional start then browser prompt",
				"inputs": []any{
					map[string]any{"name": "note", "label": "Note", "optional": true},
				}},
			map[string]any{"method": "opt_then_passphrase", "kind": "input", "label": "Optional start then optional secret prompt",
				"inputs": []any{
					map[string]any{"name": "note", "label": "Note", "optional": true},
				}},
		}}}})
	case r.Method == http.MethodPost && path == "/accounts":
		body := decode()
		f.starts = append(f.starts, body)
		id, _ := body["id"].(string)
		method, _ := body["method"].(string)
		if id == "taken" {
			w.WriteHeader(http.StatusConflict)
			write(map[string]any{"error": map[string]any{"code": "conflict", "message": "an account with this ID already exists"}})
			return
		}
		switch method {
		case "api_key", "kept", "service_account", "triple", "opt_secret":
			login := fmt.Sprintf("A%d", len(f.starts))
			state, reason := "done", ""
			switch {
			case method == "api_key" && fakeInput(body)["api_key"] == "bad-key":
				state, reason = "failed", "the test provider refused this key"
			case method == "service_account" && !json.Valid([]byte(fakeInput(body)["service_account"])):
				state, reason = "failed", "the service account key is not JSON"
			}
			l := &fakeAccountLogin{account: id, method: method, state: state, reason: reason}
			if method == "api_key" && fakeInput(body)["api_key"] == "same-key" {
				l.state, l.reason, l.sameAs = "failed", `this sign-in is for account "Work", which pluxy already has`, "work"
			}
			if method == "api_key" && fakeInput(body)["api_key"] == "home-key" {
				l.state, l.code, l.reason = "failed", "same_account", `this sign-in is for account "Work", which your home already lends to this pluxy`
			}
			l.toHome = f.linked && body["only_here"] != true
			f.logins[login] = l
			if l.sameAs != "" || l.code != "" || l.toHome {
				write(l.view(login))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": map[string]any{"id": login, "account": id, "extension": "test/ext",
				"method": method, "state": state}})
			return
		}
		id = f.newLogin(id, method, management.LoginPending)
		w.WriteHeader(http.StatusAccepted)
		write(f.logins[id].view(id))
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/accounts/") && strings.HasSuffix(path, "/login"):
		body := decode()
		f.relogins = append(f.relogins, body)
		account := strings.TrimSuffix(strings.TrimPrefix(path, "/accounts/"), "/login")
		method, _ := body["method"].(string)
		state := management.LoginPending
		if method == "api_key" || method == "kept" {
			state = "done"
		}
		id := f.newLogin(account, method, state)
		if state != management.LoginPending {
			f.logins[id].prompt = nil
		}
		f.logins[id].moveCancelled = f.cancelsMove
		w.WriteHeader(http.StatusAccepted)
		write(f.logins[id].view(id))
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/logins/"):
		id := strings.TrimPrefix(path, "/logins/")
		l, ok := f.logins[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			write(map[string]any{"error": map[string]any{"code": "not_found", "message": "no such login"}})
			return
		}
		if l.failPolls > 0 {
			l.failPolls--
			w.WriteHeader(http.StatusInternalServerError)
			write(map[string]any{"error": map[string]any{"code": "failed", "message": "the sign-in cannot be read now"}})
			return
		}
		if l.gone {
			w.WriteHeader(http.StatusNotFound)
			write(map[string]any{"error": map[string]any{"code": "not_found", "message": "no such login"}})
			return
		}
		l.polls++
		if l.state == management.LoginPending && l.method == "device" && l.polls >= 1 {
			l.state, l.prompt = "done", nil
		}
		if l.state == management.LoginPending && l.method == "switch" && l.polls == 1 {
			l.prompt = fakeSwitchPrompt()
		}
		if l.state == management.LoginPending && l.method == "ask_later" && l.polls == 1 {
			l.prompt = map[string]any{"kind": "input", "message": "Enter the code.",
				"inputs": []any{map[string]any{"name": "code", "label": "Code"}}}
		}
		if l.state == management.LoginPending && l.method == "changing" {
			if l.polls >= 4 {
				l.state, l.prompt = "done", nil
			} else {
				l.prompt = fakeChangingPrompt(l.polls)
			}
		}
		if l.doneAfter > 0 && l.polls >= l.doneAfter {
			l.state, l.prompt = "done", nil
		}
		if l.expireAfter > 0 && l.polls >= l.expireAfter {
			l.state, l.prompt = "cancelled", nil
		}
		if l.onPoll != nil {
			l.onPoll(l)
		}
		view := l.view(id)
		if l.late != nil {
			late := l.late
			l.late = nil
			late()
		}
		write(view)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/logins/") && strings.HasSuffix(path, "/update-account"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/logins/"), "/update-account")
		l, ok := f.logins[id]
		if !ok || l.sameAs == "" {
			w.WriteHeader(http.StatusConflict)
			write(map[string]any{"error": map[string]any{"code": "conflict", "message": "nothing to put"}})
			return
		}
		l.updated++
		l.state, l.account, l.reason, l.sameAs = "done", l.sameAs, "", ""
		write(l.view(id))
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/logins/") && strings.HasSuffix(path, "/input"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/logins/"), "/input")
		body := decode()
		in := fakeInput(body)
		l, ok := f.logins[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if l.failInputs > 0 {
			l.failInputs--
			w.WriteHeader(cmp.Or(l.failStatus, http.StatusUnprocessableEntity))
			write(map[string]any{"error": map[string]any{"code": "invalid_request", "message": cmpOr(l.failMessage, "the test core did not take that value")}})
			return
		}
		f.inputs = append(f.inputs, in)
		if l.onInput != nil && l.onInput(l, in) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		switch l.method {
		case "browser", "browser_opt", "browser_port":
			switch {
			case strings.Contains(in["redirect_url"], "code=ok"):
				l.state, l.prompt = "done", nil
			case strings.Contains(in["redirect_url"], "code=bad"):
				l.state, l.prompt, l.reason = "failed", nil, fakeRefusal
			default:
				l.prompt["message"] = "That address holds no sign-in code."
			}
		case "input", "optional", "secret_prompt", "req_opt":
			l.late = func() { l.state, l.prompt = "done", nil }
		case "repeat":
			if in["code"] == "right" {
				l.late = func() { l.state, l.prompt = "done", nil }
			}
		case "back":
			if in["api_key"] != "" {
				l.late = func() {
					l.prompt = map[string]any{"kind": "input", "message": "Add a note.",
						"inputs": []any{map[string]any{"name": "note", "label": "Note"}}}
				}
			} else {
				l.late = func() { l.state, l.prompt = "done", nil }
			}
		case "switch":
			if in["api_key"] != "" {
				l.late = func() { l.state, l.prompt = "done", nil }
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/logins/"):
		id := strings.TrimPrefix(path, "/logins/")
		if f.failDelete {
			w.WriteHeader(http.StatusInternalServerError)
			write(map[string]any{"error": map[string]any{"code": "failed", "message": "the test core cannot cancel it"}})
			return
		}
		f.cancelled = append(f.cancelled, id)
		if l, ok := f.logins[id]; ok {
			l.state, l.prompt = "cancelled", nil
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && path == "/accounts":
		write(map[string]any{"accounts": []any{
			map[string]any{"id": "work", "public_id": "acc_1", "label": "Work account", "extension": "test/ext",
				"source": "login", "state": "active", "settings": map[string]any{"base_url": "https://example.test/v1"},
				"health": map[string]any{"state": "ok"}, "quota": map[string]any{"fetched_at": "2026-11-21T09:00:00Z", "source": "reply",
					"quota": map[string]any{"limits": []any{
						map[string]any{"id": "five_hour", "label": "5-hour limit", "used_percent": 42, "resets_at": 4_000_000_000},
						map[string]any{"id": "weekly", "label": "Weekly limit", "used_percent": 7, "resets_at": 4_000_086_400},
						map[string]any{"id": "review", "label": "Code review", "used_percent": 90, "feature": true},
						map[string]any{"id": "extra_usage", "label": "Extra usage", "used_percent": 84, "paid": true},
					}}}},
			map[string]any{"id": "spare", "public_id": "acc_2", "extension": "test/ext", "source": "login",
				"state": "active", "health": map[string]any{"state": "cooling", "until": "2026-11-21T10:00:00Z", "why": "rate limited"}},
		}})
	case r.Method == http.MethodPatch && strings.HasPrefix(path, "/accounts/"):
		f.patched = append(f.patched, decode())
		write(map[string]any{"account": map[string]any{"id": strings.TrimPrefix(path, "/accounts/"), "health": map[string]any{"state": "ok"}}})
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/accounts/"):
		id := strings.TrimPrefix(path, "/accounts/")
		f.removed = append(f.removed, id)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/refresh"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/accounts/"), "/refresh")
		write(map[string]any{"account": map[string]any{"id": id, "expires_at": 2_000_000_000, "health": map[string]any{"state": "ok"}}})
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/quota/history"):
		f.historyQuery = r.URL.RawQuery
		write(map[string]any{"account": "work", "readings": []any{
			map[string]any{"fetched_at": "2026-11-21T09:00:00Z", "source": "check", "quota": map[string]any{"limits": []any{
				map[string]any{"id": "five_hour", "label": "5-hour limit", "used_percent": 40},
				map[string]any{"id": "weekly", "label": "Weekly limit", "used_percent": 7}}}},
			map[string]any{"fetched_at": "2026-11-21T09:05:00Z", "source": "reply", "quota": map[string]any{"limits": []any{
				map[string]any{"id": "five_hour", "label": "5-hour limit", "used_percent": 42},
				map[string]any{"id": "weekly", "label": "Weekly limit", "used_percent": 7}}}},
		}})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/resets/use"):
		body := decode()
		f.resetCalls = append(f.resetCalls, body)
		if f.resetStatus != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.resetStatus)
			_, _ = w.Write([]byte(`{"error":{"code":"upstream","message":"upstream failed"},"request_id":"req-from-core-1"}`))
			return
		}
		write(map[string]any{"outcome": "used", "message": "2 limits reset", "request_id": "req-from-core-1", "quota": map[string]any{"fetched_at": "2026-11-21T09:00:00Z",
			"quota": map[string]any{"limits": []any{}, "resets": []any{map[string]any{"id": "cr-2", "label": "Weekly reset", "usable": true}}}}})
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/quota"):
		write(map[string]any{
			"fetched_at": "2026-11-21T09:00:00Z",
			"quota": map[string]any{"plan": "Test plan", "plan_ends_at": 1_924_992_000, "limits": []any{
				map[string]any{"id": "five_hour", "label": "5-hour limit", "used_percent": 42,
					"resets_at": 2_000_000_000, "window_seconds": 18_000},
				map[string]any{"id": "weekly", "label": "Weekly limit", "used_percent": 7.125,
					"used": 1425, "limit": 20000, "unit": "requests", "remaining": 18575,
					"resets_at": 2_000_086_400, "window_seconds": 604_800},
			}, "resets": []any{
				map[string]any{"id": "cr-1", "label": "Full reset", "expires_at": 2_000_000_000, "usable": true},
				map[string]any{"id": "cr-2", "label": "Weekly reset", "left": 2, "usable": false, "reason": "being used"},
			}},
		})
	case r.Method == http.MethodPost && path == "/accounts/import":
		var req management.AuthImportRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.imports = append(f.imports, req)
		write(map[string]any{"imported": []any{map[string]any{"id": "codex-work-example.com", "extension": "pluxy/codex"}},
			"skipped": []any{"the file's id_token is not read yet"}})
	case r.Method == http.MethodPost && path == "/vertex/import":
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		raw, _ := io.ReadAll(file)
		file.Close()
		f.vertices = append(f.vertices, string(raw))
		write(map[string]any{"status": "ok", "account": "vertex-demo", "project_id": "demo", "email": "svc@demo.test", "location": "us-central1"})
	default:
		w.WriteHeader(http.StatusNotFound)
		write(map[string]any{"error": map[string]any{"code": "not_found", "message": "nothing here"}})
	}
}

func TestCLIAccountAddReadsSecretFromStdin(t *testing.T) {
	f := newFakeAccountCore(t)
	const key = "fake-key-1a2b3c"
	out, errOut, code := f.runIn(key+"\n", false, "account", "add", "test/ext", "--method", "api_key", "--id", "work-1")
	if code != 0 || !strings.Contains(out, "account work-1 added") {
		t.Fatalf("account add api_key: code=%d out=%q err=%q", code, out, errOut)
	}
	starts, _ := f.start()
	if len(starts) != 1 || fakeInput(starts[0])["api_key"] != key || starts[0]["id"] != "work-1" || starts[0]["extension"] != "test/ext" {
		t.Fatalf("core was sent %v, want the key from standard input", starts)
	}
	if strings.Contains(out+errOut, key) {
		t.Errorf("the key reached the terminal: %q %q", out, errOut)
	}
	if _, errOut, code := f.runIn(key+"\n", false, "account", "add", "test/ext", "--method", "api_key", "--id", "taken"); code != 6 ||
		!strings.Contains(errOut, "already exists") {
		t.Errorf("account add with an ID in use: %d %q, want 6 and why", code, errOut)
	}
	if out, errOut, code := f.runIn(key+"\n", false, "account", "add", "test/ext", "--method", "api_key", "--id", "work-10", "--no-wait"); code != 0 ||
		!strings.Contains(out, "account work-10 added") {
		t.Errorf("account add --no-wait of a sign-in that ended at once: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIAccountAddOnADeviceSaysWhereTheAccountGoes(t *testing.T) {
	f := newFakeAccountCore(t)
	f.linked = true
	add := []string{"account", "add", "test/ext", "--method", "api_key", "--id"}
	if out, errOut, code := f.runIn("key\n", false, append(add, "mine")...); code != 0 || !strings.Contains(out, "goes to your home by itself") {
		t.Fatalf("adding on a device: code=%d out=%q err=%q, want it to say the account goes to the home", code, out, errOut)
	}
	if out, errOut, code := f.runIn("key\n", false, append(add, "kept", "--only-here")...); code != 0 || strings.Contains(out, "your home") {
		t.Fatalf("adding with --only-here: code=%d out=%q err=%q, want nothing about the home", code, out, errOut)
	}
}

func TestCLIAccountAddOfAnAccountTheHomeLendsOffersNoUpdate(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("home-key\n", false, "account", "add", "test/ext", "--method", "api_key", "--id", "again", "--update-existing")
	if code != 6 || strings.Contains(out, "added") || !strings.Contains(errOut, "your home already lends") || strings.Contains(errOut, "--update-existing") {
		t.Fatalf("adding an account the home lends: code=%d out=%q err=%q, want 6 and that the home lends it", code, out, errOut)
	}
}

func TestCLIAccountAddOfAnAccountPluxyHasAddsNone(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("same-key\n", false, "account", "add", "test/ext", "--method", "api_key", "--id", "again")
	if code != 6 || strings.Contains(out, "added") || !strings.Contains(errOut, "account work") ||
		!strings.Contains(errOut, "pluxy account finish A1 --update-existing") {
		t.Fatalf("adding an account pluxy has: code=%d out=%q err=%q, want 6, the account and the command that updates it", code, out, errOut)
	}
	if l := f.logins["A1"]; l.updated != 0 {
		t.Fatal("the account was updated without --update-existing")
	}
	out, errOut, code = f.run("account", "finish", "A1", "--update-existing")
	if code != 0 || !strings.Contains(out, "account work signed in again") || f.logins["A1"].updated != 1 {
		t.Fatalf("account finish --update-existing: code=%d out=%q err=%q", code, out, errOut)
	}
	out, errOut, code = f.runIn("same-key\n", false, "account", "add", "test/ext", "--method", "api_key", "--id", "third", "--update-existing")
	if code != 0 || !strings.Contains(out, "account work signed in again") {
		t.Fatalf("account add --update-existing: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIAccountAddRefusesSecretFlag(t *testing.T) {
	f := newFakeAccountCore(t)
	const key = "fake-key-4d5e6f"
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "api_key", "--input", "api_key="+key)
	if code != 2 || !strings.Contains(errOut, "secret") {
		t.Fatalf("account add with a secret in --input: code=%d out=%q err=%q, want 2 and why", code, out, errOut)
	}
	if starts, _ := f.start(); len(starts) != 0 {
		t.Errorf("a sign-in was started anyway: %v", starts)
	}
	if strings.Contains(out+errOut, key) {
		t.Errorf("the key reached the terminal: %q %q", out, errOut)
	}
}

func TestCLIAccountAddBrowser(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "browser", "--id", "work-2",
		"--input", "redirect_url=https://localhost:1455/auth/callback?code=ok")
	if code != 0 || !strings.Contains(out, "account work-2 added") || !strings.Contains(errOut, "https://login.example.test/authorize") {
		t.Fatalf("account add browser: code=%d out=%q err=%q", code, out, errOut)
	}
	if sent := f.sent(); len(sent) != 1 || !strings.Contains(sent[0]["redirect_url"], "code=ok") {
		t.Fatalf("the callback URL core got: %v", sent)
	}
}

func TestCLIAccountAddRefused(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "browser", "--id", "work-3",
		"--input", "redirect_url=https://localhost/callback?code=bad")
	if code != 1 || !strings.Contains(errOut, fakeRefusal) || strings.Contains(out, "added") {
		t.Fatalf("a refused sign-in: code=%d out=%q err=%q, want 1 and the reason", code, out, errOut)
	}
}

func TestCLIAccountAddPromptFromStdin(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("1\n", false, "account", "add", "test/ext", "--method", "input", "--id", "work-4")
	if code != 0 || !strings.Contains(out, "account work-4 added") {
		t.Fatalf("account add with a prompt: code=%d out=%q err=%q", code, out, errOut)
	}
	if sent := f.sent(); len(sent) != 1 || sent[0]["code"] != "1" {
		t.Fatalf("the code core got: %v", sent)
	}
	f = newFakeAccountCore(t)
	out, errOut, code = f.run("account", "add", "test/ext", "--method", "input", "--id", "work-5")
	if code != 2 || !strings.Contains(errOut, "Code") || strings.Contains(out, "added") {
		t.Fatalf("a sign-in with no input: code=%d out=%q err=%q, want 2 and what it needs", code, out, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 1 {
		t.Fatalf("the sign-in was not cancelled: %v", cancelled)
	}
}

func TestCLIAccountAddNoWait(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "device", "--id", "work-6", "--no-wait")
	if code != 7 || !strings.Contains(errOut, "TEST-1234") || !strings.Contains(errOut, "https://login.example.test/device") ||
		!strings.Contains(errOut, "pluxy account list") {
		t.Fatalf("account add --no-wait: code=%d out=%q err=%q, want 7 and where to go", code, out, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 0 {
		t.Errorf("--no-wait cancelled the sign-in: %v", cancelled)
	}
}

func TestCLIAccountAddDevice(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "device", "--id", "work-7")
	if code != 0 || !strings.Contains(out, "account work-7 added") || !strings.Contains(errOut, "TEST-1234") {
		t.Fatalf("account add device: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIAccountLoginSaysWhenItCancelledAMove(t *testing.T) {
	f := newFakeAccountCore(t)
	out, _, code := f.runIn("a-key\n", false, "account", "login", "work", "--method", "api_key")
	if code != 0 || strings.Contains(out, "move") {
		t.Fatalf("a sign-in again with no move pending: code=%d out=%q", code, out)
	}
	f.mu.Lock()
	f.cancelsMove = true
	f.mu.Unlock()
	out, _, code = f.runIn("a-key\n", false, "account", "login", "work", "--method", "api_key")
	if code != 0 || !strings.Contains(out, "account work signed in again") || !strings.Contains(out, "its pending move to your home was cancelled") {
		t.Fatalf("a sign-in again that cancelled a move: code=%d out=%q", code, out)
	}
}

func TestCLIAccountLogin(t *testing.T) {
	f := newFakeAccountCore(t)
	const key = "fake-key-7g8h9i"
	out, errOut, code := f.runIn(key+"\n", false, "account", "login", "work", "--method", "api_key")
	if code != 0 || !strings.Contains(out, "account work signed in again") {
		t.Fatalf("account login: code=%d out=%q err=%q", code, out, errOut)
	}
	f.mu.Lock()
	relogins := f.relogins
	f.mu.Unlock()
	if len(relogins) != 1 || relogins[0]["method"] != "api_key" {
		t.Fatalf("core was sent %v", relogins)
	}
	if strings.Contains(out+errOut, key) {
		t.Errorf("the key reached the terminal: %q %q", out, errOut)
	}
	if _, errOut, _ := f.run("account", "login", "nobody", "--method", "api_key"); errOut != "pluxy: no account \"nobody\"; pluxy account list shows the accounts\n" {
		t.Errorf("account login for an account that is not there: %q", errOut)
	}
	if _, _, code := f.run("account", "login", "nobody", "--method", "api_key"); code != 5 {
		t.Errorf("account login of an account core has not: %d, want 5", code)
	}
	_, errOut, code = f.run("account", "login", "work")
	if code != 2 || !strings.Contains(errOut, "core does not record which one account work used; name one with --method: api_key (API key)") {
		t.Errorf("account login with no --method: code=%d err=%q, want 2 and why it asks", code, errOut)
	}
	f.mu.Lock()
	relogins = f.relogins
	f.mu.Unlock()
	if len(relogins) != 1 {
		t.Errorf("a sign-in was started without a method: %v", relogins)
	}
}

func TestCLIAccountChangeCommands(t *testing.T) {
	f := newFakeAccountCore(t)
	if out, errOut, code := f.run("account", "remove", "work"); code != 0 || !strings.Contains(out, "account work removed") {
		t.Fatalf("account remove: code=%d out=%q err=%q", code, out, errOut)
	}
	f.mu.Lock()
	removed := f.removed
	f.removed = nil
	f.mu.Unlock()
	if len(removed) != 1 || removed[0] != "work" {
		t.Errorf("core was asked to remove %v", removed)
	}
	expires := time.Unix(2_000_000_000, 0).Local().Format(time.DateTime)
	if out, errOut, code := f.run("account", "refresh", "work"); code != 0 || !strings.Contains(out, expires) {
		t.Fatalf("account refresh: code=%d out=%q err=%q, want the new expiry", code, out, errOut)
	}
	out, errOut, code := f.run("account", "set", "work", "prefix=fast", "weight=5", `models=[{"id":"m1"}]`, "disabled=true")
	if code != 0 || !strings.Contains(out, "account work changed") {
		t.Fatalf("account set: code=%d out=%q err=%q", code, out, errOut)
	}
	f.mu.Lock()
	patched := f.patched
	f.patched = nil
	f.mu.Unlock()
	if len(patched) != 1 {
		t.Fatalf("PATCH bodies: %v", patched)
	}
	body := patched[0]
	if body["prefix"] != "fast" || body["weight"] != float64(5) || body["disabled"] != true {
		t.Errorf("PATCH body %v, want prefix, weight and disabled", body)
	}
	if models, _ := body["models"].([]any); len(models) != 1 || models[0].(map[string]any)["id"] != "m1" {
		t.Errorf("PATCH models %v, want the JSON array", body["models"])
	}
	if _, _, code := f.run("account", "set", "work", "weight=null"); code != 0 {
		t.Errorf("account set weight=null: %d", code)
	}
	f.mu.Lock()
	patched, f.patched = f.patched, nil
	f.mu.Unlock()
	if len(patched) != 1 {
		t.Fatalf("PATCH body after weight=null: %v", patched)
	}
	if weight, present := patched[0]["weight"]; !present || weight != nil {
		t.Errorf("PATCH body %v, want weight null", patched[0])
	}
	for value, want := range map[string]any{"Jane's laptop": "Jane's laptop", "null": nil} {
		if _, errOut, code := f.run("account", "set", "work", "label="+value); code != 0 {
			t.Fatalf("account set label=%s: %d %q", value, code, errOut)
		}
		f.mu.Lock()
		patched, f.patched = f.patched, nil
		f.mu.Unlock()
		if label, present := patched[0]["label"]; len(patched) != 1 || !present || label != want {
			t.Errorf("account set label=%s sent %v, want label %v", value, patched, want)
		}
	}
	if _, errOut, code := f.run("account", "set", "work", "nonsense=1"); code != 2 || !strings.Contains(errOut, "prefix") {
		t.Errorf("account set of a field core does not take: %d %q, want 2 and the names", code, errOut)
	}
	if _, errOut, code := f.run("account", "set", "work", "weight=five"); code != 2 || !strings.Contains(errOut, "JSON value") {
		t.Errorf("account set weight=five: %d %q, want 2 and what it takes", code, errOut)
	}
}

func TestCLIAccountImport(t *testing.T) {
	f := newFakeAccountCore(t)
	dir := t.TempDir()
	authFile := filepath.Join(dir, "codex-work@example.com.json")
	if err := os.WriteFile(authFile, []byte(`{"type":"codex","access_token":"fake-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := f.run("account", "import", authFile)
	if code != 0 || !strings.Contains(out, "codex-work-example.com") || !strings.Contains(out, "skipped: the file's id_token") {
		t.Fatalf("account import of a credential file: code=%d out=%q err=%q", code, out, errOut)
	}
	f.mu.Lock()
	imports := f.imports
	f.mu.Unlock()
	if len(imports) != 1 || imports[0].Name != "codex-work@example.com.json" || imports[0].Content != `{"type":"codex","access_token":"fake-token"}` {
		t.Fatalf("POST /accounts/import got %+v", imports)
	}

	keyFile := filepath.Join(dir, "service-account.json")
	key := `{"type":"service_account","private_key":"-----BEGIN PRIVATE KEY-----\nfake\n-----END PRIVATE KEY-----\n","project_id":"demo"}`
	if err := os.WriteFile(keyFile, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code = f.run("account", "import", keyFile)
	if code != 0 || !strings.Contains(out, "account vertex-demo imported") || !strings.Contains(out, "svc@demo.test") {
		t.Fatalf("account import of a service account key: code=%d out=%q err=%q", code, out, errOut)
	}
	f.mu.Lock()
	vertices := f.vertices
	f.mu.Unlock()
	if len(vertices) != 1 || vertices[0] != key {
		t.Fatalf("POST /vertex/import got %q", vertices)
	}
	out, errOut, code = f.runIn(key, false, "account", "import", "-")
	if code != 0 || !strings.Contains(out, "account vertex-demo imported") {
		t.Fatalf("account import -: code=%d out=%q err=%q", code, out, errOut)
	}
	plain := filepath.Join(dir, "token.txt")
	if err := os.WriteFile(plain, []byte(`{"type":"codex"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := f.run("account", "import", plain); code != 2 || !strings.Contains(errOut, ".json") {
		t.Errorf("account import of a .txt file: %d %q, want 2 and why", code, errOut)
	}
}

func TestCLIAccountAddPromptsOnTerminal(t *testing.T) {
	f := newFakeAccountCore(t)
	const key = "fake-key-9j8k7l"
	out, errOut, code := f.runIn(key+"\n", true, "account", "add", "test/ext", "--method", "api_key", "--id", "work-8")
	if code != 0 || !strings.Contains(errOut, "API key: ") || strings.Contains(out+errOut, key) {
		t.Fatalf("account add on a terminal: code=%d out=%q err=%q, want the label and not the key", code, out, errOut)
	}
	out, errOut, code = f.runIn(key+"\n", false, "account", "add", "test/ext", "--method", "api_key", "--id", "work-9", "--json")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, `{"login":`) || strings.Contains(out, key) {
		t.Fatalf("account add --json: code=%d out=%q err=%q, want the reply and no prompt", code, out, errOut)
	}
}

func TestCLIAccountInputKeepsValueOutOfErrors(t *testing.T) {
	f := newFakeAccountCore(t)
	const value = "sk-LEAKME"
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "api_key", "--input", value)
	if code != 2 || !strings.Contains(errOut, "name=value") {
		t.Fatalf("account add --input with no =: code=%d out=%q err=%q, want 2 and how to write it", code, out, errOut)
	}
	if strings.Contains(out+errOut, value) {
		t.Errorf("the value reached the terminal: %q %q", out, errOut)
	}
}

func TestCLIAccountAddNoWaitRefusesInputPrompt(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "input", "--id", "wait-1", "--no-wait")
	if code != 2 || strings.Contains(out, "added") {
		t.Fatalf("account add --no-wait on a prompt that needs a value: code=%d out=%q err=%q, want 2", code, out, errOut)
	}
	if !strings.Contains(errOut, "Code") {
		t.Errorf("the error does not say what the sign-in needs: %q", errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 1 {
		t.Errorf("the sign-in was left to hang in core: %v", cancelled)
	}
}

func TestCLIAccountAddReadsJSONAcrossLines(t *testing.T) {
	f := newFakeAccountCore(t)
	key := "{\n  \"type\": \"service_account\",\n  \"project_id\": \"demo\"\n}"
	out, errOut, code := f.runIn(key+"\n", false, "account", "add", "test/ext", "--method", "service_account", "--id", "sa-1")
	if code != 0 || !strings.Contains(out, "account sa-1 added") {
		t.Fatalf("account add of a pretty-printed key: code=%d out=%q err=%q", code, out, errOut)
	}
	starts, _ := f.start()
	if len(starts) != 1 || fakeInput(starts[0])["service_account"] != key {
		t.Fatalf("core was sent %v, want the whole document", starts)
	}
	f = newFakeAccountCore(t)
	out, errOut, code = f.runIn("{\n  \"type\": \"service_account\"\n", false, "account", "add", "test/ext", "--method", "service_account", "--id", "sa-2")
	if code != 2 || !strings.Contains(errOut, "JSON") || strings.Contains(out, "added") {
		t.Fatalf("account add of an unfinished document: code=%d out=%q err=%q, want 2 and why", code, out, errOut)
	}
	if starts, _ := f.start(); len(starts) != 0 {
		t.Errorf("a sign-in was started with an unfinished document: %v", starts)
	}
}

func TestCLIAccountLoginKeepsSettingsOptional(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "login", "work", "--method", "kept")
	if code != 0 || !strings.Contains(out, "account work signed in again") {
		t.Fatalf("account login with a value the account keeps: code=%d out=%q err=%q", code, out, errOut)
	}
	if _, errOut, code := f.run("account", "add", "test/ext", "--method", "kept", "--id", "work-k1"); code != 2 || !strings.Contains(errOut, "Base URL") {
		t.Errorf("account add of the same value: %d %q, want 2 and what it needs", code, errOut)
	}
}

func TestCLIAccountAddJSONDoesNotAskOnTerminal(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("", true, "account", "add", "test/ext", "--method", "api_key", "--json")
	if code != 2 || !strings.Contains(errOut, "--json") || strings.Contains(errOut, "API key: ") {
		t.Fatalf("account add --json on a terminal: code=%d out=%q err=%q, want 2 and why", code, out, errOut)
	}
	if starts, _ := f.start(); len(starts) != 0 {
		t.Errorf("a sign-in was started without its value: %v", starts)
	}
}

func TestCLIAccountImportRefusesNonRegularFile(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.run("account", "import", t.TempDir())
	if code != 2 || !strings.Contains(errOut, "not a regular file") {
		t.Fatalf("account import of a directory: code=%d err=%q, want 2 and why", code, errOut)
	}
	big := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), maxImportFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := f.run("account", "import", big); code == 0 || !strings.Contains(errOut, "1 MiB") {
		t.Errorf("account import of a file over 1 MiB: code=%d err=%q, want a refusal", code, errOut)
	}
}

func TestFollowLoginSaysWhenTheSignInWasNotCancelled(t *testing.T) {
	f := newFakeAccountCore(t)
	f.failDelete = true
	client := &management.Client{URL: f.srv.URL, Key: "k"}
	var reply management.LoginReply
	if _, err := client.Call(context.Background(), http.MethodPost, "/accounts", nil,
		management.AddAccountRequest{ID: "work", Extension: "test/ext", Method: "browser"}, &reply); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	x := &invocation{ctx: ctx, client: client, stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
	lines := newLineReader(x.stdin, nil, x.stderr)
	defer lines.close()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	err := x.followLogin(reply.Login, nil, signInInputs{}, lines, false, signedInAdded, "")
	if err == nil || !strings.Contains(err.Error(), "not cancelled") {
		t.Fatalf("followLogin after an interrupt core would not cancel: %v, want it to say the sign-in is still running", err)
	}
}

func TestCLIAccountAddAnswersAnAllOptionalPrompt(t *testing.T) {
	f := newFakeAccountCore(t)
	f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 2 }
	out, errOut, code := f.runIn("\n", false, "account", "add", "test/ext", "--method", "optional", "--id", "opt-1")
	if code != 0 || !strings.Contains(out, "account opt-1 added") {
		t.Fatalf("account add of an all-optional prompt: code=%d out=%q err=%q", code, out, errOut)
	}
	if sent := f.sent(); len(sent) != 1 || len(sent[0]) != 0 {
		t.Fatalf("core was sent %v, want one empty answer", sent)
	}
}

func TestCLIAccountAddSendsOneAnswerPerPrompt(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("1\n1\n", false, "account", "add", "test/ext", "--method", "input", "--id", "once-1")
	if code != 0 || !strings.Contains(out, "account once-1 added") {
		t.Fatalf("account add of a prompt: code=%d out=%q err=%q", code, out, errOut)
	}
	if sent := f.sent(); len(sent) != 1 {
		t.Fatalf("the prompt was answered %d times: %v", len(sent), sent)
	}
}

func shortLoginWait(t *testing.T) {
	t.Helper()
	old := accountLoginWait
	accountLoginWait = 10 * time.Millisecond
	t.Cleanup(func() { accountLoginWait = old })
}

func TestCLIAccountAddThreeValuesAtEndOfInput(t *testing.T) {
	f := newFakeAccountCore(t)
	done := make(chan struct{})
	var out, errOut string
	var code int
	go func() {
		defer close(done)
		out, errOut, code = f.runIn("first\n", false, "account", "add", "test/ext", "--method", "triple", "--id", "triple-1")
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("account add waited for a line after standard input ended")
	}
	if code != 2 || !strings.Contains(errOut, "needs Third: standard input gave 1 line,") || strings.Contains(out, "added") {
		t.Fatalf("account add with one of three values: code=%d out=%q err=%q, want 2 and what it needs", code, out, errOut)
	}
	out, errOut, code = f.runIn("first\n", true, "account", "add", "test/ext", "--method", "triple", "--id", "triple-flag", "--input", "three=third")
	if code != 0 || !strings.Contains(out, "account triple-flag added") {
		t.Fatalf("account add with --input after optional EOF: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(errOut, "Third: ") {
		t.Errorf("the flag-supplied field's label was printed: %q", errOut)
	}
	if starts, _ := f.start(); len(starts) != 1 || fakeInput(starts[0])["one"] != "first" || fakeInput(starts[0])["three"] != "third" {
		t.Fatalf("core was sent %v, want one=first and three=third", starts)
	}
}

func TestFollowLoginTwoValuesAtEndOfInput(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	done := make(chan struct{})
	var out, errOut string
	var code int
	go func() {
		defer close(done)
		out, errOut, code = f.runIn("", false, "account", "add", "test/ext", "--method", "ask_later", "--id", "later-1")
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the sign-in waited for a line after standard input ended")
	}
	if code != 2 || !strings.Contains(errOut, "Code") || strings.Contains(out, "added") {
		t.Fatalf("a prompt that comes after standard input ended: code=%d out=%q err=%q, want 2 and what it needs", code, out, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 1 {
		t.Errorf("the sign-in was not cancelled: %v", cancelled)
	}
}

func TestFollowLoginRetriesFailedReads(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	f.onCreate = func(l *fakeAccountLogin) { l.failPolls = 2 }
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "device", "--id", "retry-1")
	if code != 0 || !strings.Contains(out, "account retry-1 added") {
		t.Fatalf("account add while core cannot read the sign-in: code=%d out=%q err=%q", code, out, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 0 {
		t.Errorf("a read that could be tried again ended the sign-in: %v", cancelled)
	}
}

func TestFollowLoginGivesUpAfterThreeFailedReads(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	f.onCreate = func(l *fakeAccountLogin) { l.failPolls = 3 }
	_, errOut, code := f.run("account", "add", "test/ext", "--method", "device", "--id", "retry-2")
	if code == 0 || !strings.Contains(errOut, "could not be read") {
		t.Fatalf("account add with three failed reads: code=%d err=%q, want a refusal and why", code, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 1 {
		t.Errorf("the sign-in was not cancelled: %v", cancelled)
	}
}

func TestFollowLoginRetriesRejectedInput(t *testing.T) {
	f := newFakeAccountCore(t)
	f.onCreate = func(l *fakeAccountLogin) { l.failInputs = 1 }
	out, errOut, code := f.runIn("1\n1\n", false, "account", "add", "test/ext", "--method", "input", "--id", "retry-3")
	if code != 0 || !strings.Contains(out, "account retry-3 added") {
		t.Fatalf("account add with an answer core refused: code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(errOut, "did not take") {
		t.Errorf("the refusal was not shown: %q", errOut)
	}
	if sent := f.sent(); len(sent) != 1 || sent[0]["code"] != "1" {
		t.Errorf("core was sent %v, want the answer it took", sent)
	}
}

func TestCLIAccountAddAnswersAChangedPrompt(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("https://localhost/callback?code=ok\n", false,
		"account", "add", "test/ext", "--method", "browser", "--id", "changed-1",
		"--input", "redirect_url=https://localhost/callback?code=nope")
	if code != 0 || !strings.Contains(out, "account changed-1 added") {
		t.Fatalf("account add with an answer core sent back: code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(errOut, "That address holds no sign-in code.") {
		t.Errorf("the changed prompt was not shown: %q", errOut)
	}
	if sent := f.sent(); len(sent) != 2 {
		t.Errorf("core was sent %v, want the refused address and the one that works", sent)
	}
}

func TestFollowLoginCancelsWhenTheSignInIsGone(t *testing.T) {
	f := newFakeAccountCore(t)
	f.onCreate = func(l *fakeAccountLogin) { l.gone = true }
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "browser", "--id", "gone-1")
	if code != 5 || !strings.Contains(errOut, "no such login") {
		t.Fatalf("account add of a sign-in core lost: code=%d out=%q err=%q, want 5", code, out, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 1 {
		t.Errorf("the sign-in was not cancelled: %v", cancelled)
	}
}

func TestFollowLoginCancelsOnInterrupt(t *testing.T) {
	f := newFakeAccountCore(t)
	client := &management.Client{URL: f.srv.URL, Key: "k"}
	var reply management.LoginReply
	if _, err := client.Call(context.Background(), http.MethodPost, "/accounts", nil,
		management.AddAccountRequest{ID: "work", Extension: "test/ext", Method: "browser"}, &reply); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	x := &invocation{ctx: ctx, client: client, stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
	lines := newLineReader(x.stdin, nil, x.stderr)
	defer lines.close()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	err := x.followLogin(reply.Login, nil, signInInputs{}, lines, false, signedInAdded, "")
	if err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("followLogin after an interrupt: %v, want a cancelled sign-in", err)
	}
	f.mu.Lock()
	cancelled := f.cancelled
	f.mu.Unlock()
	if len(cancelled) != 1 || cancelled[0] != reply.Login.ID {
		t.Errorf("core's sign-ins cancelled: %v, want %s", cancelled, reply.Login.ID)
	}
}

func (f *fakeAccountCore) runBounded(t *testing.T, stdin io.Reader, limit time.Duration, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": f.srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	done := make(chan int, 1)
	go func() { done <- runCLIWithInput(args, stdin, &out, &errOut, env, false) }()
	select {
	case code := <-done:
		return out.String(), errOut.String(), code
	case <-time.After(limit):
		t.Fatalf("%v did not end within %s", args, limit)
		return "", "", 0
	}
}

func TestFollowLoginPollsThroughPromptChanges(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	read, write := io.Pipe()
	defer write.Close()
	out, errOut, code := f.runBounded(t, read, 5*time.Second, "account", "add", "test/ext", "--method", "changing", "--id", "chg-1")
	if code != 0 || !strings.Contains(out, "account chg-1 added") {
		t.Fatalf("a sign-in that changes its prompt: code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(errOut, "Step 3.") {
		t.Errorf("the prompts were not followed: %q", errOut)
	}
}

func TestFollowLoginAtEndOfInput(t *testing.T) {
	shortLoginWait(t)
	t.Run("required given, optional left out", func(t *testing.T) {
		f := newFakeAccountCore(t)
		out, errOut, code := f.runBounded(t, strings.NewReader("value\n"), 5*time.Second, "account", "add", "test/ext", "--method", "req_opt", "--id", "eof-1")
		if code != 0 || !strings.Contains(out, "account eof-1 added") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if sent := f.sent(); len(sent) != 1 || len(sent[0]) != 1 || sent[0]["req"] != "value" {
			t.Fatalf("core was sent %v, want req alone", sent)
		}
	})
	t.Run("all optional on empty input", func(t *testing.T) {
		f := newFakeAccountCore(t)
		out, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "add", "test/ext", "--method", "optional", "--id", "eof-2")
		if code != 0 || !strings.Contains(out, "account eof-2 added") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if sent := f.sent(); len(sent) != 1 || len(sent[0]) != 0 {
			t.Fatalf("core was sent %v, want one empty answer", sent)
		}
	})
	t.Run("required missing", func(t *testing.T) {
		f := newFakeAccountCore(t)
		_, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "add", "test/ext", "--method", "req_opt", "--id", "eof-3")
		if code != 2 || !strings.Contains(errOut, "Required") {
			t.Fatalf("code=%d err=%q, want 2 and what it needs", code, errOut)
		}
		if _, cancelled := f.start(); len(cancelled) != 1 {
			t.Errorf("the sign-in was not cancelled: %v", cancelled)
		}
	})
	t.Run("an empty answer core refuses is not sent for ever", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.failInputs = 1 << 30 }
		_, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "add", "test/ext", "--method", "optional", "--id", "eof-4")
		if code == 0 || !strings.Contains(errOut, "did not take") {
			t.Fatalf("code=%d err=%q, want the refusal", code, errOut)
		}
		if _, cancelled := f.start(); len(cancelled) != 1 {
			t.Errorf("the sign-in was not cancelled: %v", cancelled)
		}
	})
}

func TestCLIAccountAddBraceSecretIsOneLine(t *testing.T) {
	f := newFakeAccountCore(t)
	const key = "{not-json-key"
	out, errOut, code := f.runBounded(t, strings.NewReader(key+"\n"), 5*time.Second, "account", "add", "test/ext", "--method", "api_key", "--id", "brace-1")
	if code != 0 || !strings.Contains(out, "account brace-1 added") {
		t.Fatalf("a secret that starts with a brace: code=%d out=%q err=%q", code, out, errOut)
	}
	if starts, _ := f.start(); len(starts) != 1 || fakeInput(starts[0])["api_key"] != key {
		t.Fatalf("core was sent %v, want the one line", starts)
	}
}

type countingDocument struct {
	size int64
	read atomic.Int64
}

func (d *countingDocument) Read(p []byte) (int, error) {
	const unit = "1,\n"
	at := d.read.Load()
	if at >= d.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), d.size-at))
	for i := range n {
		p[i] = unit[(at+int64(i))%int64(len(unit))]
	}
	d.read.Add(int64(n))
	return n, nil
}

func TestCLIAccountAddRefusesOversizedDocumentPromptly(t *testing.T) {
	f := newFakeAccountCore(t)
	doc := &countingDocument{size: 16 * maxInputValue}
	_, errOut, code := f.runBounded(t, io.MultiReader(strings.NewReader("{\"a\": [\n"), doc), 30*time.Second, "account", "add", "test/ext", "--method", "service_account", "--id", "big-1")
	if code != 2 || !strings.Contains(errOut, "KiB") {
		t.Fatalf("a document over 1 MiB: code=%d err=%q, want 2 and the limit", code, errOut)
	}
	if read := doc.read.Load(); read > 2*maxInputValue {
		t.Fatalf("the command read %d bytes of a %d byte document before refusing it, want it to stop soon after %d", read, doc.size, maxInputValue)
	}
	if starts, _ := f.start(); len(starts) != 0 {
		t.Errorf("a sign-in was started with it: %d", len(starts))
	}
}

func TestCLIAccountAddRefusesBrokenDocument(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.runBounded(t, strings.NewReader("{\n  \"private\": oops\n}\nnever-read\n"), 5*time.Second,
		"account", "add", "test/ext", "--method", "service_account", "--id", "broken-1")
	if code != 2 || !strings.Contains(errOut, "JSON") || strings.Contains(errOut, "oops") {
		t.Fatalf("a broken document: code=%d err=%q, want 2 and no value", code, errOut)
	}
}

func TestFollowLoginAnswersARepeatedPrompt(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("wrong\nright\n", true, "account", "add", "test/ext", "--method", "repeat", "--id", "again-1")
	if code != 0 || !strings.Contains(out, "account again-1 added") {
		t.Fatalf("a prompt repeated after a wrong answer: code=%d out=%q err=%q", code, out, errOut)
	}
	if sent := f.sent(); len(sent) != 2 || sent[0]["code"] != "wrong" || sent[1]["code"] != "right" {
		t.Fatalf("core was sent %v, want both answers", sent)
	}
}

func TestFollowLoginPipedLineNeverAnswersARepeatedPrompt(t *testing.T) {
	shortLoginWait(t)
	old := accountAnswerWait
	accountAnswerWait = 50 * time.Millisecond
	t.Cleanup(func() { accountAnswerWait = old })
	f := newFakeAccountCore(t)
	_, errOut, code := f.runBounded(t, strings.NewReader("first\nsecret-for-the-next-prompt\n"), 5*time.Second,
		"account", "add", "test/ext", "--method", "repeat", "--id", "piped-1")
	if code != 2 {
		t.Fatalf("a piped sign-in whose prompt never moves on: code=%d err=%q, want 2", code, errOut)
	}
	if sent := f.sent(); len(sent) != 1 || sent[0]["code"] != "first" {
		t.Fatalf("core was sent %v, want only the first answer", sent)
	}
	if strings.Contains(errOut, "secret-for-the-next-prompt") {
		t.Fatalf("the unsent line reached the output: %q", errOut)
	}
}

func TestFollowLoginRepeatedPromptAtEndOfInput(t *testing.T) {
	shortLoginWait(t)
	t.Run("finishes", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 5 }
		out, errOut, code := f.runBounded(t, strings.NewReader("wrong\n"), 5*time.Second, "account", "add", "test/ext", "--method", "repeat", "--id", "slow-1")
		if code != 0 || !strings.Contains(out, "account slow-1 added") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if sent := f.sent(); len(sent) != 1 {
			t.Fatalf("core was sent %v, want the one answer", sent)
		}
	})
	t.Run("never moves on", func(t *testing.T) {
		old := accountAnswerWait
		accountAnswerWait = 50 * time.Millisecond
		t.Cleanup(func() { accountAnswerWait = old })
		f := newFakeAccountCore(t)
		_, errOut, code := f.runBounded(t, strings.NewReader("wrong\n"), 5*time.Second, "account", "add", "test/ext", "--method", "repeat", "--id", "slow-2")
		if code != 2 || !strings.Contains(errOut, "Code") {
			t.Fatalf("code=%d err=%q, want 2 and what it needs", code, errOut)
		}
		if _, cancelled := f.start(); len(cancelled) != 1 {
			t.Errorf("the sign-in was not cancelled: %v", cancelled)
		}
	})
}

const browserWaitNotice = "standard input has ended, so nothing more can be pasted here. Core gives up on the sign-in 15 minutes after it started. Ctrl-C cancels it.\n"

func TestFollowLoginBrowserAtEndOfInput(t *testing.T) {
	shortLoginWait(t)
	wantWaited := func(t *testing.T, f *fakeAccountCore, out, errOut string, code, sent int, id string) {
		t.Helper()
		if code != 0 || !strings.Contains(out, "account "+id+" added") {
			t.Fatalf("code=%d out=%q err=%q, want the sign-in followed to its end", code, out, errOut)
		}
		if n := strings.Count(errOut, browserWaitNotice); n != 1 {
			t.Errorf("the notice was written %d times, want once: %q", n, errOut)
		}
		if _, cancelled := f.start(); len(cancelled) != 0 {
			t.Errorf("the sign-in was cancelled: %v", cancelled)
		}
		if got := f.sent(); len(got) != sent {
			t.Errorf("core was sent %v, want %d answers", got, sent)
		}
	}
	t.Run("nothing on standard input", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 3 }
		out, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "add", "test/ext", "--method", "browser", "--id", "br-1")
		wantWaited(t, f, out, errOut, code, 0, "br-1")
	})
	t.Run("a non-address, then the end", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 3 }
		out, errOut, code := f.runBounded(t, strings.NewReader("not an address\n"), 5*time.Second, "account", "add", "test/ext", "--method", "browser", "--id", "br-2")
		wantWaited(t, f, out, errOut, code, 1, "br-2")
		if !strings.Contains(errOut, "That address holds no sign-in code.") {
			t.Errorf("the prompt's answer was not shown: %q", errOut)
		}
	})
	t.Run("piped values the prompt keeps refusing", func(t *testing.T) {
		old := accountAnswerWait
		accountAnswerWait = 20 * time.Millisecond
		t.Cleanup(func() { accountAnswerWait = old })
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 30 }
		out, errOut, code := f.runBounded(t, strings.NewReader("not an address\nstill not one\n"), 5*time.Second, "account", "add", "test/ext", "--method", "browser", "--id", "br-3")
		wantWaited(t, f, out, errOut, code, 2, "br-3")
	})
	t.Run("core's limit ends the wait", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.expireAfter = 3 }
		_, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "add", "test/ext", "--method", "browser", "--id", "br-4")
		if code != 1 || !strings.Contains(errOut, browserWaitNotice) || !strings.Contains(errOut, "the sign-in was cancelled") {
			t.Fatalf("code=%d err=%q, want 1, the notice and the end", code, errOut)
		}
		if _, cancelled := f.start(); len(cancelled) != 0 {
			t.Errorf("the command cancelled it itself: %v", cancelled)
		}
	})
	t.Run("the browser returns while standard input stays open", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 3 }
		stdin, held := io.Pipe()
		defer held.Close()
		out, errOut, code := f.runBounded(t, stdin, 5*time.Second, "account", "add", "test/ext", "--method", "browser", "--id", "br-5")
		if code != 0 || !strings.Contains(out, "account br-5 added") || strings.Contains(errOut, "standard input has ended") {
			t.Fatalf("code=%d out=%q err=%q, want it added and no notice", code, out, errOut)
		}
	})
	t.Run("--no-wait leaves it for the browser", func(t *testing.T) {
		f := newFakeAccountCore(t)
		_, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "add", "test/ext", "--method", "browser", "--id", "br-6", "--no-wait")
		if code != 7 {
			t.Fatalf("code=%d err=%q, want 7", code, errOut)
		}
		if _, cancelled := f.start(); len(cancelled) != 0 {
			t.Errorf("--no-wait cancelled the sign-in: %v", cancelled)
		}
	})
}

func TestFollowLoginOptionalInputAfterEndOfInput(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	f.onCreate = func(l *fakeAccountLogin) {
		l.onPoll = func(l *fakeAccountLogin) {
			if l.state == management.LoginPending && l.polls == 2 {
				l.prompt = fakePrompt("optional")
			}
		}
		l.onInput = func(l *fakeAccountLogin, _ map[string]string) bool {
			if l.prompt != nil && l.prompt["kind"] == "input" {
				l.late = func() { l.state, l.prompt = "done", nil }
				return true
			}
			return false
		}
	}
	out, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "add", "test/ext", "--method", "browser", "--id", "opt-1")
	if code != 0 || !strings.Contains(out, "account opt-1 added") {
		t.Fatalf("code=%d out=%q err=%q, want the optional prompt sent complete", code, out, errOut)
	}
	if !strings.Contains(errOut, browserWaitNotice) || !strings.Contains(errOut, "Anything to add?") {
		t.Errorf("missing expected prompt output: %q", errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 0 {
		t.Errorf("the sign-in was cancelled: %v", cancelled)
	}
	sent := f.sent()
	if len(sent) != 1 || len(sent[0]) != 0 {
		t.Errorf("core was sent %v, want one empty answer for the optional prompt", sent)
	}
}

func TestCLIAccountAddLeavesUnusedInputUnread(t *testing.T) {
	f := newFakeAccountCore(t)
	stdin := strings.NewReader("for the next command\n")
	_, errOut, code := f.runBounded(t, stdin, 5*time.Second, "account", "add", "test/ext", "--method", "device", "--id", "unread-1")
	if code != 0 {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if stdin.Len() != len("for the next command\n") {
		t.Errorf("the command read %d bytes it had no use for", len("for the next command\n")-stdin.Len())
	}
}

func TestCLIAccountAddNoWaitGivesNoFalseHint(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.run("account", "add", "test/ext", "--method", "input", "--id", "hint-1", "--no-wait", "--input", "code=1")
	if code != 2 || strings.Contains(errOut, "--input") || !strings.Contains(errOut, "without --no-wait") {
		t.Fatalf("--no-wait on a prompt: code=%d err=%q, want 2, no --input hint", code, errOut)
	}
}

func TestCLIAccountMethodsAndList(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "methods")
	if code != 0 || !strings.Contains(out, "test/ext") || !strings.Contains(out, "api_key (secret)") ||
		!strings.Contains(out, "browser") || !strings.Contains(out, "device") {
		t.Fatalf("account methods: code=%d out=%q err=%q", code, out, errOut)
	}
	out, errOut, code = f.run("account", "list")
	if code != 0 || !strings.Contains(out, "NAME") || !strings.Contains(out, "Work account") ||
		!strings.Contains(out, "cooling") || !strings.Contains(out, "rate limited") {
		t.Fatalf("account list: code=%d out=%q err=%q, want the name column", code, out, errOut)
	}
	if !strings.Contains(out, "58% left (5-hour limit)") || strings.Contains(out, "Code review") || strings.Contains(out, "Extra usage") {
		t.Fatalf("account list: %q, want the tightest window as left%%, not a feature's or a paid budget's", out)
	}
}

func TestCLIAccountQuotaHistory(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "quota-history", "work", "--since", "24h")
	f.mu.Lock()
	query := f.historyQuery
	f.mu.Unlock()
	if code != 0 || query != "since=24h" {
		t.Fatalf("quota-history: code=%d query=%q err=%q", code, query, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "LEFT") || !strings.Contains(lines[1], "check") || !strings.Contains(lines[1], "5-hour limit 60% left, Weekly limit 93% left") ||
		!strings.Contains(lines[2], "reply") || !strings.Contains(lines[2], "5-hour limit 58% left") {
		t.Fatalf("quota-history printed %q, want the two readings oldest first with their windows as left%%", out)
	}
}

func TestCLIAccountQuotaFormat(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "quota", "work")
	reset := time.Unix(2_000_000_000, 0).Local().Format("2006-01-02 15:04")
	if code != 0 || !strings.Contains(out, "plan: Test plan") || !strings.Contains(out, "LEFT") ||
		!strings.Contains(out, "58% left") || !strings.Contains(out, "93% left") || !strings.Contains(out, "5 hours") || !strings.Contains(out, "7 days") ||
		!strings.Contains(out, "resets:\n  Full reset, cr-1, expires ") || !strings.Contains(out, "  Weekly reset, cr-2, 2 left, not usable: being used\n") || strings.Contains(out, "Manual resets") || !strings.Contains(out, reset) ||
		!strings.Contains(out, "1,425 / 20,000 requests") || strings.Contains(out, "limits[") {
		t.Fatalf("account quota: code=%d out=%q err=%q", code, out, errOut)
	}
	raw, errOut, code := f.run("account", "quota", "work", "--json")
	if code != 0 || !strings.Contains(raw, `"five_hour"`) || !strings.Contains(raw, `"used_percent":42`) || errOut != "" {
		t.Fatalf("account quota --json: code=%d out=%q err=%q, want the body unchanged", code, raw, errOut)
	}
}

func TestCLIAccountUnknownSubcommand(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "frobnicate")
	if code != 2 || out != "" || !strings.Contains(errOut, `unknown account command "frobnicate"`) ||
		!strings.Contains(errOut, "account add <provider>") || !strings.Contains(errOut, "account import <file>") {
		t.Fatalf("account frobnicate: code=%d out=%q err=%q, want 2, the name and the valid ones", code, out, errOut)
	}
	if out, errOut, code := f.run("account"); code != 0 || errOut != "" || !strings.Contains(out, "usage: pluxy account <command>") {
		t.Errorf("pluxy account alone: %d %q %q, want the group's help and exit 0", code, out, errOut)
	}
}

func TestCLIAccountAddShortExtensionName(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("sk-short\n", false, "account", "add", "ext", "--method", "api_key", "--id", "short-1")
	if code != 0 || !strings.Contains(out, "account short-1 added") {
		t.Fatalf("account add with a short name: code=%d out=%q err=%q", code, out, errOut)
	}
	if starts, _ := f.start(); len(starts) != 1 || starts[0]["extension"] != "test/ext" {
		t.Fatalf("core was sent %v, want the extension test/ext", starts)
	}
	r := management.LoginMethodsReply{Extensions: []management.LoginMethods{{Extension: "a/ext"}, {Extension: "b/ext"}, {Extension: "b/other"}}}
	if _, err := methodsFor(r, "ext"); err == nil || !strings.Contains(err.Error(), "a/ext, b/ext") || strings.Contains(err.Error(), "other") {
		t.Errorf("a name two extensions share: %v, want an error that lists both", err)
	}
	if m, err := methodsFor(r, "other"); err != nil || m.Extension != "b/other" {
		t.Errorf("a name one extension has: %v %v", m, err)
	}
	if _, err := methodsFor(r, "x/ext"); err == nil || !strings.Contains(err.Error(), "no extension") {
		t.Errorf("a full ID that is not installed: %v, want the refusal", err)
	}
}

func TestCLIAccountAddMissingValuesNamed(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.runIn("only-one\n", false, "account", "add", "test/ext", "--method", "url_key", "--id", "uk-1")
	want := "the sign-in needs API key: standard input gave 1 line, and it reads one line for each value, in this order: Base URL, API key, Quota (optional)"
	if code != 2 || !strings.Contains(errOut, want) {
		t.Fatalf("one line for two values: code=%d err=%q, want it to contain %q", code, errOut, want)
	}
	_, errOut, code = f.runIn("", false, "account", "add", "test/ext", "--method", "url_key", "--id", "uk-2")
	want = "the sign-in needs Base URL, API key: standard input gave no line, and"
	if code != 2 || !strings.Contains(errOut, want) {
		t.Fatalf("no line for two values: code=%d err=%q, want it to contain %q", code, errOut, want)
	}
	_, errOut, code = f.runIn("", false, "account", "add", "test/ext", "--method", "url_key", "--input", "base_url=https://example.test")
	if code != 2 || !strings.Contains(errOut, "in this order: API key, Quota (optional)") {
		t.Errorf("base URL given by flag: code=%d err=%q, want only the fields read from standard input", code, errOut)
	}
}

func TestFollowLoginAsksNothingAgainAfterEndOfInput(t *testing.T) {
	shortLoginWait(t)
	old := accountAnswerWait
	accountAnswerWait = 200 * time.Millisecond
	t.Cleanup(func() { accountAnswerWait = old })
	f := newFakeAccountCore(t)
	_, errOut, code := f.runIn("", true, "account", "add", "test/ext", "--method", "opt_then_passphrase", "--id", "again-1")
	if code != 2 || !strings.Contains(errOut, "the sign-in still asks for Passphrase") {
		t.Fatalf("account add with a prompt that stays up after input ended: code=%d err=%q, want 2 and why", code, errOut)
	}
	if strings.Contains(errOut, "give the value again") {
		t.Errorf("the command asked for the value again after standard input ended: %q", errOut)
	}
	if n := strings.Count(errOut, "Enter the passphrase."); n != 1 {
		t.Errorf("the prompt's message was printed %d times, want once: %q", n, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 1 {
		t.Errorf("the sign-in was not cancelled: %v", cancelled)
	}
}

func TestCLIAccountEndOfInputErrorStartsOnItsOwnLine(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.runIn("", true, "account", "add", "test/ext", "--method", "opt_secret", "--id", "line-1")
	if code != 2 || !strings.Contains(errOut, "Note: \npluxy: the sign-in needs API key:") {
		t.Fatalf("account add with input ended at an optional field: code=%d err=%q, want 2 and the error on its own line", code, errOut)
	}
	_, errOut, code = f.runIn("", false, "account", "add", "test/ext", "--method", "opt_secret", "--id", "line-2")
	if code != 2 || strings.HasPrefix(errOut, "\n") || strings.Contains(errOut, "\n\n") {
		t.Fatalf("piped account add with no input: code=%d err=%q, want 2 and no empty line", code, errOut)
	}
}

func TestCLIAccountLoginPromptAfterEndOfInput(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	_, errOut, code := f.runIn("", true, "account", "login", "work", "--method", "opt_then_secret")
	if code != 2 || !strings.Contains(errOut, "the sign-in needs API key and standard input has no more lines:") {
		t.Fatalf("account login with input ended: code=%d err=%q, want 2 and what it needs", code, errOut)
	}
	if strings.Contains(errOut, "API key: ") {
		t.Errorf("the secret field's label was printed after standard input ended: %q", errOut)
	}
	if !strings.Contains(errOut, "Enter the key.") {
		t.Errorf("the prompt's message was not printed: %q", errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 1 {
		t.Errorf("the sign-in was not cancelled: %v", cancelled)
	}
}

func TestCLIAccountListShowsFromHome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == management.Prefix+"/accounts" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"accounts":[{"id":"shared","public_id":"acc_1","name":"Home work","extension":"test/ext","source":"home","health":{"state":"ok"}}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	code := runCLI([]string{"account", "list", "--url", srv.URL, "--key", "test-key"}, &out, &errOut, func(string) string { return "" })
	if code != 0 || errOut.Len() != 0 || !strings.Contains(out.String(), "from home") {
		t.Fatalf("account list: code=%d out=%q err=%q, want 'from home'", code, out.String(), errOut.String())
	}
}

func TestCLIAccountListMarksQuotaOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == management.Prefix+"/accounts" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"accounts":[` +
				`{"id":"watch","public_id":"acc_1","name":"Ollama","extension":"pluxy/ollama-quota","source":"config","quota_only":true,"health":{"state":"ok"}},` +
				`{"id":"serve","public_id":"acc_2","name":"Claude","extension":"pluxy/claude","source":"config","health":{"state":"ok"}}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	code := runCLI([]string{"account", "list", "--url", srv.URL, "--key", "test-key"}, &out, &errOut, func(string) string { return "" })
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("account list: code=%d err=%q", code, errOut.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		marked := strings.Contains(line, "quota only")
		switch {
		case strings.HasPrefix(line, "watch") && !marked:
			t.Errorf("quota-only account line %q lacks the marker", line)
		case strings.HasPrefix(line, "serve") && marked:
			t.Errorf("serving account line %q has the marker", line)
		}
	}
}

func (f *fakeAccountCore) resetsSent() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.resetCalls
}

func TestCLIAccountUseResetRefusesWithoutYesOrTerminal(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("y\n", false, "account", "use-reset", "work", "cr-1")
	if code != 2 || out != "" || !strings.Contains(errOut, "--yes") {
		t.Fatalf("use-reset without --yes or a terminal: code=%d out=%q err=%q, want 2 and a request to add --yes", code, out, errOut)
	}
	if calls := f.resetsSent(); len(calls) != 0 {
		t.Errorf("use-reset without --yes or a terminal called core with %v", calls)
	}
}

func TestCLIAccountUseResetAsksOnATerminal(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("n\n", true, "account", "use-reset", "work", "cr-1")
	if code != 0 || out != "" || !strings.Contains(errOut, `Use reset "Full reset" on work? It cannot be undone. [y/N]`) || len(f.resetsSent()) != 0 {
		t.Fatalf("declined use-reset: code=%d out=%q err=%q calls=%v, want the question and no call", code, out, errOut, f.resetsSent())
	}
	out, errOut, code = f.runIn("y\n", true, "account", "use-reset", "work", "cr-1")
	if calls := f.resetsSent(); code != 0 || len(calls) != 1 || calls[0]["reset"] != "cr-1" || !strings.Contains(out, "reset used: 2 limits reset") || !strings.Contains(out, "resets left: 1 usable of 1") {
		t.Fatalf("confirmed use-reset: code=%d out=%q err=%q calls=%v", code, out, errOut, calls)
	}
}

func TestCLIAccountUseResetYesSendsTheRequestID(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.run("account", "use-reset", "work", "cr-1", "--yes", "--request-id", "retry-0001")
	if calls := f.resetsSent(); code != 0 || len(calls) != 1 || calls[0]["request_id"] != "retry-0001" {
		t.Fatalf("use-reset --yes --request-id: code=%d err=%q calls=%v", code, errOut, calls)
	}
}

func TestCLIAccountUseResetPrintsTheRequestIDOfAnUnknownOutcome(t *testing.T) {
	f := newFakeAccountCore(t)
	f.resetStatus = http.StatusBadGateway
	_, errOut, code := f.run("account", "use-reset", "work", "cr-1", "--yes")
	calls := f.resetsSent()
	if len(calls) != 1 {
		t.Fatalf("use-reset on a 502 sent %v, want one call", calls)
	}
	sent, _ := calls[0]["request_id"].(string)
	if code == 0 || !protocol.ValidResetRequestID(sent) || !strings.Contains(errOut, "--request-id "+sent) {
		t.Fatalf("use-reset on a 502: code=%d err=%q sent %q, want the request id the CLI sent, to retry with", code, errOut, sent)
	}
}

func TestCLIAccountUseResetSaysNothingIsUnknownWhenCoreDidNotCallTheProvider(t *testing.T) {
	f := newFakeAccountCore(t)
	f.resetStatus = http.StatusServiceUnavailable
	_, errOut, code := f.run("account", "use-reset", "work", "cr-1", "--yes")
	if code == 0 || strings.Contains(errOut, "outcome is unknown") {
		t.Fatalf("use-reset on a 503: code=%d err=%q, want a plain error without the unknown-outcome hint", code, errOut)
	}
}
