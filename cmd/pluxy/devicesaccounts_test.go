package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDeviceAccountsChoosesWhatADeviceGets(t *testing.T) {
	const devices = `{"linking":{"open":false},"devices":[{"id":"dev1","name":"laptop"}],"requests":[],"accounts":[]}`
	const limited = `{"device":{"id":"dev1","name":"laptop","online":false,"limited_to":["claude-work"]},` +
		`"keys":[{"id":"openai-1","name":"private key","extension":"pluxy/openai-compatible","why":"an API key does not expire"}]}`
	for _, c := range []struct {
		choice, sent, reply string
		says                []string
	}{
		{"claude-work,codex-work", `{"limited_to":["claude-work","codex-work"]}`, limited,
			[]string{"laptop gets only claude-work", "offline now", "openai-1", "an API key does not expire"}},
		{"none", `{"limited_to":[]}`, `{"device":{"id":"dev1","name":"laptop","online":true,"limited_to":[]},"keys":[]}`, []string{"laptop gets no accounts"}},
		{"all", `{"limited_to":null}`, `{"device":{"id":"dev1","name":"laptop","online":true},"keys":[]}`, []string{"laptop gets every account"}},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{"GET /devices": devices, "PATCH /devices/dev1": c.reply})
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
		}
		var out, errOut bytes.Buffer
		if code := runCLI([]string{"device", "accounts", "laptop", c.choice}, &out, &errOut, env); code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", c.choice, code, &out, &errOut)
		}
		all := calls()
		if last := all[len(all)-1]; last.method != "PATCH" || last.body != c.sent {
			t.Errorf("%s sends %s %s, want PATCH %s", c.choice, last.method, last.body, c.sent)
		}
		for _, want := range c.says {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: the output lacks %q:\n%s", c.choice, want, &out)
			}
		}
	}
}
