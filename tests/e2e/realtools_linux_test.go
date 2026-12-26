package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

const (
	realToolsEnv = "PLUXY_REAL_TOOLS"

	plainPrompt   = "Say the plain word."
	plainAnswer   = "marmalade-51"
	toolPrompt    = "Read note.txt and say what it holds."
	noteText      = "quetzal-4417"
	toolAnswer    = "The note holds " + noteText + "."
	secondPrompt  = "Now say the second word."
	secondAnswer  = "tangerine-88"
	anotherAnswer = "ok"
	toolCallID    = "toolu_up"
)

type realTool struct {
	id, name, program string
	model             string
	start             func(t *testing.T, f *scriptedModel) map[string]any
	calls             map[string]string
	files             map[string]string
	addsTo            string
	first, next       []string
}

var realTools = []realTool{
	{
		id: "claude-code", name: "Claude Code", program: "claude", model: "claude-opus-5-5",
		start: startScriptedClaude,
		calls: map[string]string{"Read": `{"file_path":"{project}/note.txt"}`},
		files: map[string]string{
			".claude/settings.json": "{\n  \"$schema\": \"https://json.schemastore.org/claude-code-settings.json\",\n  \"theme\": \"dark\",\n" +
				"  \"env\": {\n    \"DISABLE_AUTOUPDATER\": \"1\",\n    \"ANTHROPIC_API_KEY\": \"sk-ant-made-up\"\n  },\n" +
				"  \"permissions\": {\n    \"allow\": [\"Bash(git status)\"]\n  }\n}\n",
			".claude.json": "{\n  \"hasCompletedOnboarding\": true,\n  \"mcpServers\": {\n    \"own\": {\n      \"type\": \"stdio\",\n      \"command\": \"true\",\n      \"args\": []\n    }\n  }\n}\n",
		},
		addsTo: ".claude.json",
		first:  []string{"-p"}, next: []string{"-p", "--continue"},
	},
	{
		id: "codex", name: "Codex", program: "codex", model: "gpt-6.1-sol",
		start: startScriptedCodex,
		calls: map[string]string{
			"exec":         `text(await tools.exec_command({cmd: "cat note.txt"}))`,
			"exec_command": `{"cmd":"cat note.txt"}`,
		},
		files: map[string]string{
			".codex/config.toml": "# my own settings\nmodel = \"gpt-6-luna\"\ncheck_for_update_on_startup = false\n\n[mcp_servers.own]\ncommand = \"true\"\n\n[projects.\"{project}\"]\ntrust_level = \"trusted\"\n",
			".codex/auth.json":   "{\"OPENAI_API_KEY\": \"sk-made-up\", \"auth_mode\": \"apikey\"}\n",
		},
		first: []string{"exec", "--skip-git-repo-check", "--sandbox", "danger-full-access"},
		next:  []string{"exec", "resume", "--last", "--skip-git-repo-check"},
	},
}

type offeredTool struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type modelTurn struct {
	model, body string
	offered     []offeredTool
}

type scriptedModel struct {
	project string
	calls   map[string]string

	mu    sync.Mutex
	turns []modelTurn
}

func (m *scriptedModel) answer(raw []byte) (text string, call offeredTool, args string) {
	var in struct {
		Model string        `json:"model"`
		Tools []offeredTool `json:"tools"`
	}
	_ = json.Unmarshal(raw, &in)
	turn := modelTurn{model: in.Model, body: string(raw), offered: in.Tools}
	m.mu.Lock()
	m.turns = append(m.turns, turn)
	m.mu.Unlock()
	switch {
	case strings.Count(turn.body, toolCallID) == 1:
		return "a tool call without its result, or a result without its call", call, ""
	case strings.Contains(turn.body, secondPrompt):
		return secondAnswer, call, ""
	case strings.Contains(turn.body, noteText):
		return toolAnswer, call, ""
	case strings.Contains(turn.body, toolPrompt):
		for _, tool := range turn.offered {
			if args, ok := m.calls[tool.Name]; ok {
				return "", tool, strings.ReplaceAll(args, "{project}", m.project)
			}
		}
	case strings.Contains(turn.body, plainPrompt):
		return plainAnswer, call, ""
	}
	return anotherAnswer, call, ""
}

