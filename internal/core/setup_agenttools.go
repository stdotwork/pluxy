package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/agenttools"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const (
	opAgentToolsApply = "agent-tools-apply"
	opAgentToolsClear = "agent-tools-clear"
	agentToolsSet     = "agent-tools"
)

var agentToolClients = []string{"claude-code", "codex", "opencode", "pi", "gemini-cli", "kilo"}

type agentToolsRecord struct {
	Server  string    `json:"server"`
	Command string    `json:"command"`
	Args    []string  `json:"args"`
	Allowed []string  `json:"allowed"`
	Files   []string  `json:"files,omitempty"`
	At      time.Time `json:"at"`
}

type agentToolsOutcome struct {
	Outcome string   `json:"outcome"`
	Changed []string `json:"changed"`
	Targets []string `json:"targets"`
	Absent  []string `json:"absent"`
	Edited  []bool   `json:"edited"`
}

func agentToolsSupported(tool string) bool {
	return slices.Contains(agentToolClients, tool)
}

func agentToolsState(tool string, rec *toolRecord) string {
	switch {
	case !agentToolsSupported(tool):
		return management.AgentToolsUnsupported
	case rec != nil && rec.AgentTools != nil:
		return management.AgentToolsOn
	}
	return management.AgentToolsOff
}

func (c *Core) agentToolsEntry() (*agentToolsRecord, error) {
	program := c.opts.Program
	if program == "" {
		p, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("finding this pluxy's own program: %v", err)
		}
		program = p
	}
	if strings.Contains(program, string(filepath.Separator)+"go-build") {
		return nil, fmt.Errorf("this pluxy runs from Go's build cache (%s), which Go removes, so a coding tool could not start it later: build pluxy to a lasting place and run that one", program)
	}
	config, err := filepath.Abs(c.opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	args := []string{"mcp", "--config", config}
	if _, port, err := net.SplitHostPort(c.Config().Listen); err == nil && port == "0" {
		listen, tlsEnable := c.setupCoreTarget()
		address, err := server.LocalURL(listen, tlsEnable)
		if err != nil {
			return nil, err
		}
		args = append(args, "--url", address)
	}
	return &agentToolsRecord{
		Server:  agenttools.Server,
		Command: program,
		Args:    args,
		Allowed: agenttools.ReadOnly(),
	}, nil
}

func unsupportedAgentTools(name string) error {
	return &editError{http.StatusUnprocessableEntity, "unsupported",
		fmt.Sprintf("pluxy cannot add its agent tools to %s yet; it adds them to %s", name, strings.Join(agentToolClients, ", "))}
}

func addonLacksAgentTools(prog *host.AppTool, name string) error {
	return &editError{http.StatusUnprocessableEntity, "unsupported",
		fmt.Sprintf("the installed %s cannot add pluxy's agent tools to %s: update it (pluxy ext update %s)", prog.ID, name, prog.ID)}
}

func callAgentTools(ctx context.Context, prog *host.AppTool, op string, input map[string]any) (agentToolsOutcome, error) {
	raw, err := prog.Call(ctx, op, input, nil)
	if err != nil {
		return agentToolsOutcome{}, err
	}
	var o agentToolsOutcome
	if err := json.Unmarshal(raw, &o); err != nil {
		return agentToolsOutcome{}, fmt.Errorf("%s gave a reply to %s pluxy cannot read: %v", prog.ID, op, err)
	}
	return o, nil
}

func (c *Core) applyAgentTools(ctx context.Context, prog *host.AppTool, name string) (*agentToolsRecord, []management.ClientConnectionFile, error) {
	if !hasOperation(prog, opAgentToolsApply) {
		return nil, nil, addonLacksAgentTools(prog, name)
	}
	entry, err := c.agentToolsEntry()
	if err != nil {
		return nil, nil, &editError{http.StatusConflict, "conflict", err.Error()}
	}
	out, err := callAgentTools(ctx, prog, opAgentToolsApply, map[string]any{
		"server": entry.Server, "command": entry.Command, "args": entry.Args, "allow": entry.Allowed,
	})
	if err != nil {
		return nil, nil, fileError(err)
	}
	entry.Files, entry.At = out.Targets, time.Now().UTC()
	home := userHomeDir()
	var files []management.ClientConnectionFile
	for _, t := range out.Targets {
		change := management.ClientFileUnchanged
		switch {
		case !slices.Contains(out.Changed, t):
		case slices.Contains(out.Absent, t):
			change = management.ClientFileCreated
		default:
			change = management.ClientFileChanged
		}
		files = append(files, management.ClientConnectionFile{Path: homePath(home, t), Change: change})
	}
	return entry, files, nil
}

