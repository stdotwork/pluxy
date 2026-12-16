package e2e

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

var readerBuild struct {
	once sync.Once
	err  error
}

func buildReaderPackage() error {
	program := testenv.Exe("testreader")
	out := filepath.Join(binDir, "testreader")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(out, program), "./testreader")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building ./testreader: %w", err)
	}
	manifest, err := os.ReadFile(filepath.Join("testreader", "pluxy-extension.json"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "pluxy-extension.json"), manifest, 0o644)
}

type readerReport struct {
	Call   string          `json:"call"`
	Result json.RawMessage `json:"result"`
	Error  *llm.Error      `json:"error"`
}

func readerReports(t *testing.T, logs *coreLog, calls ...string) map[string]readerReport {
	t.Helper()
	out := map[string]readerReport{}
	for _, call := range calls {
		all := logs.waitFor(t, `testreader {"call":"`+call+`"`)
		for line := range strings.Lines(all) {
			_, rest, found := strings.Cut(line, "testreader ")
			var r readerReport
			if found && json.Unmarshal([]byte(rest), &r) == nil && r.Call == call {
				out[call] = r
			}
		}
	}
	return out
}

func TestAPackageRefreshesQuotaListsModelsAndSendsANativeRequest(t *testing.T) {
	t.Parallel()
	readerBuild.once.Do(func() { readerBuild.err = buildReaderPackage() })
	if readerBuild.err != nil {
		t.Fatal(readerBuild.err)
	}
	cfg := eventsConfig(t)
	provider := listenerProvider(t)
	provider["accounts"].([]any)[0].(map[string]any)["models"] = []string{"fake-model", "native-echo"}
	cfg["extension"] = provider
	base, _, logs := runCoreArgs(t, cfg, noWatch...)
	env := []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	if res := runCLIInAgreeing(t, binDir, env, "ext", "install", "./testreader"); res.code != 0 || !strings.Contains(res.stdout, "pluxy-test/reader ") {
		t.Fatalf("installing the reader: %s", res)
	}
	got := readerReports(t, logs, "quota.refresh", "quota.refresh nope", "accounts.models")
	status, text := clientPost(t, base, "/v1/chat/completions", `{"model":"native-echo","messages":[{"role":"user","content":"hi"}]}`, nil)
	if status != http.StatusForbidden || !strings.Contains(text, "refuses every client request") {
		t.Fatalf("a client request past the reader's attempt gate: %d %s, want its refusal", status, text)
	}
	maps.Copy(got, readerReports(t, logs, "generate native"))

	refresh := got["quota.refresh"]
	var reading protocol.QuotaReading
	if refresh.Error != nil || json.Unmarshal(refresh.Result, &reading) != nil {
		t.Fatalf("quota.refresh: %+v", refresh)
	}
	if reading.Account != "quota-1" || reading.Provider != "test/local" || reading.FetchedAt.IsZero() || reading.Quota == nil || reading.Quota.Plan != "Test plan" ||
		len(reading.Quota.Limits) != 2 || *reading.Quota.Limits[0].UsedPercent != 42 || *reading.Quota.Limits[1].UsedPercent != 7 {
		t.Errorf("quota.refresh read %s", refresh.Result)
	}
	if nope := got["quota.refresh nope"]; nope.Error == nil || nope.Error.Code != llm.CodeNotFound {
		t.Errorf("quota.refresh of an unknown account: %+v, want not_found", nope)
	}

	models := got["accounts.models"]
	if want := `[{"id":"fake-model","names":["fake-model"]},{"id":"native-echo","names":["native-echo"]}]`; models.Error != nil || string(models.Result) != want {
		t.Errorf("accounts.models: %+v, want %s", models, want)
	}

	generated := got["generate native"]
	var reply protocol.Generated
	if generated.Error != nil || json.Unmarshal(generated.Result, &reply) != nil {
		t.Fatalf("generate, which none of the package's own hooks may see: %+v", generated)
	}
	if reply.Account != "quota-1" || reply.Provider != "test/local" || reply.Model != "native-echo" {
		t.Errorf("generate was served by %+v", reply)
	}
	var seen struct {
		Native *llm.Native `json:"native"`
		Items  []llm.Item  `json:"items"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSuffix(reply.Text, " done")), &seen); err != nil {
		t.Fatalf("the provider's echo %q: %v", reply.Text, err)
	}
	const sent = `{"model":"native-echo","max_tokens":16,"messages":[{"role":"user","content":"warm the cache"}]}`
	if seen.Native == nil || seen.Native.Format != llm.FormatAnthropicMessages || string(seen.Native.Body) != sent {
		t.Errorf("the provider got native %+v, want the package's body byte for byte", seen.Native)
	}
	want := []llm.Item{{Type: llm.ItemMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "warm the cache"}}}}
	if len(seen.Items) != 1 || !reflect.DeepEqual(seen.Items[0].Content, want[0].Content) || seen.Items[0].Role != llm.RoleUser {
		t.Errorf("the provider got items %+v, want the body's one user message", seen.Items)
	}
}
