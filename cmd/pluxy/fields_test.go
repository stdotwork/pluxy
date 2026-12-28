package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func filterReply(t *testing.T, spec, reply string) (string, error) {
	t.Helper()
	filter, err := parseFields(spec)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := &fieldWriter{dst: &out, filter: filter, command: "pluxy thing list --json"}
	w.Write([]byte(reply))
	err = w.settle(nil)
	return out.String(), err
}

func TestFieldsThroughAnEmptyArrayKeepsTheArray(t *testing.T) {
	out, err := filterReply(t, "events.id", `{"enabled":true,"events":[],"total":0}`)
	if err != nil || out != `{"events":[]}`+"\n" {
		t.Errorf("got %q, %v, want the empty array kept", out, err)
	}
	out, err = filterReply(t, "accounts.health.state,total", `{"accounts":[],"total":0}`)
	if err != nil || out != `{"accounts":[],"total":0}`+"\n" {
		t.Errorf("got %q, %v, want the empty array and the total", out, err)
	}
	out, err = filterReply(t, "accounts.tags.name", `{"accounts":[{"id":"a","tags":[]}]}`)
	if err != nil || out != `{"accounts":[{"tags":[]}]}`+"\n" {
		t.Errorf("got %q, %v, want the empty inner array kept", out, err)
	}
}

func TestFieldsChecksChildrenWhileKeepingTheWholeParent(t *testing.T) {
	const reply = `{"accounts":[{"health":{"state":"ok"},"id":"work"}],"other":1}`
	for _, spec := range []string{"accounts,accounts.id", "accounts.id,accounts", "accounts,accounts.health,accounts.health.state"} {
		out, err := filterReply(t, spec, reply)
		if err != nil || out != `{"accounts":[{"health":{"state":"ok"},"id":"work"}]}`+"\n" {
			t.Errorf("--fields %s: got %q, %v", spec, out, err)
		}
	}
}

func TestFieldsKeepsItemsThatLackTheName(t *testing.T) {
	out, err := filterReply(t, "accounts.label", `{"accounts":[{"id":"a"},{"id":"b","label":"two"}]}`)
	if err != nil || out != `{"accounts":[{},{"label":"two"}]}`+"\n" {
		t.Errorf("got %q, %v, want the item without the name kept empty", out, err)
	}
}

func TestFieldsLackingNameStillExitsTwoAndSaysWhatTheReplyHas(t *testing.T) {
	for _, c := range []struct {
		spec, reply, want string
	}{
		{"id", `{"accounts":[{"id":"a"}],"other":1}`, "no id in the reply (did you mean accounts.id?)"},
		{"state", `{"accounts":[{"health":{"state":"ok"}}]}`, "no state in the reply (did you mean accounts.health.state?)"},
		{"nope", `{"accounts":[{"id":"a"}],"other":1}`, "no nope in the reply (the reply has: accounts, other)"},
		{"accounts.nope", `{"accounts":[{"id":"a"},{"label":"x"}]}`, "no accounts.nope in the reply (accounts has: id, label)"},
		{"accounts,accounts.nope", `{"accounts":[{"id":"work"}]}`, "no accounts.nope in the reply (accounts has: id)"},
		{"accounts.id,nope", `{"accounts":[{"id":"a"}]}`, "no nope in the reply (the reply has: accounts)"},
		{"id.x", `{"id":"a"}`, "no id.x in the reply (run pluxy thing list --json to see the names it has)"},
	} {
		out, err := filterReply(t, c.spec, c.reply)
		var usage usageError
		if !errors.As(err, &usage) || out != "" || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--fields %s on %s: got %q, %v, want exit 2 with %q", c.spec, c.reply, out, err, c.want)
		}
	}
}

func TestFieldsErrorNamesTheCommandThatWasRun(t *testing.T) {
	reply := `{"accounts":[{"id":"a"}]}`
	_, errOut, code, _ := runRecording(t, reply, "account", "list", "--json", "--fields", "id")
	if code != exitUsage || !strings.Contains(errOut, "did you mean accounts.id?") {
		t.Errorf("exit %d, stderr %q, want exit 2 suggesting accounts.id", code, errOut)
	}
	_, errOut, code, _ = runRecording(t, `{"accounts":[],"n":1}`, "account", "list", "--json", "--fields", "nope")
	if code != exitUsage || strings.Contains(errOut, "<command>") || !strings.Contains(errOut, "the reply has: accounts, n") {
		t.Errorf("exit %d, stderr %q, want exit 2 listing the top-level names", code, errOut)
	}
	out, errOut, code, _ := runRecording(t, `{"accounts":[],"n":1}`, "account", "list", "--json", "--fields", "accounts.id")
	if code != exitOK || errOut != "" || out != `{"accounts":[]}`+"\n" {
		t.Errorf("empty list: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}
