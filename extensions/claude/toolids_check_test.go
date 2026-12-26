package main

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
)

func randomToolMessages(r *rand.Rand) []byte {
	ids := []string{`"toolu_01A"`, `"call_9-x"`, `"call:1"`, `""`, `"\u0061"`, `1`, `null`, `"é"`, `"` + strings.Repeat("a", 65) + `"`, `"a\"b"`}
	blocks := []string{
		`{"type":"tool_use","id":%s,"name":"t","input":{"id":"in:side"}}`, `{"type":"tool_result","tool_use_id":%s,"content":"ok"}`,
		`{"type":"text","text":"x","id":%s}`, `{"type":"tool_use","name":"t"}`, `{"Type":"tool_use","id":%s}`,
		`{"type":"tool_use","id":"a","id":%s}`, `{"type":"tool_\u0075se","id":%s}`, `"str"`, `null`, `{"type":1,"id":%s}`,
	}
	var msgs []string
	for range r.IntN(5) {
		var content string
		switch r.IntN(6) {
		case 0:
			content = `"hi"`
		case 1:
			content = `null`
		default:
			var bs []string
			for range r.IntN(4) {
				bs = append(bs, strings.ReplaceAll(blocks[r.IntN(len(blocks))], "%s", ids[r.IntN(len(ids))]))
			}
			content = "[" + strings.Join(bs, ",") + "]"
		}
		msgs = append(msgs, pickOne(r, []string{`{"role":"user","content":`, `{"role":"assistant","content":`, `{"Content":`})+content+"}")
	}
	if r.IntN(20) == 0 {
		msgs = append(msgs, `"not a message"`)
	}
	return []byte("[" + strings.Join(msgs, ",") + "]")
}

func pickOne(r *rand.Rand, list []string) string { return list[r.IntN(len(list))] }

func TestToolIDCheckNeverHidesARepair(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	portable := 0
	for range 40000 {
		portable += checkToolIDs(t, randomToolMessages(r))
	}
	if portable < 2000 {
		t.Fatalf("only %d message lists passed the check, too few to test it", portable)
	}
}

func FuzzToolIDCheckNeverHidesARepair(f *testing.F) {
	r := rand.New(rand.NewPCG(13, 14))
	for range 50 {
		f.Add(randomToolMessages(r))
	}
	f.Fuzz(func(t *testing.T, messages []byte) { checkToolIDs(t, messages) })
}

func checkToolIDs(t *testing.T, messages []byte) int {
	t.Helper()
	if !json.Valid(messages) || !toolIDsPortable(messages) {
		return 0
	}
	if out, changed := reassignToolIDs(messages); changed || !bytes.Equal(out, messages) {
		t.Fatalf("the check found every tool ID portable in %s, but repairing changed it to %s", messages, out)
	}
	return 1
}
