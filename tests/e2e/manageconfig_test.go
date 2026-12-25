package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/internal/server"
)

const secondClientKey = "second-client-key-e2e"

var placeholderText = regexp.MustCompile(`pluxy-redacted-[0-9a-f]{24}`)

type mcore struct {
	base, path string
	yaml       bool
}

func formats() []struct {
	name string
	yaml bool
} {
	return []struct {
		name string
		yaml bool
	}{{"json", false}, {"yaml", true}}
}

const upstreamRejectsModel = "upstream-rejects"

func startManaged(t *testing.T, isYAML bool, keys ...string) *mcore {
	t.Helper()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
		if bytes.Contains(body, []byte(`"model":"`+upstreamRejectsModel)) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"the upstream rejects this model","type":"invalid_request_error"}}`)
			return
		}
		u.streamReply(w, r, body)
	}
	close(u.release)
	if len(keys) == 0 {
		keys = []string{clientKey, secondClientKey}
	}
	manifest := filepath.Join(binDir, "pluxy-extension.json")
	dir := t.TempDir()
	c := &mcore{yaml: isYAML}
	var content func(port int) []byte
	if isYAML {
		c.path = filepath.Join(dir, "config.yaml")
		content = func(port int) []byte {
			var b strings.Builder
			b.WriteString("# core config for the e2e test\nserver:\n  host: 127.0.0.1\n  port: " + strconv.Itoa(port) + "\naccess:\n  api-keys:\n")
			for _, k := range keys {
				fmt.Fprintf(&b, "    - %q\n", k)
			}
			fmt.Fprintf(&b, "management:\n  secret-key: %q\n", managementKey)
			b.WriteString("routing:\n  strategy: round-robin # how accounts are picked\n")
			fmt.Fprintf(&b, "extension:\n  manifest: %q\n  accounts:\n    - id: upstream-1\n      settings:\n        base_url: %q\n      credential:\n        kind: api_key\n        api_key: %q\n", manifest, u.URL+"/v1", upstreamKey)
			return []byte(b.String())
		}
	} else {
		c.path = filepath.Join(dir, "config.json")
		cfg := map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    keys,
			"management_key": managementKey,
			"routing":        map[string]any{"strategy": "round-robin"},
			"extension": map[string]any{
				"manifest": manifest,
				"accounts": []any{map[string]any{
					"id":         "upstream-1",
					"settings":   map[string]any{"base_url": u.URL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
				}},
			},
		}
		b, _ := json.MarshalIndent(cfg, "", "  ")
		b = append(b, '\n')
		content = func(int) []byte { return b }
	}
	c.base, _, _ = startOnFreePort(t, filepath.Join(binDir, "pluxy"), c.path, content, noWatch...)
	return c
}

func mcall(t *testing.T, base, key, method, path string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	switch v := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+"/v0/management"+path, r)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if r != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (c *mcore) call(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	return mcall(t, c.base, managementKey, method, path, body)
}

func (c *mcore) expect(t *testing.T, want int, method, path string, body any) []byte {
	t.Helper()
	code, b := c.call(t, method, path, body)
	if code != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, code, want, b)
	}
	return b
}

func (c *mcore) file(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sha256Of(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

type configReply struct {
	Format  string `json:"format"`
	Hash    string `json:"hash"`
	Content string `json:"content"`
}

func (c *mcore) config(t *testing.T) configReply {
	t.Helper()
	var r configReply
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/config", nil), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil || e.Error.Code == "" {
		t.Fatalf("not an error reply: %s (%v)", body, err)
	}
	return e.Error.Code
}

func chatStatus(t *testing.T, base, key string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, base, key, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func wantNoSecrets(t *testing.T, what, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(text, s) {
			t.Errorf("%s shows %q:\n%s", what, s, text)
		}
	}
}

type snapshot struct {
	file string
	st   coreStatus
}

func (c *mcore) snap(t *testing.T) snapshot {
	t.Helper()
	return snapshot{c.file(t), status(t, c.base)}
}

func (c *mcore) wantSame(t *testing.T, before snapshot, what string) {
	t.Helper()
	if got := c.file(t); got != before.file {
		t.Errorf("%s changed the config file:\n%s\nwas:\n%s", what, got, before.file)
	}
	st := status(t, c.base)
	if st.Desired != before.st.Desired || st.Active != before.st.Active {
		t.Errorf("%s changed the revisions: desired %+v active %+v, were %+v and %+v", what, st.Desired, st.Active, before.st.Desired, before.st.Active)
	}
}

var managedSecrets = []string{clientKey, secondClientKey, managementKey, upstreamKey}

var keyHashInFile = regexp.MustCompile(`\$2[aby]\$\d{2}\$[./A-Za-z0-9]{53}`)

func fileKeyHash(t *testing.T, file string) string {
	t.Helper()
	hashes := keyHashInFile.FindAllString(file, -1)
	if len(hashes) != 1 {
		t.Fatalf("want one bcrypt hash in the config file, found %d:\n%s", len(hashes), file)
	}
	return hashes[0]
}

func TestManageConfigRead(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			r := c.config(t)
			disk := c.file(t)
			wantFormat := "json"
			if f.yaml {
				wantFormat = "yaml"
			}
			if r.Format != wantFormat {
				t.Errorf("format = %q, want %q", r.Format, wantFormat)
			}
			if r.Hash != sha256Of(disk) {
				t.Errorf("hash = %q, want %q", r.Hash, sha256Of(disk))
			}
			wantNoSecrets(t, "GET /config content", r.Content, managedSecrets...)
			if n := len(placeholderText.FindAllString(r.Content, -1)); n != 4 {
				t.Errorf("content holds %d placeholders, want 4 (two client keys, management key, upstream key):\n%s", n, r.Content)
			}
			if f.yaml {
				for _, comment := range []string{"# core config for the e2e test", "# how accounts are picked"} {
					if !strings.Contains(r.Content, comment) {
						t.Errorf("comment %q lost:\n%s", comment, r.Content)
					}
				}
				if len(strings.Split(r.Content, "\n")) != len(strings.Split(disk, "\n")) {
					t.Errorf("line count changed:\n%s", r.Content)
				}
			}
			_, raw := c.call(t, http.MethodGet, "/config", nil)
			wantNoSecrets(t, "GET /config reply", string(raw), managedSecrets...)
			if again := c.config(t); again.Content != r.Content {
				t.Error("two reads of an unchanged file differ")
			}
		})
	}
}

func TestManageConfigNeedsManagementKey(t *testing.T) {
	t.Parallel()
	c := startManaged(t, false)
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/config"}, {http.MethodPost, "/config/validate"}, {http.MethodPut, "/config"},
		{http.MethodGet, "/client-keys"}, {http.MethodPost, "/client-keys"}, {http.MethodPatch, "/client-keys/x"}, {http.MethodDelete, "/client-keys/x"},
		{http.MethodPost, "/management-key/rotate"}, {http.MethodPost, "/management-key/rotate/stage"}, {http.MethodPost, "/management-key/rotate/commit"},
		{http.MethodGet, "/settings"}, {http.MethodPatch, "/settings"},
	} {
		for _, key := range []string{"", "wrong-key", clientKey} {
			if code, b := mcall(t, c.base, key, call.method, call.path, `{}`); code != http.StatusUnauthorized {
				t.Errorf("%s %s with key %q: status %d, want 401: %s", call.method, call.path, key, code, b)
			}
		}
		if code, b := mcall(t, c.base, managementKey, http.MethodGet, "/status", nil); code != http.StatusOK {
			t.Fatalf("GET /status with the management key: %d %s", code, b)
		}
	}
	if code := chatStatus(t, c.base, clientKey); code != http.StatusOK {
		t.Errorf("chat after rejected calls: %d", code)
	}
}

func (c *mcore) hostLine() string {
	if c.yaml {
		return "  host: 127.0.0.1\n"
	}
	return `"listen": "127.0.0.1:0"`
}

func (c *mcore) strategyLine(to string) (from, replacement string) {
	if c.yaml {
		return "strategy: round-robin", "strategy: " + to
	}
	return `"strategy": "round-robin"`, `"strategy": "` + to + `"`
}

func TestManageConfigValidate(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			r := c.config(t)
			before := c.snap(t)
			type verdict struct {
				Valid bool   `json:"valid"`
				Error string `json:"error"`
			}
			validate := func(content string) (int, verdict, string) {
				code, b := c.call(t, http.MethodPost, "/config/validate", map[string]string{"content": content})
				var v verdict
				if code == http.StatusOK {
					if err := json.Unmarshal(b, &v); err != nil {
						t.Fatalf("validate reply %s: %v", b, err)
					}
				}
				return code, v, string(b)
			}
			ph := placeholderText.FindString(r.Content)

			t.Run("the document as read is valid", func(t *testing.T) {
				if code, v, raw := validate(r.Content); code != 200 || !v.Valid {
					t.Errorf("status %d: %s", code, raw)
				}
			})
			if f.yaml {
				var chain strings.Builder
				chain.WriteString("a0: &a0 [fake-chain]\n")
				for i := 1; i <= 40; i++ {
					fmt.Fprintf(&chain, "a%d: &a%d [*a%d, *a%d]\n", i, i, i-1, i-1)
				}
				chain.WriteString("password: *a40\n")
				for name, doc := range map[string]string{"a self-referencing alias": "x: &a [*a]\npassword: *a\n", "a chain of aliases": chain.String()} {
					t.Run(name, func(t *testing.T) {
						start := time.Now()
						if code, v, raw := validate(doc); code != 200 || v.Valid || time.Since(start) > 5*time.Second {
							t.Errorf("status %d after %v: %s", code, time.Since(start), raw)
						}
						if code, b := c.call(t, http.MethodGet, "/config", nil); code != http.StatusOK {
							t.Fatalf("core stopped answering: %d %s", code, b)
						}
					})
				}
			}
			t.Run("a bad routing value", func(t *testing.T) {
				var bad string
				if f.yaml {
					bad = strings.Replace(r.Content, "routing:\n", "routing:\n  retry:\n    max-retry-credentials: [not, a, number]\n", 1)
				} else {
					from, to := c.strategyLine("no-such-strategy")
					bad = replaceOnce(t, r.Content, from, to)
				}
				code, v, raw := validate(bad)
				if code != 200 || v.Valid || v.Error == "" {
					t.Errorf("status %d: %s", code, raw)
				}
			})
			t.Run("a changed listen", func(t *testing.T) {
				var bad string
				if f.yaml {
					bad = replaceOnce(t, r.Content, "  port: "+portOf(t, c.file(t)), "  port: "+strconv.Itoa(freePort(t)))
				} else {
					bad = replaceOnce(t, r.Content, c.hostLine(), `"listen": "127.0.0.1:1"`)
				}
				code, v, raw := validate(bad)
				if code != 200 || !v.Valid || !strings.Contains(raw, "next time pluxy starts") {
					t.Errorf("status %d: %s", code, raw)
				}
			})
			t.Run("a placeholder on a non-secret key", func(t *testing.T) {
				to := `"listen": "` + ph + `"`
				if f.yaml {
					to = "  host: " + ph + "\n"
				}
				code, v, raw := validate(replaceOnce(t, r.Content, c.hostLine(), to))
				if code != 200 || v.Valid || v.Error == "" {
					t.Errorf("status %d: %s", code, raw)
				}
			})
			t.Run("a document that does not parse", func(t *testing.T) {
				bad := "{ not json"
				if f.yaml {
					bad = "server: [unclosed\n"
				}
				code, v, raw := validate(bad)
				if code != 200 || v.Valid || v.Error == "" {
					t.Errorf("status %d: %s", code, raw)
				}
			})
			t.Run("an unknown placeholder", func(t *testing.T) {
				unknown := strings.Replace(r.Content, ph, "pluxy-redacted-000000000000000000000000", 1)
				code, b := c.call(t, http.MethodPost, "/config/validate", map[string]string{"content": unknown})
				if code != http.StatusConflict || errorCode(t, b) != "conflict" {
					t.Errorf("status %d: %s", code, b)
				}
			})
			t.Run("the document must be sent", func(t *testing.T) {
				if code, b := c.call(t, http.MethodPost, "/config/validate", `{}`); code != http.StatusBadRequest {
					t.Errorf("status %d: %s", code, b)
				}
				if code, b := c.call(t, http.MethodPost, "/config/validate", `{"content":"x","extra":1}`); code != http.StatusBadRequest {
					t.Errorf("unknown field: status %d: %s", code, b)
				}
			})
			c.wantSame(t, before, "validating")
		})
	}
}

func portOf(t *testing.T, file string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^  port: (\d+)$`).FindStringSubmatch(file)
	if m == nil {
		t.Fatalf("no port in\n%s", file)
	}
	return m[1]
}

