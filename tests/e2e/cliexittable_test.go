package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func documentedExitCodes(t *testing.T) []int {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "cli.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(doc), "\n## Exit codes\n")
	if !ok {
		t.Fatal("docs/reference/cli.md has no Exit codes section")
	}
	table, _, _ = strings.Cut(strings.TrimLeft(table, "\n"), "\n\n")
	var codes []int
	for _, m := range regexp.MustCompile(`(?m)^\| (\d+) \|`).FindAllStringSubmatch(table, -1) {
		n, _ := strconv.Atoi(m[1])
		codes = append(codes, n)
	}
	if len(codes) == 0 {
		t.Fatal("found no rows in docs/reference/cli.md's exit code table")
	}
	return codes
}

func TestCLIExitTableOfTheDocs(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/account", "0.1.0")
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{}},
	})
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	waitMethods(t, env, "test/account")
	existing := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(existing, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	type exitCase struct {
		name string
		run  func(t *testing.T) cliResult
	}
	cli := func(args ...string) func(t *testing.T) cliResult {
		return func(t *testing.T) cliResult { return runCLI(t, env, args...) }
	}
	cases := map[int][]exitCase{
		0: {{"status", cli("status")}},
		1: {{"logs while file logging is off", cli("logs")}},
		2: {
			{"a stray word", cli("status", "foo")},
			{"an unknown command", cli("no-such-command")},
			{"an empty --key", cli("status", "--key", "")},
			{"a negative --limit", cli("logs", "--limit", "-5")},
		},
		3: {{"no core at the address", cli("status", "--url", "http://127.0.0.1:0")}},
		4: {{"a wrong key", cli("status", "--key", "wrong-key")}},
		5: {{"an account core does not have", cli("account", "remove", "nope")}},
		6: {
			{"pluxy init on an existing file", cli("init", "-config", existing)},
			{"removing the last client key", func(t *testing.T) cliResult {
				var keys struct {
					Keys []struct{ ID string } `json:"keys"`
				}
				r := runCLI(t, env, "key", "list", "--json")
				if json.Unmarshal([]byte(r.stdout), &keys) != nil || len(keys.Keys) != 1 {
					t.Fatalf("key list --json: %s", r)
				}
				return runCLI(t, env, "key", "remove", keys.Keys[0].ID)
			}},
		},
		7:   {{"a sign-in left waiting", cli("account", "add", "test/account", "--id", "waits", "--method", "browser", "--no-wait")}},
		130: {{"Ctrl-C on pluxy events", func(t *testing.T) cliResult { return interrupted(t, env, "events") }}},
	}

	documented := documentedExitCodes(t)
	for code := range cases {
		if !slices.Contains(documented, code) {
			t.Errorf("exit %d has a case here but no row in docs/reference/cli.md's exit code table", code)
		}
	}
	for _, code := range documented {
		if len(cases[code]) == 0 {
			t.Errorf("docs/reference/cli.md's exit code table lists %d, and nothing here runs a command that exits with it", code)
		}
		for _, c := range cases[code] {
			t.Run(strconv.Itoa(code)+" "+c.name, func(t *testing.T) {
				r := c.run(t)
				if r.code != code {
					t.Errorf("exit %d, want %d: %s", r.code, code, r)
				}
				if code != 0 && code != 130 && r.stderr == "" {
					t.Errorf("exit %d said nothing on standard error", code)
				}
			})
		}
	}

	for _, args := range [][]string{{"status", "foo"}, {"status", "--url", "http://127.0.0.1:0"}, {"status", "--key", "wrong-key"}, {"account", "remove", "nope"}, {"init", "-config", existing}} {
		r := runCLI(t, env, append(args, "--json")...)
		var body struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if r.stdout != "" || json.Unmarshal([]byte(r.stderr), &body) != nil || body.Error == nil || body.Error.Code == "" || body.Error.Message == "" {
			t.Errorf("%q --json: %s; want only the error object on standard error", args, r)
		}
	}
}

func interrupted(t *testing.T, env []string, args ...string) cliResult {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGINT to send to a process")
	}
	cmd := exec.Command(filepath.Join(binDir, "pluxy"), args...)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
	cmd.Dir = t.TempDir()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	errPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
	read := make(chan struct{})
	var stderr strings.Builder
	go func() {
		defer close(read)
		lines := bufio.NewScanner(errPipe)
		for lines.Scan() {
			stderr.WriteString(lines.Text() + "\n")
			select {
			case ready <- lines.Text():
			default:
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("pluxy %s printed nothing on standard error in 30 seconds", strings.Join(args, " "))
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	<-read
	_ = cmd.Wait()
	return cliResult{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}