func (m *scriptedModel) asked(prompt string) []modelTurn {
	m.mu.Lock()
	defer m.mu.Unlock()
	var asked []modelTurn
	for _, turn := range m.turns {
		if len(turn.offered) > 0 && strings.Contains(turn.body, prompt) {
			asked = append(asked, turn)
		}
	}
	return asked
}

func startScriptedClaude(t *testing.T, m *scriptedModel) map[string]any {
	srv := claudetest.New(t)
	srv.Messages = func(w http.ResponseWriter, _ *http.Request, req claudetest.Request) {
		text, call, args := m.answer(req.Body)
		if call.Name != "" {
			(&toolUpstream{name: call.Name, args: args}).replyMessages(w, true)
			return
		}
		claudetest.StreamText(w, text)
	}
	access, refresh := srv.Grant()
	return map[string]any{
		"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
		"accounts": []any{map[string]any{
			"id": "real", "models": []string{"claude-haiku-4-5", "claude-opus-5-5"}, "settings": srv.Settings(""),
			"credential": map[string]any{"kind": "oauth", "access_token": access, "refresh_token": refresh},
		}},
	}
}

func startScriptedCodex(t *testing.T, m *scriptedModel) map[string]any {
	srv := codextest.New(t)
	srv.Catalog = []map[string]any{codextest.CatalogEntry("gpt-6-luna", 30), codextest.CatalogEntry("gpt-6.1-sol", 10)}
	srv.Responses = func(w http.ResponseWriter, body map[string]any) {
		raw, _ := json.Marshal(body)
		text, call, args := m.answer(raw)
		item := map[string]any{"id": "msg_real", "type": "message", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}}
		switch call.Type {
		case "custom":
			item = map[string]any{"id": "ctc_real", "type": "custom_tool_call", "status": "completed", "call_id": toolCallID, "name": call.Name, "input": args}
		case "function":
			item = map[string]any{"id": "fc_real", "type": "function_call", "status": "completed", "call_id": toolCallID, "name": call.Name, "arguments": args}
		}
		reply := map[string]any{"id": "resp_real", "object": "response", "status": "completed", "model": body["model"], "output": []any{item},
			"usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7}}
		w.Header().Set("Content-Type", "text/event-stream")
		writeSSE(w, "response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_real", "object": "response", "status": "in_progress", "model": body["model"], "output": []any{}}})
		writeSSE(w, "response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		writeSSE(w, "response.completed", map[string]any{"type": "response.completed", "response": reply})
	}
	return map[string]any{
		"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
		"accounts": []any{map[string]any{
			"id": "real", "settings": map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL},
			"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text"),
				"data": map[string]any{"id_token": codextest.IDToken(), "account_id": codextest.AccountID}},
		}},
	}
}

var versionShown = regexp.MustCompile(`\d+\.\d+\.\d+\S*`)

func TestRealToolsThroughPluxy(t *testing.T) {
	dir := os.Getenv(realToolsEnv)
	if dir == "" {
		t.Skipf("%s names no folder with the coding tools' programs", realToolsEnv)
	}
	for _, tool := range realTools {
		t.Run(tool.id, func(t *testing.T) { checkRealTool(t, dir, tool) })
	}
}

