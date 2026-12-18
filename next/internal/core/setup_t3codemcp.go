package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/agenttools"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/toolenv"
	"github.com/stdotwork/pluxy/next/management"
)

const t3AgentToolsDir = "agent-tools"

var t3MCPName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

type t3AgentToolsRecord struct {
	Tool    string    `json:"tool"`
	Command string    `json:"command"`
	Args    []string  `json:"args"`
	At      time.Time `json:"at"`
}

type t3MCPEntry struct {
	Enabled   *bool    `json:"enabled"`
	Disabled  bool     `json:"disabled"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	Transport *struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	} `json:"transport"`
}

type t3MCPStdio struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []any    `json:"env"`
}

type t3MCPServer struct {
	Enabled   bool       `json:"enabled"`
	Transport t3MCPStdio `json:"transport"`
}

func decodeT3MCP(raw json.RawMessage) *t3MCPEntry {
	var e t3MCPEntry
	if json.Unmarshal(raw, &e) != nil {
		return nil
	}
	return &e
}

func (e *t3MCPEntry) enabled() bool {
	if e.Enabled != nil {
		return *e.Enabled
	}
	return !e.Disabled
}

func (e *t3MCPEntry) launch() (string, []string) {
	if e.Transport != nil {
		if e.Transport.Type != "stdio" {
			return "", nil
		}
		return e.Transport.Command, e.Transport.Args
	}
	return e.Command, e.Args
}

func (e *t3MCPEntry) runs(command string, args []string) bool {
	if e == nil || command == "" {
		return false
	}
	c, a := e.launch()
	return c == command && slices.Equal(a, args)
}

func newT3MCPEntry(command string, args []string, enabled bool) (json.RawMessage, error) {
	switch {
	case !t3MCPName.MatchString(agenttools.Server) || len(agenttools.Server) > 48:
		return nil, fmt.Errorf("%q is not a name %s takes for an MCP server", agenttools.Server, t3CodeName)
	case command == "" || strings.TrimSpace(command) != command:
		return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("the pluxy program %q is not a command %s can start", command, t3CodeName)}
	}
	if args == nil {
		args = []string{}
	}
	return json.Marshal(t3MCPServer{Enabled: enabled, Transport: t3MCPStdio{Type: "stdio", Command: command, Args: args, Env: []any{}}})
}

func (c *Core) t3AgentToolsDir() private.Dir {
	return private.Dir{Path: filepath.Join(filepath.Dir(c.setup.statePath), t3AgentToolsDir)}
}

func (c *Core) t3AgentToolsRecord() (*t3AgentToolsRecord, error) {
	b, err := private.ReadFile(filepath.Join(c.t3AgentToolsDir().Path, t3CodeTool+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec t3AgentToolsRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, fmt.Errorf("reading what pluxy kept of adding its agent tools to %s: %v", t3CodeName, err)
	}
	if rec.Tool != t3CodeTool {
		return nil, fmt.Errorf("what pluxy kept of adding its agent tools to %s names another tool, %q", t3CodeName, rec.Tool)
	}
	return &rec, nil
}

func (c *Core) saveT3AgentToolsRecord(rec *t3AgentToolsRecord) error {
	d := c.t3AgentToolsDir()
	root, err := d.OpenRoot(rec != nil)
	if errors.Is(err, fs.ErrNotExist) && rec == nil {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	name := t3CodeTool + ".json"
	if rec == nil {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return private.SyncDir(root)
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return private.Write(root, d.Path, ".tmp-", name, append(b, '\n'), private.WriteOptions{})
}

func (c *Core) t3AgentToolsState(env toolenv.Env) (state, problem string) {
	if !t3CodeInstalled(env) {
		return management.AgentToolsOff, ""
	}
	raw, ok, err := readT3CodeEntry(t3CodeSettingsPath(env), t3MCPSection)
	if err != nil {
		return management.AgentToolsOff, err.Error()
	}
	if !ok {
		return management.AgentToolsOff, ""
	}
	entry := decodeT3MCP(raw)
	rec, err := c.t3AgentToolsRecord()
	if err != nil {
		return management.AgentToolsOff, err.Error()
	}
	if entry != nil && entry.enabled() && c.t3MCPIsPluxys(entry, rec, nil) {
		return management.AgentToolsOn, ""
	}
	return management.AgentToolsOff, ""
}

func (c *Core) t3MCPIsPluxys(entry *t3MCPEntry, rec *t3AgentToolsRecord, want *agentToolsRecord) bool {
	if entry == nil {
		return false
	}
	if rec != nil && entry.runs(rec.Command, rec.Args) {
		return true
	}
	if want == nil {
		w, err := c.agentToolsEntry()
		if err != nil {
			return false
		}
		want = w
	}
	return entry.runs(want.Command, want.Args)
}

func (c *Core) putT3AgentTools(path string, want *agentToolsRecord, rec *t3AgentToolsRecord, addIfMissing bool) (string, error) {
	return editT3CodeEntry(path, t3MCPSection, func(old json.RawMessage, had bool) (json.RawMessage, bool, error) {
		enabled := true
		if had {
			before := decodeT3MCP(old)
			if !c.t3MCPIsPluxys(before, rec, want) {
				return nil, false, &editError{http.StatusConflict, "conflict", fmt.Sprintf(
					"%s already has an MCP server named %q that pluxy did not add, so pluxy leaves it as it is: remove or rename it in %s's settings, then add pluxy's agent tools again", t3CodeName, agenttools.Server, t3CodeName)}
			}
			if !addIfMissing {
				enabled = before.enabled()
			}
			if before.runs(want.Command, want.Args) && (before.enabled() == enabled) {
				return nil, false, nil
			}
		} else if !addIfMissing {
			return nil, false, nil
		}
		entry, err := newT3MCPEntry(want.Command, want.Args, enabled)
		return entry, err == nil, err
	})
}

func (c *Core) addT3AgentTools() (string, error) {
	env := c.toolEnv()
	path := t3CodeSettingsPath(env)
	if !t3CodeInstalled(env) {
		return "", &editError{http.StatusUnprocessableEntity, "refused",
			fmt.Sprintf("%s is not installed on the computer pluxy runs on (%s does not exist)", t3CodeName, filepath.Dir(path))}
	}
	want, err := c.agentToolsEntry()
	if err != nil {
		return "", &editError{http.StatusConflict, "conflict", err.Error()}
	}
	rec, err := c.t3AgentToolsRecord()
	if err != nil {
		return "", fileError(err)
	}
	change, err := c.putT3AgentTools(path, want, rec, true)
	if err != nil {
		return "", fileError(err)
	}
	if err := c.saveT3AgentToolsRecord(&t3AgentToolsRecord{Tool: t3CodeTool, Command: want.Command, Args: want.Args, At: time.Now().UTC()}); err != nil {
		return "", err
	}
	log.Printf("setup: pluxy's agent tools are %s's MCP server %s: %s %s", t3CodeName, agenttools.Server, homePath(userHomeDir(), path), change)
	return change, nil
}

func (c *Core) removeT3AgentTools() (change string, foreign bool, err error) {
	env := c.toolEnv()
	rec, err := c.t3AgentToolsRecord()
	if err != nil {
		return "", false, fileError(err)
	}
	change = management.ClientFileUnchanged
	if t3CodeInstalled(env) {
		want, _ := c.agentToolsEntry()
		change, err = editT3CodeEntry(t3CodeSettingsPath(env), t3MCPSection, func(old json.RawMessage, had bool) (json.RawMessage, bool, error) {
			if !had {
				return nil, false, nil
			}
			if !c.t3MCPIsPluxys(decodeT3MCP(old), rec, want) {
				foreign = true
				return nil, false, nil
			}
			return nil, true, nil
		})
		if err != nil {
			return "", false, fileError(err)
		}
	}
	if foreign {
		return change, true, nil
	}
	if err := c.saveT3AgentToolsRecord(nil); err != nil {
		return "", false, err
	}
	return change, false, nil
}

func (c *Core) SetT3CodeAgentTools(on bool) (management.QuotaSourceConnection, error) {
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	var change string
	if on {
		var err error
		if change, err = c.addT3AgentTools(); err != nil {
			return management.QuotaSourceConnection{}, err
		}
	} else {
		var foreign bool
		var err error
		if change, foreign, err = c.removeT3AgentTools(); err != nil {
			return management.QuotaSourceConnection{}, err
		}
		if foreign {
			return management.QuotaSourceConnection{}, &editError{http.StatusConflict, "conflict", fmt.Sprintf(
				"the MCP server named %q in %s's settings was not added by pluxy, so pluxy leaves it as it is", agenttools.Server, t3CodeName)}
		}
	}
	return management.QuotaSourceConnection{Tool: c.t3CodeState(), Change: change}, nil
}

func (c *Core) followT3AgentTools(want *agentToolsRecord) error {
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	rec, err := c.t3AgentToolsRecord()
	if err != nil || rec == nil || (rec.Command == want.Command && slices.Equal(rec.Args, want.Args)) {
		return err
	}
	env := c.toolEnv()
	if !t3CodeInstalled(env) {
		return nil
	}
	path := t3CodeSettingsPath(env)
	change, err := c.putT3AgentTools(path, want, rec, false)
	if err != nil {
		return err
	}
	if err := c.saveT3AgentToolsRecord(&t3AgentToolsRecord{Tool: t3CodeTool, Command: want.Command, Args: want.Args, At: time.Now().UTC()}); err != nil {
		return err
	}
	log.Printf("migrate: pluxy's agent tools in %s now start %s %s (they started %s %s): %s %s", t3CodeName, want.Command, strings.Join(want.Args, " "), rec.Command, strings.Join(rec.Args, " "), homePath(userHomeDir(), path), change)
	return nil
}