func TestManageConfigPut(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			r := c.config(t)
			disk := c.file(t)
			before := status(t, c.base)

			from, to := c.strategyLine("fill-first")
			content := replaceOnce(t, r.Content, from, to)
			want := replaceOnce(t, disk, from, to)
			if f.yaml {
				content = replaceOnce(t, content, "# how accounts are picked", "# picked by the test")
				want = replaceOnce(t, want, "# how accounts are picked", "# picked by the test")
			}
			var reply configReply
			if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodPut, "/config", map[string]string{"content": content, "base_hash": r.Hash}), &reply); err != nil {
				t.Fatal(err)
			}

			got := c.file(t)
			if got != want {
				t.Errorf("config file:\n%s\nwant:\n%s", got, want)
			}
			if strings.Contains(got, "pluxy-redacted-") {
				t.Errorf("a placeholder was written to the config file:\n%s", got)
			}
			for _, s := range managedSecrets {
				if s != managementKey && !strings.Contains(got, s) {
					t.Errorf("secret %q is not in the config file", s)
				}
			}
			if !server.KeyMatches(fileKeyHash(t, got), managementKey) || strings.Contains(got, managementKey) {
				t.Errorf("the config file does not hold the management key's hash, or holds the key:\n%s", got)
			}
			if reply.Hash != sha256Of(got) || reply.Format == "" {
				t.Errorf("reply = %+v, want the new file's hash", reply)
			}
			wantNoSecrets(t, "PUT /config reply", reply.Content, managedSecrets...)

			st := status(t, c.base)
			if st.Active.Revision != before.Active.Revision+1 || st.Active.Hash != sha256Of(got) {
				t.Errorf("active = %+v, was %+v; want the next revision with hash %s", st.Active, before.Active, sha256Of(got))
			}
			if st.Desired.Revision != st.Active.Revision || st.Desired.Hash != st.Active.Hash || st.Desired.Error != "" {
				t.Errorf("desired = %+v, active = %+v", st.Desired, st.Active)
			}

			for _, k := range []string{clientKey, secondClientKey} {
				if code := chatStatus(t, c.base, k); code != http.StatusOK {
					t.Errorf("chat with %s after the write: %d", k, code)
				}
			}
			var set struct {
				Routing struct {
					Strategy string `json:"strategy"`
				} `json:"routing"`
			}
			if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/settings", nil), &set); err != nil || set.Routing.Strategy != "fill-first" {
				t.Errorf("settings strategy = %q, %v", set.Routing.Strategy, err)
			}

			after := c.snap(t)
			b := c.expect(t, http.StatusConflict, http.MethodPut, "/config", map[string]string{"content": r.Content, "base_hash": r.Hash})
			if errorCode(t, b) != "conflict" {
				t.Errorf("stale hash: %s", b)
			}
			c.wantSame(t, after, "a write with a stale base_hash")

			fresh := c.config(t)
			unknown := strings.Replace(fresh.Content, placeholderText.FindString(fresh.Content), "pluxy-redacted-000000000000000000000000", 1)
			c.expect(t, http.StatusConflict, http.MethodPut, "/config", map[string]string{"content": unknown, "base_hash": fresh.Hash})
			c.wantSame(t, after, "a write with an unknown placeholder")

			c.expect(t, http.StatusBadRequest, http.MethodPut, "/config", `{"base_hash":"x"}`)
			c.wantSame(t, after, "a write without content")
		})
	}
}

