package e2e

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOversizeEventIsAnErrorNotACrash(t *testing.T) {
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
