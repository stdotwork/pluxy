package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

type askCore struct {
	sent   map[string]any
	auth   string
	events []usage.Event
	fails  bool
}

func (c *askCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch strings.TrimPrefix(r.URL.Path, management.Prefix) {
	case "/models":
		_, _ = io.WriteString(w, `{"models":[{"id":"draws","chat":false},{"id":"talks","chat":true},{"id":"also","chat":true}]}`)
	case "/client-keys":
		reply(management.ClientKeysReply{Keys: []management.ClientKey{{ID: "k0", Ended: true}, {ID: "k1", Label: "Laptop", Accounts: &[]string{"a"}}, {ID: "k2", Label: "Any"}}})
	case "/client-keys/k1/reveal":
		reply(management.NewClientKeyReply{Value: "narrow"})
	case "/client-keys/k2/reveal":
		reply(management.NewClientKeyReply{Value: "wide"})
	case "/usage/events":
		out := management.UsageEventsReply{Enabled: true}
		out.Events = c.events
		reply(out)
	case "/v1/chat/completions":
		c.auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&c.sent)
		w.Header().Set("X-CPA-TRACE-ID", "20261225-abc")
		if c.fails {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"every account is used up"}}`)
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\ndata: [DONE]\n\n")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestAskSendsOneMessageAsAnAppDoes(t *testing.T) {
	core := &askCore{events: []usage.Event{{ID: "20261225-abc", Model: "talks", AccountName: "Work"}}}
	srv := httptest.NewServer(core)
	defer srv.Close()
	f := &peopleCore{srv: srv}
	out, errOut, code := f.run("ask", "Say", "hello")
	if code != exitOK || out != "Hello\n" || !strings.HasPrefix(errOut, "talks through Work") {
		t.Errorf("ask: exit %d, %q, %q", code, out, errOut)
	}
	if core.auth != "Bearer wide" || core.sent["model"] != "talks" {
		t.Errorf("sent %v with %q, want the first chat model and a key that may use every account", core.sent, core.auth)
	}
	if msg, _ := json.Marshal(core.sent["messages"]); !strings.Contains(string(msg), "Say hello") {
		t.Errorf("messages %s", msg)
	}
	core.events = []usage.Event{{Model: "gone"}, {Model: "also"}}
	if f.run("ask", "--client-key", "laptop", "hi"); core.sent["model"] != "also" || core.auth != "Bearer narrow" {
		t.Errorf("sent %v with %q, want the model asked last and the key named", core.sent, core.auth)
	}
	core.fails = true
	if _, errOut, code := f.run("ask", "hi"); code != exitFailed || !strings.Contains(errOut, "every account is used up") || !strings.Contains(errOut, "pluxy why 20261225-abc") {
		t.Errorf("a refused message: exit %d, %q", code, errOut)
	}
	if _, _, code := f.run("ask"); code != exitUsage {
		t.Errorf("nothing to ask: exit %d", code)
	}
}

func TestOpenOverSSHSaysHowToReachIt(t *testing.T) {
	for _, c := range []struct{ url, ssh, want string }{
		{"http://127.0.0.1:7589", "10.0.0.2 5000 10.0.0.1 22", "ssh -L 7589:127.0.0.1:7589 sam@10.0.0.1"},
		{"https://127.0.0.1", "10.0.0.2 5000 10.0.0.1 2222", "ssh -L 443:127.0.0.1:443 -p 2222 sam@10.0.0.1"},
		{"http://127.0.0.1:7589", "odd", ""},
	} {
		x := &invocation{client: &management.Client{URL: c.url}, getenv: func(k string) string {
			return map[string]string{"SSH_CONNECTION": c.ssh, "USER": "sam"}[k]
		}}
		if got := x.tunnel(); got != c.want {
			t.Errorf("%s over %s: %q, want %q", c.url, c.ssh, got, c.want)
		}
	}
}

func TestAddNamesTheInstallAProviderNeeds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, management.Prefix) {
		case "/login-methods":
			_, _ = io.WriteString(w, `{"extensions":[]}`)
		case "/setup":
			_, _ = io.WriteString(w, `{"picks":[{"id":"pluxy/claude","kind":"provider","title":"Claude"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	f := &peopleCore{srv: srv}
	if _, errOut, code := f.run("add", "claude"); code != exitNotFound || !strings.Contains(errOut, "pluxy ext install pluxy/claude") {
		t.Errorf("exit %d, %q", code, errOut)
	}
}

func TestWrappedPromptsAndListsHang(t *testing.T) {
	for in, want := range map[string]string{
		"  1. one two three four\n": "  1. one two\n     three four\n",
		"one two three four? ":      "one two three\nfour? ",
	} {
		if got := wrapProse(in, 15); strings.TrimRight(got, " ") != strings.TrimRight(want, " ") {
			t.Errorf("%q wraps to %q, want %q", in, got, want)
		}
	}
}
