package openairesponses

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func agentResponsesBody(turns int) []byte {
	code := strings.Repeat("func handle(w http.ResponseWriter, r *http.Request) {\n\tif err := run(r.Context()); err != nil {\n\t\thttp.Error(w, err.Error(), 500)\n\t}\n}\n", 20)
	input := []any{map[string]any{"role": "user", "content": "Find the error in the server."}}
	for i := range turns {
		id := fmt.Sprintf("call_%04d", i)
		args, err := json.Marshal(map[string]string{"path": fmt.Sprintf("server/%d.go", i)})
		if err != nil {
			panic(err)
		}
		input = append(input,
			map[string]any{"type": "function_call", "call_id": id, "name": "read", "arguments": string(args)},
			map[string]any{"type": "function_call_output", "call_id": id, "output": code},
		)
	}
	input = append(input, map[string]any{"role": "user", "content": "Check revision 10000000000"})
	body, err := json.Marshal(map[string]any{
		"model": "fake-model", "stream": true, "input": input,
		"tools": []any{map[string]any{"type": "function", "name": "read", "parameters": map[string]any{
			"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}},
		}}},
	})
	if err != nil {
		panic(err)
	}
	return body
}

func BenchmarkParseRequest(b *testing.B) {
	for _, turns := range []int{0, 32, 256} {
		body := agentResponsesBody(turns)
		offset := bytes.Index(body, []byte("10000000000"))
		b.Run(fmt.Sprintf("%d_calls", turns), func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			revision := uint64(10000000000)
			for b.Loop() {
				revision++
				digits := strconv.AppendUint(body[:offset], revision, 10)[offset:]
				req, err := ParseRequest(body)
				if err != nil {
					b.Fatal(err)
				}
				if len(req.Items) != 2*turns+2 || !strings.HasSuffix(req.Items[len(req.Items)-1].Content[0].Text, string(digits)) {
					b.Fatal("missing history or wrong revision")
				}
			}
		})
	}
}