func TestManageConfigPutRefusedDocument(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			r := c.config(t)
			before := c.snap(t)
			manifest := filepath.Join(binDir, "pluxy-extension.json")

			bad := map[string]string{
				"a manifest that does not exist": replaceOnce(t, r.Content, strconv.Quote(manifest), strconv.Quote(filepath.Join(binDir, "no-such-extension.json"))),
				"a document that does not parse": "{ not json",
			}
			if f.yaml {
				bad["a document that does not parse"] = "server: [unclosed\n"
			}
			for name, content := range bad {
				b := c.expect(t, http.StatusUnprocessableEntity, http.MethodPut, "/config", map[string]string{"content": content, "base_hash": r.Hash})
				if code := errorCode(t, b); code != "refused" {
					t.Errorf("%s: error code %q: %s", name, code, b)
				}
				wantNoSecrets(t, name+": reply", string(b), managedSecrets...)
				c.wantSame(t, before, name)
				if st := status(t, c.base); st.Desired.Error != "" {
					t.Errorf("%s left an error on desired: %+v", name, st.Desired)
				}
			}
			if code := chatStatus(t, c.base, clientKey); code != http.StatusOK {
				t.Errorf("chat after refused writes: %d", code)
			}
			from, to := c.strategyLine("fill-first")
			c.expect(t, http.StatusOK, http.MethodPut, "/config", map[string]string{"content": replaceOnce(t, r.Content, from, to), "base_hash": r.Hash})
		})
	}
}

type keyView struct {
	ID     string `json:"id"`
	Masked string `json:"masked"`
	Label  string `json:"label"`
}