func (c *Core) clearAgentTools(ctx context.Context, prog *host.AppTool, name string) ([]management.ClientConnectionFile, error) {
	if !hasOperation(prog, opAgentToolsClear) {
		return nil, addonLacksAgentTools(prog, name)
	}
	out, err := callAgentTools(ctx, prog, opAgentToolsClear, map[string]any{})
	if err != nil {
		if files, statusErr := filesChangedBy(ctx, prog); statusErr == nil && !anyLeft(files.agentTools) {
			return nil, nil
		}
		return nil, fileError(err)
	}
	home := userHomeDir()
	var files []management.ClientConnectionFile
	for i, t := range out.Targets {
		change := management.ClientFileUnchanged
		if slices.Contains(out.Changed, t) {
			_, statErr := os.Lstat(t)
			switch {
			case errors.Is(statErr, fs.ErrNotExist):
				change = management.ClientFileRemoved
			case i < len(out.Edited) && out.Edited[i]:
				change = management.ClientFileMerged
			default:
				change = management.ClientFileRestored
			}
		}
		files = append(files, management.ClientConnectionFile{Path: homePath(home, t), Change: change})
	}
	return files, nil
}

func agentToolsFiles(home string, r *agentToolsRecord) string {
	files := make([]string, len(r.Files))
	for i, f := range r.Files {
		files[i] = homePath(home, f)
	}
	return cmp.Or(strings.Join(files, " and "), "its files")
}

func agentToolsKept(home string, r *agentToolsRecord, why error) string {
	return fmt.Sprintf("%v, so the agent tools of the last connect stay in %s: fix that, then connect again", why, agentToolsFiles(home, r))
}

func agentToolsLeft(id, home string, r *agentToolsRecord, why error) string {
	return fmt.Sprintf("%v, so pluxy's agent tools stay in %s: fix that, then turn them off (pluxy tool agent-tools %s off), or take the MCP server %q out by hand",
		why, agentToolsFiles(home, r), id, r.Server)
}

func mergeFiles(files, more []management.ClientConnectionFile) []management.ClientConnectionFile {
	for _, f := range more {
		i := slices.IndexFunc(files, func(g management.ClientConnectionFile) bool { return g.Path == f.Path })
		switch {
		case i < 0:
			files = append(files, f)
		case files[i].Change == management.ClientFileUnchanged:
			files[i].Change = f.Change
		}
	}
	return files
}

