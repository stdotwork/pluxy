package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestOversizeEventIsAnErrorNotACrash(t *testing.T) {
	t.Parallel()
	g := newGate(t)
	base, logs := runCoreLogged(t, lifecycleConfig(testPackage(t, "0.1.0"), g, nil))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ask := func(model string) (int, string) {
		t.Helper()
		resp, err := streamRequest(ctx, base, "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	status, body := ask("oversize")
	if status == http.StatusOK || strings.Contains(body, "extension_crashed") || !strings.Contains(body, "67108864-byte frame limit") {
		t.Errorf("oversize: %d %q, want an error naming the frame limit, not extension_crashed", status, body)
	}
	if status, body := ask("m"); status != http.StatusOK || !strings.Contains(body, "pid=") {
		t.Errorf("the request after the oversize one: %d %q, want the extension still answering", status, body)
	}
	if logs.contains("extension_crashed") {
		t.Error("core logged extension_crashed for an oversize event")
	}
}

func TestFrameSizedTextReachesTheClientWhole(t *testing.T) {
	t.Parallel()
	g := newGate(t)
	base := runCore(t, lifecycleConfig(testPackage(t, "0.1.0"), g, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"bigtext","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	var text strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 2*protocol.MaxFrame)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			t.Fatalf("chunk %.200q: %v", data, err)
		}
		if len(chunk.Error) > 0 {
			t.Fatalf("the stream ended with an error: %s", chunk.Error)
		}
		for _, c := range chunk.Choices {
			text.WriteString(c.Delta.Content)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), strings.Repeat("a", protocol.MaxFrame)) || !strings.HasSuffix(text.String(), " done") {
		t.Errorf("the reply's text is %d bytes, want the %d-byte text the extension sent, whole, and its end", text.Len(), protocol.MaxFrame)
	}
}