func (c *mcore) keys(t *testing.T) []keyView {
	t.Helper()
	var r struct {
		Keys []keyView `json:"keys"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/client-keys", nil), &r); err != nil {
		t.Fatal(err)
	}
	return r.Keys
}

func mask(k string) string { return k[:2] + "******" + k[len(k)-2:] }

func TestManageClientKeys(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml, clientKey, secondClientKey, "short")

			_, raw := c.call(t, http.MethodGet, "/client-keys", nil)
			wantNoSecrets(t, "GET /client-keys", string(raw), clientKey, secondClientKey, "short")
			listed := c.keys(t)
			masks := map[string]bool{}
			for _, k := range listed {
				if k.ID == "" {
					t.Errorf("key without an ID: %+v", k)
				}
				masks[k.Masked] = true
			}
			if len(listed) != 3 || !masks[mask(clientKey)] || !masks[mask(secondClientKey)] || !masks["**********"] {
				t.Errorf("keys = %+v, want masks %q, %q and a fully hidden short key", listed, mask(clientKey), mask(secondClientKey))
			}

			rev := status(t, c.base).Active.Revision
			var added struct {
				Key   keyView `json:"key"`
				Value string  `json:"value"`
			}
			if err := json.Unmarshal(c.expect(t, http.StatusCreated, http.MethodPost, "/client-keys", nil), &added); err != nil {
				t.Fatal(err)
			}
			if len(added.Value) < 16 || added.Key.Masked != mask(added.Value) || added.Key.ID == "" {
				t.Errorf("added = %+v", added)
			}
			if !strings.Contains(c.file(t), added.Value) {
				t.Errorf("the new key is not in the config file:\n%s", c.file(t))
			}
			if code := chatStatus(t, c.base, added.Value); code != http.StatusOK {
				t.Errorf("chat with the new key: %d", code)
			}
			if st := status(t, c.base); st.Active.Revision != rev+1 || st.Active.Hash != sha256Of(c.file(t)) {
				t.Errorf("active = %+v after adding, was revision %d", st.Active, rev)
			}
			_, raw = c.call(t, http.MethodGet, "/client-keys", nil)
			wantNoSecrets(t, "GET /client-keys after adding", string(raw), added.Value)
			if len(c.keys(t)) != 4 {
				t.Errorf("keys = %+v, want 4", c.keys(t))
			}
			if f.yaml && (!strings.Contains(c.file(t), "# core config for the e2e test") || !strings.Contains(c.file(t), "# how accounts are picked")) {
				t.Errorf("comments lost:\n%s", c.file(t))
			}
			c.expect(t, http.StatusOK, http.MethodGet, "/config", nil)

			c.expect(t, http.StatusNoContent, http.MethodDelete, "/client-keys/"+added.Key.ID, nil)
			if code := chatStatus(t, c.base, added.Value); code != http.StatusUnauthorized {
				t.Errorf("chat with the removed key: %d, want 401", code)
			}
			for _, k := range []string{clientKey, secondClientKey, "short"} {
				if code := chatStatus(t, c.base, k); code != http.StatusOK {
					t.Errorf("chat with %s: %d", k, code)
				}
			}
			if strings.Contains(c.file(t), added.Value) {
				t.Error("the removed key is still in the config file")
			}
			if len(c.keys(t)) != 3 {
				t.Errorf("keys = %+v, want 3", c.keys(t))
			}

			before := c.snap(t)
			b := c.expect(t, http.StatusNotFound, http.MethodDelete, "/client-keys/"+added.Key.ID, nil)
			if errorCode(t, b) != "not_found" {
				t.Errorf("unknown ID: %s", b)
			}
			c.expect(t, http.StatusNotFound, http.MethodDelete, "/client-keys/no-such-id", nil)
			c.wantSame(t, before, "deleting an unknown ID")
		})
	}
}

func TestManageClientKeysKeepsLastKey(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml, clientKey)
			keys := c.keys(t)
			if len(keys) != 1 {
				t.Fatalf("keys = %+v", keys)
			}
			before := c.snap(t)
			b := c.expect(t, http.StatusConflict, http.MethodDelete, "/client-keys/"+keys[0].ID, nil)
			if errorCode(t, b) != "conflict" {
				t.Errorf("last key: %s", b)
			}
			c.wantSame(t, before, "deleting the last key")
			if code := chatStatus(t, c.base, clientKey); code != http.StatusOK {
				t.Errorf("chat with the last key: %d", code)
			}
		})
	}
}

func TestManageManagementKeyRotate(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			var rot struct {
				Value string `json:"value"`
			}
			if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodPost, "/management-key/rotate", nil), &rot); err != nil {
				t.Fatal(err)
			}
			if len(rot.Value) < 16 || rot.Value == managementKey {
				t.Fatalf("new key = %q", rot.Value)
			}
			if code, _ := mcall(t, c.base, managementKey, http.MethodGet, "/status", nil); code != http.StatusUnauthorized {
				t.Errorf("old key: status %d, want 401", code)
			}
			if code, b := mcall(t, c.base, rot.Value, http.MethodGet, "/status", nil); code != http.StatusOK {
				t.Errorf("new key: status %d: %s", code, b)
			}
			disk := c.file(t)
			if !server.KeyMatches(fileKeyHash(t, disk), rot.Value) || strings.Contains(disk, rot.Value) || strings.Contains(disk, managementKey) {
				t.Errorf("config file after rotation:\n%s", disk)
			}
			if f.yaml && (strings.Count(disk, "secret-key:") != 1 || !strings.Contains(disk, "# how accounts are picked")) {
				t.Errorf("config file after rotation:\n%s", disk)
			}
			if code := chatStatus(t, c.base, clientKey); code != http.StatusOK {
				t.Errorf("chat after rotation: %d", code)
			}
			code, b := mcall(t, c.base, rot.Value, http.MethodGet, "/config", nil)
			if code != http.StatusOK {
				t.Fatalf("GET /config: %d %s", code, b)
			}
			wantNoSecrets(t, "GET /config after rotation", string(b), rot.Value)
		})
	}
}

type settingsReply struct {
	Routing struct {
		Strategy        string `json:"strategy"`
		SessionAffinity struct {
			Enabled bool  `json:"enabled"`
			TTLMS   int64 `json:"ttl_ms"`
		} `json:"session_affinity"`
		ForceModelPrefix         bool   `json:"force_model_prefix"`
		RequestRetry             *int   `json:"request_retry"`
		MaxAccounts              int    `json:"max_accounts"`
		MaxWaitMS                int64  `json:"max_wait_ms"`
		DisableCooling           bool   `json:"disable_cooling"`
		TransientErrorCooldownMS int64  `json:"transient_error_cooldown_ms"`
		QuotaResponseMode        string `json:"quota_response_mode"`
	} `json:"routing"`
	TokenCountEstimate    *bool  `json:"token_count_estimate"`
	ManagementAllowRemote bool   `json:"management_allow_remote"`
	Listen                string `json:"listen"`
	ListenAfterRestart    string `json:"listen_after_restart"`
	FromThisComputer      bool   `json:"from_this_computer"`
	CanRestart            bool   `json:"can_restart"`
}

func (c *mcore) settings(t *testing.T) settingsReply {
	t.Helper()
	var s settingsReply
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/settings", nil), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestManageSettings(t *testing.T) {
	t.Parallel()
	const patch = `{"routing": {"strategy": "fill-first", "session_affinity": {"enabled": true, "ttl_ms": 7200000}, "force_model_prefix": true, "request_retry": 2, "max_accounts": 2, "max_wait_ms": 5000, "disable_cooling": true, "transient_error_cooldown_ms": 20000, "quota_response_mode": "Retryable"}, "token_count_estimate": false}`
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			s := c.settings(t)
			wantRounds := s.Routing.RequestRetry == nil
			if f.yaml {
				wantRounds = s.Routing.RequestRetry != nil && *s.Routing.RequestRetry == 0
			}
			if s.Routing.Strategy != "round-robin" || s.Routing.SessionAffinity.Enabled == f.yaml || s.Routing.SessionAffinity.TTLMS != 3600000 || !wantRounds ||
				s.Routing.MaxAccounts != 0 || s.Routing.MaxWaitMS != 0 || s.Routing.DisableCooling || s.Routing.TransientErrorCooldownMS != 0 ||
				s.Routing.QuotaResponseMode != "usage-limit" || s.TokenCountEstimate == nil || !*s.TokenCountEstimate {
				t.Errorf("settings = %+v", s)
			}

			rev := status(t, c.base).Active.Revision
			var reply settingsReply
			if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodPatch, "/settings", patch), &reply); err != nil {
				t.Fatal(err)
			}
			for name, got := range map[string]settingsReply{"reply": reply, "a following GET": c.settings(t)} {
				r := got.Routing
				if r.Strategy != "fill-first" || !r.SessionAffinity.Enabled || r.SessionAffinity.TTLMS != 7200000 || !r.ForceModelPrefix || r.MaxAccounts != 2 || r.MaxWaitMS != 5000 ||
					r.RequestRetry == nil || *r.RequestRetry != 2 || !r.DisableCooling || r.TransientErrorCooldownMS != 20000 ||
					r.QuotaResponseMode != "retryable" || got.TokenCountEstimate == nil || *got.TokenCountEstimate {
					t.Errorf("%s = %+v", name, got)
				}
			}
			if st := status(t, c.base); st.Active.Revision != rev+1 || st.Active.Hash != sha256Of(c.file(t)) {
				t.Errorf("active = %+v after the patch, was revision %d", st.Active, rev)
			}

			if f.yaml {
				var doc struct {
					Routing struct {
						Strategy string         `yaml:"strategy"`
						Affinity bool           `yaml:"session-affinity"`
						TTL      string         `yaml:"session-affinity-ttl"`
						Force    bool           `yaml:"force-model-prefix"`
						Retry    map[string]int `yaml:"retry"`
					} `yaml:"routing"`
				}
				if err := yaml.Unmarshal([]byte(c.file(t)), &doc); err != nil {
					t.Fatal(err)
				}
				r := doc.Routing
				if r.Strategy != "fill-first" || !r.Affinity || r.TTL != "2h" || !r.Force || r.Retry["max-retry-credentials"] != 2 || r.Retry["max-retry-interval"] != 5 {
					t.Errorf("config.yaml routing = %+v in\n%s", r, c.file(t))
				}
				for _, comment := range []string{"# core config for the e2e test", "# how accounts are picked"} {
					if !strings.Contains(c.file(t), comment) {
						t.Errorf("comment %q lost:\n%s", comment, c.file(t))
					}
				}
			} else {
				var doc struct {
					Routing struct {
						Strategy string `json:"strategy"`
						Affinity struct {
							TTLMS int64 `json:"ttl_ms"`
						} `json:"session_affinity"`
						MaxAccounts int   `json:"max_accounts"`
						MaxWaitMS   int64 `json:"max_wait_ms"`
						Force       bool  `json:"force_model_prefix"`
					} `json:"routing"`
				}
				if err := json.Unmarshal([]byte(c.file(t)), &doc); err != nil {
					t.Fatal(err)
				}
				r := doc.Routing
				if r.Strategy != "fill-first" || !r.Force || r.Affinity.TTLMS != 7200000 || r.MaxAccounts != 2 || r.MaxWaitMS != 5000 {
					t.Errorf("config.json routing = %+v in\n%s", r, c.file(t))
				}
			}

			wantEstimate := `"token_count_estimate": false`
			if f.yaml {
				wantEstimate = "token_count_estimate: false"
			}
			if !strings.Contains(c.file(t), wantEstimate) {
				t.Errorf("file lacks %q:\n%s", wantEstimate, c.file(t))
			}
			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"token_count_estimate": true}`)
			if got := c.settings(t).TokenCountEstimate; got == nil || !*got {
				t.Errorf("token_count_estimate = %v after turning it on", got)
			}

			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"routing": {"strategy": "weighted"}}`)
			if got := c.settings(t).Routing.Strategy; got != "weighted" {
				t.Errorf("strategy = %q", got)
			}
			wantInFile := `"strategy": "weighted"`
			if f.yaml {
				wantInFile = "strategy: weighted-round-robin"
			}
			if !strings.Contains(c.file(t), wantInFile) {
				t.Errorf("file lacks %q:\n%s", wantInFile, c.file(t))
			}

			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"routing": {"session_affinity": {"enabled": false}}}`)
			if c.settings(t).Routing.SessionAffinity.Enabled {
				t.Error("session affinity is still on")
			}
			if !f.yaml && !strings.Contains(c.file(t), `"enabled": false`) {
				t.Errorf("config.json does not say session affinity is off:\n%s", c.file(t))
			}
		})
	}
}