func (c *Core) SetAgentTools(ctx context.Context, tool string, on bool) (management.ClientConnection, error) {
	id, client, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	if !agentToolsSupported(id) {
		return management.ClientConnection{}, unsupportedAgentTools(client.Name)
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()

	rec, err := c.setup.record(id)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if rec == nil && on || rec != nil && rec.AgentToolsOnly {
		return c.setAgentToolsOnly(ctx, id, client.Name, rec, on)
	}
	if rec == nil || rec.Format < toolRecordFormat {
		return management.ClientConnection{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("pluxy did not connect %s, so it does not add its agent tools to it: connect it first (pluxy tool connect %s)", client.Name, id)}
	}
	home := userHomeDir()
	use := connecting
	if !on {
		use = takingAgentToolsOut
	}
	prog, err := c.addonProgram(ctx, id, client.Name, home, false, use)
	if errors.Is(err, errAddonNotInstalled) {
		return management.ClientConnection{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("%s, the add-on that connected %s, is not installed: connect it again (pluxy tool connect %s)", clientPackages[id], client.Name, id)}
	}
	if err != nil {
		return management.ClientConnection{}, err
	}
	var reply management.ClientConnection
	switch {
	case on && rec.AgentTools == nil:
		entry, files, err := c.applyAgentTools(ctx, prog, client.Name)
		if err != nil {
			return management.ClientConnection{}, err
		}
		rec.AgentTools, rec.Format = entry, toolRecordAgentFormat
		reply.Files = files
	case !on && rec.AgentTools != nil:
		files, err := c.clearAgentTools(ctx, prog, client.Name)
		if err != nil {
			return management.ClientConnection{}, err
		}
		rec.AgentTools, rec.Format = nil, toolRecordFormat
		reply.Files = files
	}
	if err := c.setup.saveRecord(id, rec); err != nil {
		return management.ClientConnection{}, err
	}
	if len(reply.Files) > 0 {
		log.Printf("setup: turned pluxy's agent tools %s for %s: %s", onOff(on), client.Name, joinPaths(reply.Files))
	}
	listen, tlsEnable := c.setupCoreTarget()
	reply.Client = c.clientNow(ctx, id, home, coreAddress(listen, tlsEnable))
	c.publishClientChanged(reply.Client)
	return reply, nil
}

func sameAgentToolsEntry(a, b *agentToolsRecord) bool {
	return a.Server == b.Server && a.Command == b.Command && slices.Equal(a.Args, b.Args) && slices.Equal(a.Allowed, b.Allowed)
}

func (c *Core) listenerUnknown() bool {
	if _, port, err := net.SplitHostPort(c.Config().Listen); err != nil || port != "0" {
		return false
	}
	bound, _ := c.listenAddr.Load().(string)
	return bound == ""
}

func (c *Core) followAgentTools(ctx context.Context) {
	if c.listenerUnknown() {
		return
	}
	entry, err := c.agentToolsEntry()
	if err != nil {
		log.Printf("migrate: pluxy's agent tools keep naming the pluxy program they were added with, and stay as they are: %v", err)
		return
	}
	for _, id := range agentToolClients {
		if ctx.Err() != nil {
			return
		}
		c.setup.toolsMu.Lock()
		err := c.followAgentToolsOf(ctx, id, entry)
		c.setup.toolsMu.Unlock()
		if err != nil {
			log.Printf("migrate: pluxy's agent tools in %s keep naming the pluxy program they were added with, and stay as they are: %v", id, err)
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err := c.followT3AgentTools(entry); err != nil {
		log.Printf("migrate: pluxy's agent tools in %s keep naming the pluxy program they were added with, and stay as they are: %v", t3CodeName, err)
	}
}

func (c *Core) followAgentToolsOf(ctx context.Context, id string, want *agentToolsRecord) error {
	rec, err := c.setup.record(id)
	if err != nil || rec == nil || rec.AgentTools == nil || rec.Format < toolRecordFormat {
		return err
	}
	if sameAgentToolsEntry(rec.AgentTools, want) {
		return nil
	}
	_, client, err := canonicalTool(id)
	if err != nil {
		return err
	}
	prog, err := c.clientTool(ctx, id, client.Name, userHomeDir(), false)
	if err != nil {
		return err
	}
	old := rec.AgentTools
	entry, files, err := c.applyAgentTools(ctx, prog, client.Name)
	if err != nil {
		return err
	}
	rec.AgentTools, rec.Format = entry, toolRecordAgentFormat
	if err := c.setup.saveRecord(id, rec); err != nil {
		return err
	}
	log.Printf("migrate: pluxy's agent tools in %s now start %s %s (they started %s %s): %s", client.Name, entry.Command, strings.Join(entry.Args, " "), old.Command, strings.Join(old.Args, " "), joinPaths(files))
	return nil
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (c *Core) handleAgentTools(m *server.Management) {
	m.Handle("POST /setup/clients/{id}/agent-tools", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			On *bool `json:"on"`
		}
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		if req.On == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "on is true or false")
			return
		}
		v, err := c.SetAgentTools(r.Context(), r.PathValue("id"), *req.On)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, v)
	})
}

func (c *Core) putBackAgentTools(ctx context.Context, prog *host.AppTool, id, name string) {
	entry, _, err := c.applyAgentTools(ctx, prog, name)
	if err != nil {
		log.Printf("error: setup: the connect of %s failed, and putting back pluxy's agent tools, which it had taken out, failed too: %v", name, err)
		return
	}
	rec, err := c.setup.record(id)
	if err != nil || rec == nil {
		log.Printf("error: setup: the connect of %s failed; pluxy's agent tools are back in its files, but pluxy has no record to note it in: %v", name, err)
		return
	}
	rec.AgentTools, rec.Format = entry, toolRecordAgentFormat
	if err := c.setup.saveRecord(id, rec); err != nil {
		log.Printf("error: setup: noting that pluxy's agent tools are back in %s: %v", name, err)
	}
}
