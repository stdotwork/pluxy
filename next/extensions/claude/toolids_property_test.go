package main

import (
	"encoding/base64"
	"encoding/json"
	"math/rand/v2"
	"testing"
)

func TestRepairToolIDsProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x5eed1234, 0x9876cafe))
	const (
		portableAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
		wildAlphabet     = "abcdefghijklmnopqrstuvwxyz0123456789_-.:/@#$%^&*()+= []{}\\|;,'\"<>?!"
	)

	randString := func(alphabet string, minLen, maxLen int) string {
		n := minLen + rng.IntN(maxLen-minLen+1)
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		return string(b)
	}

	extractIDs := func(t *testing.T, raw json.RawMessage) [][]string {
		t.Helper()
		var msgs []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &msgs); err != nil {
			t.Fatalf("unmarshal messages: %v", err)
		}
		out := make([][]string, len(msgs))
		for i, msg := range msgs {
			var blocks []map[string]json.RawMessage
			if json.Unmarshal(msg["content"], &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				var typ string
				_ = json.Unmarshal(b["type"], &typ)
				field := map[string]string{"tool_use": "id", "tool_result": "tool_use_id"}[typ]
				if field == "" {
					continue
				}
				var id string
				if json.Unmarshal(b[field], &id) != nil {
					continue
				}
				out[i] = append(out[i], id)
			}
		}
		return out
	}

	for iter := range 300 {
		poolSize := 1 + rng.IntN(8)
		pool := make([]string, 0, poolSize+2)
		for range poolSize {
			switch rng.IntN(5) {
			case 0:
				pool = append(pool, randString(portableAlphabet, 1, 20))
			case 1:
				pool = append(pool, randString(wildAlphabet, 1, 24))
			case 2:
				pool = append(pool, randString(portableAlphabet, 65, 100))
			case 3:
				pool = append(pool, randString(wildAlphabet, 40, 90))
			case 4:
				bad := randString(wildAlphabet, 2, 12) + ":" + randString(wildAlphabet, 1, 6)
				colliding := toolIDPrefix + base64.RawURLEncoding.EncodeToString([]byte(bad))
				if len(colliding) <= maxToolID {
					pool = append(pool, colliding)
				}
				pool = append(pool, bad)
			}
		}

		msgCount := 1 + rng.IntN(5)
		msgs := make([]map[string]any, 0, msgCount)
		allAlreadyPortable := true
		for m := range msgCount {
			if rng.IntN(6) == 0 {
				msgs = append(msgs, map[string]any{"role": "user", "content": "plain text"})
				continue
			}
			blockCount := 1 + rng.IntN(6)
			blocks := make([]map[string]any, 0, blockCount)
			for range blockCount {
				switch rng.IntN(4) {
				case 0:
					blocks = append(blocks, map[string]any{"type": "text", "text": "hello"})
				case 1:
					id := pool[rng.IntN(len(pool))]
					if id != "" && !portableID(id) {
						allAlreadyPortable = false
					}
					blocks = append(blocks, map[string]any{"type": "tool_use", "id": id, "name": "fn", "input": map[string]any{}})
				case 2:
					id := pool[rng.IntN(len(pool))]
					if id != "" && !portableID(id) {
						allAlreadyPortable = false
					}
					blocks = append(blocks, map[string]any{"type": "tool_result", "tool_use_id": id, "content": "ok"})
				case 3:
					blocks = append(blocks, map[string]any{"type": "tool_use", "id": "", "name": "fn", "input": map[string]any{}})
				}
			}
			role := "assistant"
			if m%2 == 1 {
				role = "user"
			}
			msgs = append(msgs, map[string]any{"role": role, "content": blocks})
		}

		raw, err := json.Marshal(msgs)
		if err != nil {
			t.Fatal(err)
		}

		out, changed := repairToolIDs(raw)
		if changed == allAlreadyPortable {
			t.Fatalf("iter %d: changed=%v, allAlreadyPortable=%v, raw=%s", iter, changed, allAlreadyPortable, raw)
		}
		if !changed && string(out) != string(raw) {
			t.Fatalf("iter %d: changed=false but bytes differed", iter)
		}

		inIDs := extractIDs(t, raw)
		outIDs := extractIDs(t, out)
		if len(inIDs) != len(outIDs) {
			t.Fatalf("iter %d: message count %d != %d", iter, len(outIDs), len(inIDs))
		}

		forward := map[string]string{}
		reverse := map[string]string{}
		for i := range inIDs {
			if len(inIDs[i]) != len(outIDs[i]) {
				t.Fatalf("iter %d msg %d: id count %d != %d", iter, i, len(outIDs[i]), len(inIDs[i]))
			}
			for j := range inIDs[i] {
				orig, got := inIDs[i][j], outIDs[i][j]
				if orig == "" {
					if got != "" {
						t.Fatalf("iter %d: empty id changed to %q", iter, got)
					}
					continue
				}
				if !portableID(got) {
					t.Fatalf("iter %d: repaired id %q (from %q) is not portable", iter, got, orig)
				}
				if portableID(orig) && got != orig {
					t.Fatalf("iter %d: portable id %q changed to %q", iter, orig, got)
				}
				if prev, ok := forward[orig]; ok && prev != got {
					t.Fatalf("iter %d: orig %q mapped to both %q and %q", iter, orig, prev, got)
				}
				forward[orig] = got
				if prevOrig, ok := reverse[got]; ok && prevOrig != orig {
					t.Fatalf("iter %d: collision %q from both %q and %q", iter, got, prevOrig, orig)
				}
				reverse[got] = orig
			}
		}

		out2, changed2 := repairToolIDs(out)
		if changed2 || string(out2) != string(out) {
			t.Fatalf("iter %d: repairToolIDs is not idempotent: changed2=%v", iter, changed2)
		}

		det, detChanged := repairToolIDs(raw)
		if detChanged != changed || string(det) != string(out) {
			t.Fatalf("iter %d: repairToolIDs is not deterministic", iter)
		}
	}
}