func TestManageTransientErrorCooldownRoundTrip(t *testing.T) {
	t.Parallel()
	patchBody := func(v int64) string {
		t.Helper()
		b, err := json.Marshal(map[string]any{
			"routing": map[string]any{
				"transient_error_cooldown_ms": v,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			for _, tc := range []struct {
				name string
				want int64
			}{
				{"disabled", -1},
				{"core backoff", 0},
				{"milliseconds", 20000},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var reply settingsReply
					if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodPatch, "/settings", patchBody(tc.want)), &reply); err != nil {
						t.Fatal(err)
					}
					if got := reply.Routing.TransientErrorCooldownMS; got != tc.want {
						t.Errorf("PATCH reply = %v, want %v", got, tc.want)
					}
					first := c.settings(t).Routing.TransientErrorCooldownMS
					if first != tc.want {
						t.Errorf("GET /settings = %v, want %v", first, tc.want)
					}
					code, b := c.call(t, http.MethodPatch, "/settings", patchBody(first))
					if code != http.StatusOK {
						t.Fatalf("write-back PATCH (%v) = %d: %s", first, code, b)
					}
					if second := c.settings(t).Routing.TransientErrorCooldownMS; second != tc.want {
						t.Errorf("GET /settings after write-back = %v, want %v", second, tc.want)
					}
				})
			}
		})
	}
}

func TestManageSettingsRefusals(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			before := c.snap(t)
			for name, body := range map[string]string{
				"an unknown field":            `{"nope": 1}`,
				"an unknown routing field":    `{"routing": {"nope": 1}}`,
				"an old group name":           `{"routing": {"retry": {"max-retry-credentials": 1}}}`,
				"a value of the wrong type":   `{"routing": {"strategy": 5}}`,
				"not JSON":                    `{"routing": `,
				"an unknown strategy":         `{"routing": {"strategy": "random"}}`,
				"negative accounts":           `{"routing": {"max_accounts": -1}}`,
				"a negative wait":             `{"routing": {"max_wait_ms": -5}}`,
				"a wait over 30 days":         `{"routing": {"max_wait_ms": 2592000001}}`,
				"negative rounds":             `{"routing": {"request_retry": -1}}`,
				"a transient below -1":        `{"routing": {"transient_error_cooldown_ms": -2}}`,
				"an unknown quota mode":       `{"routing": {"quota_response_mode": "stop"}}`,
				"a non-boolean estimate":      `{"token_count_estimate": "no"}`,
				"a ttl as text":               `{"routing": {"session_affinity": {"enabled": true, "ttl_ms": "1h"}}}`,
				"a ttl of zero":               `{"routing": {"session_affinity": {"enabled": true, "ttl_ms": 0}}}`,
				"a valid field next to a bad": `{"routing": {"strategy": "fill-first", "max_accounts": -1}}`,
			} {
				code, b := c.call(t, http.MethodPatch, "/settings", body)
				if code != http.StatusBadRequest || errorCode(t, b) != "invalid_request" {
					t.Errorf("%s: status %d: %s", name, code, b)
				}
				c.wantSame(t, before, name)
			}
			if !f.yaml {
				c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"routing": {"session_affinity": {"ttl_ms": 7200000}}}`)
				c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"routing": {"session_affinity": {"enabled": false}}}`)
				before = c.snap(t)
				code, b := c.call(t, http.MethodPatch, "/settings", `{"routing": {"session_affinity": {"ttl_ms": 10800000}}}`)
				if code != http.StatusBadRequest {
					t.Errorf("ttl with affinity off: status %d: %s", code, b)
				}
				c.wantSame(t, before, "a ttl with affinity off")
			}
			if s := c.settings(t); s.Routing.Strategy != "round-robin" {
				t.Errorf("settings changed: %+v", s)
			}
		})
	}
}

func (c *mcore) labelOf(t *testing.T, masked string) string {
	t.Helper()
	for _, k := range c.keys(t) {
		if k.Masked == masked {
			return k.Label
		}
	}
	t.Fatalf("no key with mask %q in %+v", masked, c.keys(t))
	return ""
}

