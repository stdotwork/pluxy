package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDeviceRenameSendsTheNewName(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{
		"GET /devices":        `{"linking":{"open":false},"devices":[{"id":"dev1","name":"laptop"}],"requests":[],"accounts":[]}`,
		"PATCH /devices/dev1": `{"device":{"id":"dev1","name":"studio"}}`,
	})
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	if code := runCLI([]string{"device", "rename", "laptop", "studio"}, &out, &errOut, env); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, &out, &errOut)
	}
	all := calls()
	if last := all[len(all)-1]; last.method != "PATCH" || last.body != `{"name":"studio"}` {
		t.Errorf("rename sends %s %s", last.method, last.body)
	}
	if !strings.Contains(out.String(), "laptop is now named studio") {
		t.Errorf("the output is %q", &out)
	}
}