func checkRealTool(t *testing.T, dir string, tool realTool) {
	home, project := testenv.Dir(t), testenv.Dir(t)
	env := slices.DeleteFunc(isolatedSetupEnv(home, dir, os.Getenv("PATH")), func(kv string) bool {
		return strings.HasPrefix(kv, "CODEX_HOME=") || strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=")
	})
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(dir, tool.program), args...)
		cmd.Env, cmd.Dir, cmd.WaitDelay = env, project, 5*time.Second
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		if err != nil {
			err = fmt.Errorf("%s %q: %w; it printed %.2000q and %.2000q", tool.program, args, err, stdout.String(), stderr.String())
		}
		return stdout.String(), err
	}
	shown, err := run("--version")
	version := versionShown.FindString(shown)
	if err != nil || version == "" {
		t.Fatalf("%s does not start, before pluxy is involved: %q %v", tool.name, shown, err)
	}

	original := map[string]string{}
	for name, text := range tool.files {
		original[name] = strings.ReplaceAll(text, "{project}", project)
		path := filepath.Join(home, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(original[name]), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "note.txt"), []byte(noteText+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	model := &scriptedModel{project: project, calls: tool.calls}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, cfgPath, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"extension": tool.start(t, model),
	})
	base, _, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	installClientAddOns(t, base)
	cliEnv := append(slices.Clone(env), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)

	step := func(name string, check func() error) bool {
		return t.Run(name, func(t *testing.T) {
			if err := check(); err != nil {
				headline, _, _ := strings.Cut(err.Error(), "\n")
				fmt.Printf("%s %s failed at the step %q: %s\n", tool.name, version, name, headline)
				t.Error(err)
			}
		})
	}
	ask := func(args []string, prompt, want string, history ...string) error {
		printed, err := run(append(slices.Clone(args), prompt)...)
		if err != nil {
			return err
		}
		asked := model.asked(prompt)
		if len(asked) == 0 {
			return fmt.Errorf("no request with the prompt reached the upstream through pluxy; it printed %q", printed)
		}
		last := asked[len(asked)-1]
		for _, turn := range asked {
			if turn.model != tool.model {
				return fmt.Errorf("the upstream was asked for the model %q, want %q", turn.model, tool.model)
			}
		}
		if !strings.Contains(printed, want) {
			return fmt.Errorf("it printed %q, want %q; it offered the model the tools %v", printed, want, last.offered)
		}
		for _, h := range history {
			if !strings.Contains(last.body, h) {
				return fmt.Errorf("the request has lost %q from earlier in the conversation", h)
			}
		}
		return nil
	}

	var made []string
	if !step("connect", func() error {
		r := runCLI(t, cliEnv, "tool", "connect", tool.id, "--model", tool.model, "--json")
		var conn mgmt.ClientConnection
		if err := json.Unmarshal([]byte(r.stdout), &conn); err != nil || r.code != 0 || conn.Model != tool.model {
			return fmt.Errorf("pluxy tool connect %s: exit %d: %.2000q", tool.id, r.code, r.stderr+r.stdout)
		}
		for _, f := range conn.Files {
			if f.Change == mgmt.ClientFileCreated {
				made = append(made, expandHome(home, f.Path))
			}
		}
		return nil
	}) {
		return
	}
	step("plain answer", func() error { return ask(tool.first, plainPrompt, plainAnswer) })
	step("tool call", func() error { return ask(tool.first, toolPrompt, toolAnswer) })
	step("second turn", func() error { return ask(tool.next, secondPrompt, secondAnswer, toolPrompt, toolAnswer) })
	step("disconnect", func() error {
		if r := runCLI(t, cliEnv, "tool", "disconnect", tool.id); r.code != 0 {
			return fmt.Errorf("pluxy tool disconnect %s: exit %d: %.2000q", tool.id, r.code, r.stderr+r.stdout)
		}
		for _, path := range made {
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%s, which connect made, is still there (%v)", path, err)
			}
		}
		for name, before := range original {
			after := readOr(filepath.Join(home, name))
			if after != before && (name != tool.addsTo || !keepsEveryKey(before, after)) {
				return fmt.Errorf("~/%s is not what it was before connect:\n%s\nwant:\n%s", name, after, before)
			}
		}
		return nil
	})
	if !t.Failed() {
		fmt.Printf("%s %s works with pluxy\n", tool.name, version)
	}
}

func keepsEveryKey(before, after string) bool {
	var was, is map[string]any
	if json.Unmarshal([]byte(before), &was) != nil || json.Unmarshal([]byte(after), &is) != nil {
		return false
	}
	for key, value := range was {
		if !reflect.DeepEqual(is[key], value) {
			return false
		}
	}
	return true
}