func TestManageClientKeyLabels(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml, clientKey, secondClientKey)
			if raw := string(c.expect(t, http.StatusOK, http.MethodGet, "/client-keys", nil)); strings.Contains(raw, "label") {
				t.Errorf("keys without a name show a label: %s", raw)
			}

			var added struct {
				Key   keyView `json:"key"`
				Value string  `json:"value"`
			}
			if err := json.Unmarshal(c.expect(t, http.StatusCreated, http.MethodPost, "/client-keys", map[string]string{"label": "  Claude Code  "}), &added); err != nil {
				t.Fatal(err)
			}
			if added.Key.Label != "Claude Code" || added.Key.Masked != mask(added.Value) {
				t.Errorf("added = %+v", added)
			}
			if got := c.labelOf(t, mask(added.Value)); got != "Claude Code" {
				t.Errorf("listed label = %q", got)
			}
			disk := c.file(t)
			if !strings.Contains(disk, "client_key_labels") || !strings.Contains(disk, "Claude Code") || !strings.Contains(disk, added.Key.ID) {
				t.Errorf("the label is not in the config file beside the keys:\n%s", disk)
			}
			if f.yaml && (!strings.Contains(disk, "# how accounts are picked") || !strings.Contains(disk, "# core config for the e2e test")) {
				t.Errorf("comments lost:\n%s", disk)
			}

			if code := chatStatus(t, c.base, added.Value); code != http.StatusOK {
				t.Fatalf("chat with the named key: %d", code)
			}
			if code := chatStatus(t, c.base, clientKey); code != http.StatusOK {
				t.Fatalf("chat with the plain key: %d", code)
			}
			p, raw := c.usageEvents(t, "")
			wantNoSecrets(t, "GET /usage/events", raw, clientKey, added.Value)
			if len(p.Events) != 2 || p.Events[0].KeyID != added.Key.ID || p.Events[0].Label != "Claude Code" || p.Events[1].Label != "" {
				t.Errorf("events: %s", raw)
			}

			first := c.keys(t)[0]
			var patched keyView
			if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+first.ID, map[string]string{"label": "Codex"}), &patched); err != nil {
				t.Fatal(err)
			}
			if patched.ID != first.ID || patched.Masked != first.Masked || patched.Label != "Codex" {
				t.Errorf("patched = %+v, key was %+v", patched, first)
			}
			if got := c.labelOf(t, first.Masked); got != "Codex" {
				t.Errorf("listed label after PATCH = %q", got)
			}
			if code := chatStatus(t, c.base, clientKey); code != http.StatusOK {
				t.Fatalf("chat with the renamed key: %d", code)
			}
			if p, raw = c.usageEvents(t, ""); len(p.Events) != 3 || p.Events[2].Label != "Codex" {
				t.Errorf("events after renaming: %s", raw)
			}
			cfg := c.config(t)
			if !strings.Contains(cfg.Content, "Codex") || !strings.Contains(cfg.Content, first.ID) {
				t.Errorf("GET /config hides the labels:\n%s", cfg.Content)
			}
			wantNoSecrets(t, "GET /config", cfg.Content, managedSecrets...)
			for _, clear := range []any{map[string]any{"label": nil}, map[string]string{"label": ""}, map[string]string{"label": "   "}} {
				c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+first.ID, map[string]string{"label": "Again"})
				patched = keyView{}
				if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+first.ID, clear), &patched); err != nil {
					t.Fatal(err)
				}
				if patched.Label != "" || c.labelOf(t, first.Masked) != "" || strings.Contains(c.file(t), "Again") {
					t.Errorf("clearing with %v: reply %+v, file:\n%s", clear, patched, c.file(t))
				}
			}

			before := c.snap(t)
			for name, body := range map[string]any{
				"65 characters": map[string]string{"label": strings.Repeat("x", 65)},
				"two lines":     map[string]string{"label": "a\nb"},
				"a number":      map[string]int{"label": 7},
				"no label":      map[string]string{},
				"another field": map[string]string{"name": "x"},
			} {
				b := c.expect(t, http.StatusBadRequest, http.MethodPatch, "/client-keys/"+first.ID, body)
				if errorCode(t, b) != "invalid_request" {
					t.Errorf("PATCH with %s: %s", name, b)
				}
				if name != "no label" {
					c.expect(t, http.StatusBadRequest, http.MethodPost, "/client-keys", body)
				}
			}
			c.wantSame(t, before, "refused labels")
			if b := c.expect(t, http.StatusNotFound, http.MethodPatch, "/client-keys/no-such-id", map[string]string{"label": "x"}); errorCode(t, b) != "not_found" {
				t.Errorf("unknown ID: %s", b)
			}
			c.wantSame(t, before, "naming an unknown ID")
			c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+first.ID, map[string]string{"label": strings.Repeat("é", 64)})
			c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+first.ID, map[string]any{"label": nil})

			for _, body := range []any{nil, "{}"} {
				var plain struct {
					Key keyView `json:"key"`
				}
				if err := json.Unmarshal(c.expect(t, http.StatusCreated, http.MethodPost, "/client-keys", body), &plain); err != nil {
					t.Fatal(err)
				}
				if plain.Key.Label != "" {
					t.Errorf("a key made with body %v has label %q", body, plain.Key.Label)
				}
				c.expect(t, http.StatusNoContent, http.MethodDelete, "/client-keys/"+plain.Key.ID, nil)
			}

			edited := c.config(t)
			c.expect(t, http.StatusOK, http.MethodPut, "/config", map[string]string{"content": replaceOnce(t, edited.Content, "Claude Code", "Typed by hand"), "base_hash": edited.Hash})
			if got := c.labelOf(t, mask(added.Value)); got != "Typed by hand" {
				t.Errorf("label read from the hand-edited file = %q\n%s", got, c.file(t))
			}

			c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+first.ID, map[string]string{"label": "Codex"})
			c.expect(t, http.StatusNoContent, http.MethodDelete, "/client-keys/"+added.Key.ID, nil)
			disk = c.file(t)
			if strings.Contains(disk, "Typed by hand") || strings.Contains(disk, added.Key.ID) || !strings.Contains(disk, "Codex") || !strings.Contains(disk, first.ID) {
				t.Errorf("config file after removing the named key:\n%s", disk)
			}
			c.expect(t, http.StatusNoContent, http.MethodDelete, "/client-keys/"+first.ID, nil)
			disk = c.file(t)
			if strings.Contains(disk, "Codex") || strings.Contains(disk, "client_key_labels") {
				t.Errorf("config file after removing the last named key keeps its label map:\n%s", disk)
			}
		})
	}
}

func TestManageClientKeyLabelsRefusesKeys(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml, clientKey, secondClientKey)
			first := c.keys(t)[0]
			before := c.snap(t)
			for name, label := range map[string]string{
				"a client key":          clientKey,
				"another client key":    secondClientKey,
				"the management key":    managementKey,
				"a key with its spaces": "  " + clientKey + " ",
			} {
				body := map[string]string{"label": label}
				for _, call := range []struct{ method, path string }{{http.MethodPatch, "/client-keys/" + first.ID}, {http.MethodPost, "/client-keys"}} {
					b := c.expect(t, http.StatusBadRequest, call.method, call.path, body)
					if errorCode(t, b) != "invalid_request" {
						t.Errorf("%s %s with %s: %s", call.method, call.path, name, b)
					}
					wantNoSecrets(t, call.method+" "+call.path+" with "+name, string(b), managedSecrets...)
				}
			}
			c.wantSame(t, before, "a key as a label")
		})
	}
}

func TestManageClientKeyLabelsThroughAliasOrMerge(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		block   func(id string) string
		freeKey bool
	}{
		{"an alias for the labels", func(id string) string { return "x-labels: &l\n  " + id + ": Shared\nclient_key_labels: *l\n" }, false},
		{"a merge key", func(id string) string {
			return "x-labels: &l\n  " + id + ": Shared\nclient_key_labels:\n  <<: *l\n"
		}, true},
		{"an alias for a label", func(id string) string { return "x-name: &n Shared\nclient_key_labels:\n  " + id + ": *n\n" }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := startManaged(t, true, clientKey, secondClientKey)
			keys := c.keys(t)
			first, second := keys[0], keys[1]
			cur := c.config(t)
			c.expect(t, http.StatusOK, http.MethodPut, "/config", map[string]string{"content": replaceOnce(t, cur.Content, "access:", tc.block(first.ID)+"access:"), "base_hash": cur.Hash})
			if got := c.labelOf(t, first.Masked); got != "Shared" {
				t.Fatalf("label in effect = %q\n%s", got, c.file(t))
			}
			before := c.snap(t)
			for _, label := range []any{"Mine", nil, ""} {
				b := c.expect(t, http.StatusUnprocessableEntity, http.MethodPatch, "/client-keys/"+first.ID, map[string]any{"label": label})
				var e struct {
					Error struct{ Code, Message string }
				}
				if err := json.Unmarshal(b, &e); err != nil || e.Error.Code != "refused" || !strings.Contains(e.Error.Message, "alias or merge in config.yaml") || !strings.Contains(e.Error.Message, "edit config.yaml") {
					t.Errorf("PATCH label %v: %s", label, b)
				}
				c.wantSame(t, before, fmt.Sprintf("PATCH label %v", label))
				if got := c.labelOf(t, first.Masked); got != "Shared" {
					t.Errorf("label after the refused PATCH = %q", got)
				}
			}
			if !tc.freeKey {
				c.expect(t, http.StatusUnprocessableEntity, http.MethodPatch, "/client-keys/"+second.ID, map[string]string{"label": "Two"})
				c.expect(t, http.StatusUnprocessableEntity, http.MethodPost, "/client-keys", map[string]string{"label": "Two"})
				c.wantSame(t, before, "naming a key beside aliased labels")
			} else {
				var patched keyView
				if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+second.ID, map[string]string{"label": " Two "}), &patched); err != nil {
					t.Fatal(err)
				}
				if got := c.labelOf(t, second.Masked); patched.Label != "Two" || got != "Two" || c.labelOf(t, first.Masked) != "Shared" {
					t.Errorf("reply %+v, listed %q, first key %q\n%s", patched, got, c.labelOf(t, first.Masked), c.file(t))
				}
				c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+second.ID, map[string]any{"label": nil})
			}
			c.expect(t, http.StatusNoContent, http.MethodDelete, "/client-keys/"+first.ID, nil)
		})
	}
}

func TestManageBodiesAreOneObject(t *testing.T) {
	t.Parallel()
	c := startManaged(t, false)
	first := c.keys(t)[0]
	before := c.snap(t)
	for _, tail := range []string{` {"label":"B"}`, " x", " 1", " {"} {
		for _, call := range []struct{ method, path, body string }{
			{http.MethodPatch, "/client-keys/" + first.ID, `{"label":"A"}`},
			{http.MethodPost, "/client-keys", `{"label":"A"}`},
			{http.MethodPost, "/config/validate", `{"content":"{}"}`},
			{http.MethodPatch, "/settings", `{}`},
		} {
			b := c.expect(t, http.StatusBadRequest, call.method, call.path, call.body+tail)
			if errorCode(t, b) != "invalid_request" {
				t.Errorf("%s %s with %q after the object: %s", call.method, call.path, tail, b)
			}
		}
	}
	c.wantSame(t, before, "bodies with data after the object")
	c.expect(t, http.StatusOK, http.MethodPatch, "/client-keys/"+first.ID, "{\"label\":\"A\"}\n \t")
}

func TestManageClientKeyLabelsRefusesBadFile(t *testing.T) {
	t.Parallel()
	c := startManaged(t, false)
	first := c.keys(t)[0]
	cur := c.config(t)
	before := c.snap(t)
	const oneLine = "label must be one line of at most 64 characters"
	const notAKey = "a label must not be the same as a client key, a quota key, an agent key or the management key"
	for name, bad := range map[string]struct{ label, refusal string }{
		"long":               {strings.Repeat("x", 65), oneLine},
		"two lines":          {"a\\nb", oneLine},
		"a client key":       {clientKey, notAKey},
		"the management key": {managementKey, notAKey},
	} {
		content := replaceOnce(t, cur.Content, `"client_keys"`, `"client_key_labels": {"`+first.ID+`": "`+bad.label+`"}, "client_keys"`)
		code, b := c.call(t, http.MethodPut, "/config", map[string]string{"content": content, "base_hash": cur.Hash})
		if code != http.StatusUnprocessableEntity || errorCode(t, b) != "refused" || !strings.Contains(string(b), bad.refusal) {
			t.Errorf("%s label in the file: status %d: %s, want 422 refused with %q", name, code, b, bad.refusal)
		}
		c.wantSame(t, before, name+" label in the file")
	}
}

func TestManageSettingsRemoteAccess(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			s := c.settings(t)
			if s.ManagementAllowRemote || s.Listen == "" || s.ListenAfterRestart != "" || !s.FromThisComputer {
				t.Fatalf("settings at the start = %+v", s)
			}
			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"management_allow_remote": true}`)
			want := `"management_allow_remote": true`
			if f.yaml {
				want = "allow-remote: true"
			}
			if !strings.Contains(c.file(t), want) {
				t.Errorf("file lacks %q:\n%s", want, c.file(t))
			}
			if !c.settings(t).ManagementAllowRemote {
				t.Error("management_allow_remote is not on after turning it on")
			}

			skipListenBeyondLoopbackOnADesktop(t)
			port := strings.TrimPrefix(c.base, "http://127.0.0.1:")
			everywhere, onlyHere := "0.0.0.0:"+port, "127.0.0.1:"+port
			if runtime.GOOS != "windows" {
				for _, want := range []string{everywhere, onlyHere} {
					c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"listen": "`+want+`"}`)
					if now := c.settings(t); now.Listen != want || now.ListenAfterRestart != "" {
						t.Errorf("after saving %s: listen %q, after restart %q, want it at once", want, now.Listen, now.ListenAfterRestart)
					}
				}
			}

			cur := c.config(t)
			content := regexp.MustCompile(`"listen": *"[^"]*"`).ReplaceAllString(cur.Content, `"listen": "`+everywhere+`"`)
			if f.yaml {
				content = replaceOnce(t, cur.Content, "host: 127.0.0.1", "host: 0.0.0.0")
			}
			c.expect(t, http.StatusOK, http.MethodPut, "/config", map[string]string{"content": content, "base_hash": cur.Hash})
			after := c.settings(t)
			if after.Listen != s.Listen || after.ListenAfterRestart != everywhere || !after.CanRestart {
				t.Errorf("after writing every address in the file: listen %q (was %q), after restart %q, can restart %v", after.Listen, s.Listen, after.ListenAfterRestart, after.CanRestart)
			}
			c.expect(t, http.StatusAccepted, http.MethodPost, "/restart", nil)
			var restarted settingsReply
			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
				code, b := tryCall(c.base, managementKey, http.MethodGet, "/settings")
				var got settingsReply
				if code == http.StatusOK && json.Unmarshal(b, &got) == nil && got.Listen == everywhere {
					restarted = got
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("core did not answer on 0.0.0.0:%s after a restart: %d %s", port, code, b)
				}
			}
			if restarted.ListenAfterRestart != "" {
				t.Errorf("after the restart %q still waits for one", restarted.ListenAfterRestart)
			}
		})
	}
}

func tryCall(base, key, method, path string) (int, []byte) {
	req, err := http.NewRequest(method, base+"/v0/management"+path, nil)
	if err != nil {
		return 0, nil
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestManageSettingsListenAppliesAtOnce(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			before := c.settings(t)
			old := c.base
			port := freePort(t)
			next := "127.0.0.1:" + strconv.Itoa(port)
			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"listen": "`+next+`"}`)
			if code, b := tryCall(old, managementKey, http.MethodGet, "/settings"); code != 0 {
				t.Errorf("the old address %s still answers: %d %s", old, code, b)
			}
			c.base = "http://" + next
			after := c.settings(t)
			if after.Listen != next || after.ListenAfterRestart != "" || before.Listen == after.Listen {
				t.Errorf("listen %q (was %q), after restart %q; want %q at once", after.Listen, before.Listen, after.ListenAfterRestart, next)
			}
			var status struct {
				Listen string `json:"listen"`
			}
			if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/status", nil), &status); err != nil || status.Listen != next {
				t.Errorf("status listen %q, %v; want %q", status.Listen, err, next)
			}
		})
	}
}

func TestManageSettingsKeepApplyingAfterAListenChangeToAnotherHost(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			port := strconv.Itoa(freePort(t))
			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"listen": "0.0.0.0:`+port+`"}`)
			c.base = "http://127.0.0.1:" + port
			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"packages": {"update_check": true}}`)
			var got struct {
				Packages struct {
					UpdateCheck bool `json:"update_check"`
				} `json:"packages"`
			}
			if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/settings", nil), &got); err != nil || !got.Packages.UpdateCheck {
				t.Errorf("packages.update_check %v, %v; want true after the listen change", got.Packages.UpdateCheck, err)
			}
		})
	}
}

func TestManageSettingsExtended(t *testing.T) {
	t.Parallel()
	type extendedSettings struct {
		Models struct {
			CatalogueRefresh bool `json:"catalogue_refresh"`
		} `json:"models"`
		Packages struct {
			UpdateCheck bool `json:"update_check"`
			AutoUpdate  bool `json:"auto_update"`
		} `json:"packages"`
		Usage struct {
			KeepDays int `json:"keep_days"`
		} `json:"usage"`
		TrustedProxies []string `json:"trusted_proxies"`
		Extensions     map[string]struct {
			ModelAlias []struct {
				Name        string `json:"name"`
				Alias       string `json:"alias"`
				Fork        bool   `json:"fork"`
				DisplayName string `json:"display_name"`
			} `json:"model_alias"`
			ExcludedModels []string `json:"excluded_models"`
		} `json:"extensions"`
	}
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			read := func() extendedSettings {
				t.Helper()
				var got extendedSettings
				if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/settings", nil), &got); err != nil {
					t.Fatal(err)
				}
				return got
			}

			got := read()
			if !got.Models.CatalogueRefresh || got.Packages.UpdateCheck || got.Packages.AutoUpdate || got.Usage.KeepDays != 90 || got.TrustedProxies == nil || len(got.TrustedProxies) != 0 || got.Extensions == nil || len(got.Extensions) != 0 {
				t.Fatalf("defaults = %+v", got)
			}

			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"packages": {"update_check": true, "auto_update": true}, "trusted_proxies": ["127.0.0.1", "10.0.0.0/8"]}`)
			got = read()
			if !got.Packages.UpdateCheck || !got.Packages.AutoUpdate || len(got.TrustedProxies) != 2 || got.TrustedProxies[0] != "127.0.0.1" || got.TrustedProxies[1] != "10.0.0.0/8" {
				t.Fatalf("after packages + trusted_proxies = %+v", got)
			}

			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"trusted_proxies": []}`)
			got = read()
			if got.TrustedProxies == nil || len(got.TrustedProxies) != 0 {
				t.Fatalf("after clearing trusted_proxies = %#v", got.TrustedProxies)
			}

			before := c.snap(t)
			if code, b := c.call(t, http.MethodPatch, "/settings", `{"trusted_proxies": ["not-an-ip"]}`); code != http.StatusBadRequest || errorCode(t, b) != "invalid_request" || !strings.Contains(string(b), "not-an-ip") {
				t.Errorf("bad trusted_proxies: %d %s", code, b)
			}
			c.wantSame(t, before, "bad trusted_proxies")

			if f.yaml {
				for name, body := range map[string]string{
					"models.catalogue_refresh": `{"models": {"catalogue_refresh": false}}`,
					"usage.keep_days":          `{"usage": {"keep_days": 30}}`,
					"extensions":               `{"extensions": {"pluxy/claude": {"excluded_models": ["claude-3-*"]}}}`,
				} {
					code, b := c.call(t, http.MethodPatch, "/settings", body)
					if code != http.StatusConflict || errorCode(t, b) != "conflict" {
						t.Errorf("yaml %s: %d %s, want 409 conflict", name, code, b)
					}
					c.wantSame(t, before, "yaml "+name)
				}
				return
			}

			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"usage": {"keep_days": 30}, "extensions": {"pluxy/claude": {"model_alias": [{"name": "claude-sonnet-4-5", "alias": "sonnet", "fork": true, "display_name": "Sonnet"}], "excluded_models": ["claude-3-*"]}}}`)
			got = read()
			rule := got.Extensions["pluxy/claude"]
			if got.Usage.KeepDays != 30 || len(rule.ModelAlias) != 1 || rule.ModelAlias[0].Alias != "sonnet" || !rule.ModelAlias[0].Fork || rule.ModelAlias[0].DisplayName != "Sonnet" || len(rule.ExcludedModels) != 1 || rule.ExcludedModels[0] != "claude-3-*" {
				t.Fatalf("after keep_days + extensions = %+v", got)
			}

			env := []string{"PLUXY_URL=" + c.base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
			r := runCLI(t, env, "settings", "set", "models.catalogue_refresh=false")
			if r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "models.catalogue_refresh") || !strings.Contains(r.stdout, "false") {
				t.Fatalf("pluxy settings set models.catalogue_refresh=false: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
			}
			got = read()
			if got.Models.CatalogueRefresh {
				t.Fatalf("models.catalogue_refresh still true after CLI settings set")
			}

			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"extensions": {"pluxy/claude": null}}`)
			got = read()
			if len(got.Extensions) != 0 {
				t.Fatalf("extensions after null = %+v", got.Extensions)
			}
		})
	}
}
