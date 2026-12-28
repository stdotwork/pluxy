package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/management"
)

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return errors.New("pick ID cannot be empty")
	}
	*s = append(*s, v)
	return nil
}

type digestFlag []string

func (d *digestFlag) String() string { return strings.Join(*d, ",") }
func (d *digestFlag) Set(v string) error {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return errors.New("digest cannot be empty")
	}
	*d = append(*d, v)
	return nil
}

type optionalBool struct{ set, on bool }

func (b *optionalBool) String() string {
	if b == nil || !b.set {
		return ""
	}
	return strconv.FormatBool(b.on)
}

func (b *optionalBool) Set(v string) error {
	on, err := strconv.ParseBool(v)
	if err != nil {
		return errors.New("give true or false")
	}
	b.set, b.on = true, on
	return nil
}

func (b *optionalBool) IsBoolFlag() bool { return true }

type optionalInt struct {
	set bool
	n   int
}

func (i *optionalInt) String() string {
	if i == nil || !i.set {
		return ""
	}
	return strconv.Itoa(i.n)
}

func (i *optionalInt) Set(v string) error {
	n, err := strconv.Atoi(v)
	if err != nil {
		return errors.New("parse error")
	}
	i.set, i.n = true, n
	return nil
}

func (b optionalBool) value() *bool {
	if !b.set {
		return nil
	}
	return &b.on
}

var isInteractive = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return false
	}
	return isTerminalFile(f)
}

func setupCommands() []command {
	return []command{
		{
			words:      "setup",
			routes:     []string{"GET /setup", "GET /accounts", "GET /login-methods", "GET /status", "GET /link", "GET /devices", "GET /link/homes", "POST /link", "DELETE /link/requests/{match}", "POST /setup/apply", "POST /setup/import", "POST /setup/switch", "POST /setup/clients/{id}/connect", "POST /setup/skip", "POST /setup/done"},
			summary:    "set pluxy up on this computer: start it when it is not running, then sign in here or link to another computer to use its accounts. Setup finds coding tools and a CLIProxyAPI setup and asks before installing providers or connecting tools. With --yes it takes the usual answers and says what is left",
			startsCore: true,
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.BoolVar(&o.yes, "yes", false, "ask nothing and take each step's usual answer: start pluxy when it is not running, install the suggested picks, connect the coding tools found once an account works, and finish setup when nothing is left. A sign-in needs you, so it stops there (exit 7) and names the pluxy account add command for each kind of account, which opens a sign-in page or reads an API key; run it, then pluxy setup --yes again")
				fs.StringVar(&o.start, "start", "", "how to start pluxy when it is not running on this computer: service (a background service that starts at boot with systemd on Linux, or when you sign in on Windows), process (a background process that runs until the computer restarts) or no (start nothing); default: service where systemd runs and on Windows, else process")
				fs.StringVar(&o.cpa, "cpa", "", "with --yes, what to do with a CLIProxyAPI setup found on this computer: switch (bring it across, stop it and answer at its address), copy (bring its accounts, keys and settings across only) or skip (stop suggesting it); default: leave it")
				fs.Var(&o.picks, "pick", "with --yes, install this pick instead of the suggested ones: an `ID` from the picks pluxy setup lists, such as pluxy/claude, or pluxy/openai-compatible for any service you reach with a base URL and an API key (may be repeated)")
				fs.Var(&o.tools, "tool", "with --yes, connect only this coding tool, an `ID` from pluxy setup's list such as claude-code, or none to connect none (may be repeated; default: every one found)")
				fs.Var(&o.updateCheck, "update-check", "check for updates once a day and turn off any extension withdrawn for safety (--update-check=false turns it off)")
				consentFlags(fs, o, "install picks that are unverified without asking on a terminal (a pick is unverified when no key core trusts vouches for it, such as one from a build whose bundled packages do not match the digest it was built with)")
				if f := fs.Lookup("json"); f != nil {
					f.Usage = "with --yes, print one JSON report at the end: how pluxy was started, each step's state, and the next commands to run; without --yes, print core's setup reply unchanged"
				}
			},
			run: runSetup,
		},
		{
			words:   "setup skip",
			args:    []string{"step"},
			routes:  []string{"POST /setup/skip"},
			summary: "record that a first-run setup step is skipped, so pluxy setup and the panel do not ask about it again (" + strings.Join(management.SetupSteps, ", ") + ")",
			run:     runSetupSkip,
		},
		{
			words:   "setup scan",
			routes:  []string{"POST /setup/scan"},
			summary: "look for coding tools, sign-ins and existing setups again",
			run: func(x *invocation) error {
				var s management.Setup
				return x.call(http.MethodPost, "/setup/scan", nil, nil, &s, func() {
					x.printf("scan started (scanning: %v); run pluxy setup to see the result\n", s.Scanning)
				})
			},
		},
		{
			words:   "setup apply",
			routes:  []string{"POST /setup/apply", "GET /setup", "GET /accounts", "GET /login-methods"},
			summary: "install and enable setup picks",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.Var(&o.picks, "pick", "the `package` ID to install and enable (may be repeated)")
				fs.BoolVar(&o.yes, "yes", false, "apply suggested picks without asking when --pick is not given")
				consentFlags(fs, o, "install picks that are unverified without asking on a terminal (a pick is unverified when no key core trusts vouches for it, such as one from a build whose bundled packages do not match the digest it was built with)")
				fs.Var(&o.updateCheck, "update-check", "check for updates once a day and turn off any extension withdrawn for safety (--update-check=false turns it off); with no --pick, only this is set")
			},
			run: runSetupApply,
		},
		{
			words:   "setup use-sign-in",
			args:    []string{"from"},
			routes:  []string{"POST /setup/sign-ins/{from}/use"},
			summary: "move a sign-in found on core's computer into pluxy and point its tool at pluxy, so only pluxy renews it and the tool keeps its earlier conversations (codex)",
			flags:   onlyHereFlag,
			run: func(x *invocation) error {
				var r management.SignInMoved
				return x.call(http.MethodPost, "/setup/sign-ins/"+url.PathEscape(x.args[0])+"/use", nil, management.UseSignInRequest{OnlyHere: x.opts.onlyHere}, &r, func() {
					x.printf("account %s now holds the sign-in\n", x.cell(r.Account))
					if r.Connected != nil {
						x.printf("%s now goes through pluxy\n", x.cell(r.Connected.Client.Name))
					}
					if r.Problem != "" {
						x.printf("problem: %s\n", x.cell(r.Problem))
					}
					if r.Note != "" {
						x.printf("%s\n", x.cell(r.Note))
					}
				})
			},
		},
		{
			words:   "setup done",
			routes:  []string{"POST /setup/done"},
			summary: "end first-run setup",
			run: func(x *invocation) error {
				var r management.SetupDoneReply
				return x.call(http.MethodPost, "/setup/done", nil, nil, &r, func() {
					x.printf("first-run setup complete\n")
				})
			},
		},
		{
			words:   "import cpa",
			args:    []string{"config.yaml"},
			routes:  []string{"POST /setup/import"},
			summary: "bring a CLIProxyAPI setup (its config.yaml and auth folder) across and print what came, what changed and what did not",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.authDir, "auth-dir", "", "the auth folder (default: the config's oauth.auth-dir)")
				fs.BoolVar(&o.dryRun, "dry-run", false, "report what the import would do, and write nothing")
			},
			run: runImportCPA,
		},
		{
			words:    "tool list",
			aliases:  []string{"client list"},
			routes:   []string{"POST /setup/scan", "GET /setup", "GET /setup/clients/{id}/paste"},
			summary:  "the coding tools pluxy knows: whether each is on this computer, whether it is connected, the model it starts with and its config file",
			readOnly: true,
			run:      runClientList,
		},
		{
			words:   "tool show",
			aliases: []string{"client show"},
			args:    []string{"tool"},
			routes:  []string{"GET /setup/clients/{id}/paste"},
			summary: "print what to paste into a coding tool's config to point it at core",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.keyID, "key-id", "", "client key ID from pluxy key list to reference")
				fs.StringVar(&o.model, "model", "", "model the tool starts with, one from pluxy model list (default: the best match)")
			},
			run: runClientShow,
		},
		{
			words:    "tool connect",
			aliases:  []string{"client connect", "connect"},
			args:     []string{"tool"},
			optional: true,
			routes:   []string{"POST /setup/clients/{id}/connect"},
			summary:  "point a coding tool on core's machine at core: core writes its settings with a key made for it, and keeps the file as it was (pass --all to update every tool that still points at an older address)",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.model, "model", "", "model the tool starts with, one from pluxy model list (default: the best match)")
				fs.StringVar(&o.label, "label", "", "a name for the client key made for the tool (default: the tool's name)")
				fs.BoolVar(&o.all, "all", false, "update every tool that is not set up for the address core answers at now")
				fs.Var(&o.agentTools, "agent-tools", "also add pluxy mcp as the tool's MCP server, with its read-only tools allowed without asking (default: on for a new connection, else as it was; --agent-tools=false leaves them out)")
			},
			run: func(x *invocation) error { return runClientConnect(x, "connect") },
		},
		{
			words:   "tool update",
			aliases: []string{"client update"},
			args:    []string{"tool"},
			routes:  []string{"GET /setup/clients/{id}/update", "POST /setup/clients/{id}/update", "POST /setup/clients/{id}/update/keep", "POST /setup/clients/{id}/update/undo"},
			summary: "show what bringing a connected tool's settings up to date with this pluxy would change, and change it with --yes; pluxy does this by itself unless you changed those settings",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.BoolVar(&o.yes, "yes", false, "make the changes shown")
				fs.BoolVar(&o.keep, "keep", false, "keep the settings as they are and stop offering this update")
				fs.BoolVar(&o.undo, "undo", false, "put the settings back as they were before the last update, keeping edits made since")
			},
			run: runClientUpdate,
		},
		{
			words:   "tool agent-tools",
			aliases: []string{"client agent-tools"},
			args:    []string{"tool", "on|off"},
			routes:  []string{"POST /setup/clients/{id}/agent-tools"},
			summary: "add pluxy mcp to a tool pluxy connected as its MCP server, with its read-only tools allowed without asking (on), or take it out again (off); the rest of the connection stays",
			run:     runClientAgentTools,
		},
		{
			words:   "tool disconnect",
			aliases: []string{"client disconnect", "disconnect"},
			args:    []string{"tool"},
			routes:  []string{"POST /setup/clients/{id}/disconnect"},
			summary: "put back a coding tool's settings as they were before pluxy tool connect",
			run:     func(x *invocation) error { return runClientConnect(x, "disconnect") },
		},
		{
			words:    "tool test",
			aliases:  []string{"client test"},
			args:     []string{"tool"},
			routes:   []string{"POST /setup/clients/{id}/test"},
			summary:  "check a coding tool's saved connection and send one small request through pluxy",
			readOnly: true,
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.model, "model", "", "test this model inside pluxy without checking the saved address (uses the saved key unless you give --key-id)")
				fs.StringVar(&o.keyID, "key-id", "", "test a client key from pluxy key list inside pluxy without checking the saved address")
			},
			run: runClientTest,
		},
	}
}

type clientListRow struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Found            bool   `json:"found"`
	Connected        bool   `json:"connected"`
	ConnectedByPluxy bool   `json:"connected_by_pluxy"`
	State            string `json:"state"`
	Update           string `json:"update,omitempty"`
	Model            string `json:"model,omitempty"`
	AgentTools       string `json:"agent_tools"`
	Config           string `json:"config"`
}

func runClientList(x *invocation) error {
	var s management.Setup
	if _, err := x.client.Call(x.ctx, http.MethodPost, "/setup/scan", nil, nil, &s); err != nil {
		return err
	}
	for i := 0; s.Scanning && i < walkScanTries; i++ {
		select {
		case <-x.ctx.Done():
			return x.ctx.Err()
		case <-time.After(walkScanEvery):
		}
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/setup", nil, nil, &s); err != nil {
			return err
		}
	}
	if s.Scanning {
		x.eprintf("pluxy is still looking for coding tools; this list is from its last look.\n")
	}
	rows := make([]clientListRow, 0, len(s.Found.Clients))
	for _, c := range s.Found.Clients {
		row := clientListRow{ID: c.ID, Name: cmpOr(c.Name, c.ID), Found: c.Installed, Connected: c.State == management.ClientStateConfigured,
			ConnectedByPluxy: c.ConnectedByPluxy, State: c.State, AgentTools: cmpOr(c.AgentTools, management.AgentToolsUnsupported), Config: c.Config}
		if c.Update != nil {
			row.Update = c.Update.State
		}
		if c.ConnectedByPluxy {
			var p management.ClientPaste
			if _, err := x.client.Call(x.ctx, http.MethodGet, "/setup/clients/"+url.PathEscape(c.ID)+"/paste", nil, nil, &p); err != nil {
				return err
			}
			row.Model = p.Model
		} else if row.Connected {
			row.Model = c.Model
		}
		rows = append(rows, row)
	}
	if x.json {
		b, err := json.Marshal(map[string]any{"clients": rows})
		if err != nil {
			return err
		}
		x.printf("%s\n", b)
		return nil
	}
	if x.draw(func(width int) []line { return toolLines(rows, width) }) {
		return nil
	}
	table := [][]string{{"TOOL", "NAME", "FOUND", "CONNECTED", "MODEL", "AGENT TOOLS", "CONFIG"}}
	for _, r := range rows {
		table = append(table, []string{r.ID, x.cell(r.Name), yesNo(r.Found), connectedWord(r), dash(x.cell(r.Model)), agentToolsWord(r.AgentTools), x.cell(r.Config)})
	}
	x.table(table)
	return nil
}

func agentToolsWord(state string) string {
	if state == management.AgentToolsUnsupported {
		return "-"
	}
	return state
}

func connectedWord(r clientListRow) string {
	switch {
	case r.Update == management.ClientUpdateOffered:
		return "yes, update waiting"
	case r.Connected && r.ConnectedByPluxy:
		return "yes"
	case r.Connected:
		return "yes, set up by hand"
	case r.State == management.ClientStateNeedsUpdate:
		return "partly or elsewhere"
	case r.State == management.ClientStateRefused:
		return "can't change"
	case r.State == management.ClientStateUnchecked:
		return "not checked"
	}
	return "no"
}

func runClientTest(x *invocation) error {
	tool := x.args[0]
	var body any
	if x.opts.model != "" || x.opts.keyID != "" {
		body = management.ClientTestRequest{KeyID: x.opts.keyID, Model: x.opts.model}
	}
	var r management.ClientTestReply
	err := x.call(http.MethodPost, "/setup/clients/"+url.PathEscape(tool)+"/test", nil, body, &r, func() {
		res := r.Result
		if !res.OK {
			return
		}
		name := x.cell(cmpOr(core.ClientToolName(res.Tool), res.Tool))
		model := x.cell(cmpOr(res.ServedModel, res.Model))
		secs := float64(res.LatencyMS) / 1000
		if res.AccountName != "" {
			x.printf("%s: %s answered in %.1f s through %s.\n", name, model, secs, x.cell(res.AccountName))
		} else {
			x.printf("%s: %s answered in %.1f s.\n", name, model, secs)
		}
		if res.Reply != "" {
			if stdoutIsTerminal(x.stdout) {
				_ = writeEscapedText(x.stdout, []byte(res.Reply))
				x.printf("\n")
			} else {
				x.printf("%s\n", res.Reply)
			}
		}
		x.printf("This test ran inside pluxy. Send a message from %s to check that it can reach pluxy.\n", name)
	})
	if err == nil && !r.Result.OK {
		res := r.Result
		name := cmpOr(core.ClientToolName(res.Tool), res.Tool)
		if name == "" {
			name = tool
		}
		msg := fmt.Sprintf("%s: the test request failed (%d)", name, res.Status)
		if res.Error != "" {
			msg += ": " + res.Error
		}
		return errors.New(msg)
	}
	return err
}

type staleTool struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	AgentToolsProblem string `json:"agent_tools_problem,omitempty"`
}

type staleFailure struct {
	staleTool
	Error string `json:"error"`
}

type connectAllResult struct {
	Updated []staleTool    `json:"updated"`
	Manual  []staleTool    `json:"manual,omitempty"`
	Failed  []staleFailure `json:"failed,omitempty"`
}

func runClientConnectAll(x *invocation) error {
	if x.opts.model != "" || x.opts.label != "" || x.opts.agentTools.set {
		return usageError{"name one tool instead of --all to use --model, --label or --agent-tools"}
	}
	var current struct {
		StaleClients []management.StaleClient `json:"stale_clients"`
	}
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/settings", nil, nil, &current); err != nil {
		return err
	}
	res := connectAllResult{Updated: []staleTool{}}
	for _, cl := range current.StaleClients {
		tool := staleTool{ID: cl.ID, Name: cmpOr(cl.Name, cl.ID)}
		if !cl.CanConnect {
			res.Manual = append(res.Manual, tool)
			continue
		}
		path := "/setup/clients/" + url.PathEscape(cl.ID) + "/connect"
		if cl.QuotaSource {
			path = "/setup/quota-source/" + url.PathEscape(cl.ID) + "/connect"
		}
		var reply struct {
			AgentToolsProblem string `json:"agent_tools_problem"`
		}
		if _, err := x.client.Call(x.ctx, http.MethodPost, path, nil, nil, &reply); err != nil {
			res.Failed = append(res.Failed, staleFailure{tool, err.Error()})
			continue
		}
		tool.AgentToolsProblem = reply.AgentToolsProblem
		res.Updated = append(res.Updated, tool)
	}
	if x.json {
		b, _ := json.Marshal(res)
		x.printf("%s\n", b)
		if len(res.Failed) > 0 {
			return errors.New("some tools could not be updated")
		}
		return nil
	}
	if len(res.Updated) == 0 && len(res.Manual) == 0 && len(res.Failed) == 0 {
		x.printf("No tools need an address update.\n")
		return nil
	}
	for _, u := range res.Updated {
		x.printf("Updated %s.\n", x.cell(u.Name))
		if u.AgentToolsProblem != "" {
			x.eprintf("%s is updated, but pluxy could not add its agent tools: %s\n", x.errCell(u.Name), x.errCell(u.AgentToolsProblem))
		}
		if u.ID == "codex" {
			x.printf("%s\n", codexServerNote)
		}
	}
	for _, m := range res.Manual {
		x.eprintf("%s needs a manual update: run pluxy tool show %s\n", x.errCell(m.Name), x.errCell(m.ID))
	}
	for _, f := range res.Failed {
		x.eprintf("Could not update %s: %s\n", x.errCell(f.Name), x.errCell(f.Error))
	}
	if len(res.Failed) > 0 {
		return fmt.Errorf("could not update %d tool(s)", len(res.Failed))
	}
	return nil
}

const codexServerNote = "Codex 0.157 and later keep a server running in the background, which uses the old sign-in until you run codex app-server daemon restart (this can interrupt Codex work in progress)."

func includesCodex(tools ...management.SetupClient) bool {
	return slices.ContainsFunc(tools, func(c management.SetupClient) bool { return c.ID == "codex" })
}

func runClientConnect(x *invocation, verb string) error {
	if verb == "connect" {
		if x.opts.all && len(x.args) > 0 {
			return usageError{"give a tool name or --all, not both"}
		}
		if x.opts.all {
			return runClientConnectAll(x)
		}
		if len(x.args) == 0 && x.prompts() && x.screen().drawn() {
			id, err := x.choose("tool", false)
			if err != nil {
				return err
			}
			x.args = []string{id}
		}
		if len(x.args) == 0 {
			return usageError{"give a tool name, or --all to update tools pointing at an older address"}
		}
	}
	tool := x.args[0]
	var body any
	if verb == "connect" && (x.opts.model != "" || x.opts.label != "" || x.opts.agentTools.set) {
		fields := map[string]any{}
		if x.opts.model != "" {
			fields["model"] = x.opts.model
		}
		if x.opts.label != "" {
			fields["label"] = x.opts.label
		}
		if x.opts.agentTools.set {
			fields["agent_tools"] = x.opts.agentTools.on
		}
		body = fields
	}
	var r management.ClientConnection
	return x.call(http.MethodPost, "/setup/clients/"+url.PathEscape(tool)+"/"+verb, nil, body, &r, func() {
		name := x.cell(cmpOr(r.Client.Name, r.Client.ID))
		for _, f := range r.Files {
			x.printf("%s: %s\n", x.cell(f.Path), x.cell(f.Change))
		}
		if verb == "connect" {
			x.printf("Connected %s. Start it again if it is open, so it reads the new settings.\n", name)
			if includesCodex(r.Client) {
				x.printf("%s\n", codexServerNote)
			}
			for _, c := range r.Replaced {
				x.printf("%s's %s model was %s, which pluxy does not serve, so it is now %s.\n", name, x.cell(c.What), x.cell(c.From), x.cell(c.To))
			}
			if r.Model != "" {
				x.printf("%s starts with %s.\n", name, x.cell(r.Model))
			}
			printAgentTools(x, r)
			x.printf("pluxy keeps the file as it was: pluxy tool disconnect %s puts it back.\n", x.cell(r.Client.ID))
			if r.Model == "" {
				x.eprintf("pluxy serves no chat model yet, so %s's model was left as it was. Connect again after adding an account that serves one, or pass --model <name>.\n", x.errCell(cmpOr(r.Client.Name, r.Client.ID)))
			}
			return
		}
		if r.Client.State == management.ClientStateConfigured && !r.Client.ConnectedByPluxy && r.AgentToolsProblem == "" {
			x.printf("pluxy's agent tools are out of %s, but pluxy did not connect it itself, so its settings still point at pluxy: undo them where they were made, such as the tool's page in pluxy's desktop app.\n", name)
			return
		}
		x.printf("Disconnected %s.\n", name)
		if len(r.Files) == 0 {
			x.printf("The files pluxy changed are gone, so there was nothing to put back.\n")
		}
		if includesCodex(r.Client) {
			x.printf("%s\n", codexServerNote)
		}
		if r.KeyRemoved {
			x.printf("The client key pluxy made for it is removed.\n")
		}
		if r.AgentToolsProblem != "" {
			x.eprintf("pluxy could not take its agent tools out of %s: %s\n", x.errCell(cmpOr(r.Client.Name, r.Client.ID)), x.errCell(r.AgentToolsProblem))
		}
	})
}

func printAgentTools(x *invocation, r management.ClientConnection) {
	name := x.cell(cmpOr(r.Client.Name, r.Client.ID))
	switch {
	case r.AgentToolsProblem != "":
		x.eprintf("%s is connected, but pluxy could not add its agent tools: %s\n", x.errCell(cmpOr(r.Client.Name, r.Client.ID)), x.errCell(r.AgentToolsProblem))
	case r.Client.AgentTools == management.AgentToolsOn:
		x.printf("%s can use pluxy's agent tools (pluxy mcp), and their read-only tools run without asking.\n", name)
	}
}

func runClientAgentTools(x *invocation) error {
	tool, word := x.args[0], x.args[1]
	if word != "on" && word != "off" {
		return usageError{fmt.Sprintf("agent tools are on or off, not %q", word)}
	}
	on := word == "on"
	var r management.ClientConnection
	return x.call(http.MethodPost, "/setup/clients/"+url.PathEscape(tool)+"/agent-tools", nil, map[string]bool{"on": on}, &r, func() {
		for _, f := range r.Files {
			x.printf("%s: %s\n", x.cell(f.Path), x.cell(f.Change))
		}
		name := x.cell(cmpOr(r.Client.Name, r.Client.ID))
		if on {
			printAgentTools(x, r)
			x.printf("Start %s again if it is open, so it finds pluxy's tools.\n", name)
			return
		}
		x.printf("pluxy's agent tools are out of %s; the rest of its connection stays.\n", name)
	})
}

func runSetupSkip(x *invocation) error {
	step := x.args[0]
	if !slices.Contains(management.SetupSteps, step) {
		return usageError{fmt.Sprintf("unknown setup step %q (steps: %s)", step, strings.Join(management.SetupSteps, ", "))}
	}
	var s management.Setup
	return x.call(http.MethodPost, "/setup/skip", nil, management.SetupSkipRequest{Step: step}, &s, func() {
		x.printf("skipped %s; pluxy setup does not ask about it again\n", step)
	})
}

func runSetup(x *invocation) error {
	x.settingUp = true
	if err := validStart(x.opts.start); err != nil {
		return err
	}
	if err := validCPA(x.opts.cpa); err != nil {
		return err
	}
	if !x.opts.yes && (x.opts.cpa != "" || len(x.opts.picks) > 0 || len(x.opts.tools) > 0 || x.opts.updateCheck.set) {
		return usageError{"--cpa, --pick, --tool and --update-check choose what pluxy setup --yes does: add --yes"}
	}
	if !x.opts.yes && x.walksSetup() {
		return walkSetup(x)
	}
	if x.opts.yes {
		return runSetupYes(x)
	}
	if x.notRunning != nil {
		return notRunningHint(x.notRunning)
	}
	var s management.Setup
	if err := x.call(http.MethodGet, "/setup", nil, nil, &s, func() {
		printSetup(x, s)
	}); err != nil {
		return err
	}
	if x.json {
		return nil
	}
	todo := suggestedUninstalled(s.Picks)
	if !x.tty || len(todo) == 0 ||
		!confirm(x.stdin, x.stderr, fmt.Sprintf("Apply suggested picks (%s)? [y/N]: ", x.errCell(strings.Join(todo, ", ")))) {
		x.nextStep(s)
		return askUpdateCheck(x, s)
	}
	if err := applySetupPicks(x, todo); err != nil {
		return err
	}
	return askUpdateCheck(x, s)
}

func askUpdateCheck(x *invocation, s management.Setup) error {
	if !x.prompts() || s.UpdateCheck || s.UpdateCheckAsked {
		return nil
	}
	return setUpdateCheck(x, confirm(x.stdin, x.stderr, updateCheckQuestion))
}

func setUpdateCheck(x *invocation, on bool) error {
	var r management.SetupApplyReply
	return x.call(http.MethodPost, "/setup/apply", nil, management.SetupApplyRequest{Picks: []string{}, UpdateCheck: &on}, &r, func() {
		printUpdateCheck(x, r.UpdateCheck)
	})
}

func printUpdateCheck(x *invocation, on *bool) {
	switch {
	case on == nil:
	case *on:
		x.printf("pluxy checks for updates once a day, and turns off any extension withdrawn for safety.\n")
	default:
		x.printf("pluxy does not check for updates on its own; pluxy ext update --check checks now.\n")
	}
}

func runSetupApply(x *invocation) error {
	if len(x.opts.picks) == 0 && x.opts.updateCheck.set {
		return setUpdateCheck(x, x.opts.updateCheck.on)
	}
	if picks := []string(x.opts.picks); len(picks) > 0 {
		return applySetupPicks(x, picks)
	}
	if !x.opts.yes && !x.tty {
		return usageError{"pass --yes or --pick <id> when standard input is not a terminal"}
	}
	s, err := x.client.Setup(x.ctx)
	if err != nil {
		return err
	}
	todo := suggestedUninstalled(s.Picks)
	if len(todo) > 0 && !x.opts.yes &&
		!confirm(x.stdin, x.stderr, fmt.Sprintf("Apply suggested picks (%s)? [y/N]: ", x.errCell(strings.Join(todo, ", ")))) {
		if !x.json {
			x.nextStep(s)
		}
		return nil
	}
	return applySuggested(x, s)
}

func applySuggested(x *invocation, s management.Setup) error {
	todo := suggestedUninstalled(s.Picks)
	if len(todo) == 0 {
		if x.json {
			return usageError{"no suggested picks to apply: name one with pluxy setup apply --pick <id>"}
		}
		x.printf("no suggested picks to apply\n")
		x.nextStep(s)
		return nil
	}
	return applySetupPicks(x, todo)
}

func applySetupPicks(x *invocation, picks []string) error {
	if err := postSetupPicks(x, picks); err != nil {
		return err
	}
	if !x.json {
		if s, err := x.client.Setup(x.ctx); err == nil {
			x.nextStep(s)
		}
	}
	return nil
}

func postSetupPicks(x *invocation, picks []string) error {
	var r management.SetupApplyReply
	body, err := x.client.Call(x.ctx, http.MethodPost, "/setup/apply", nil, management.SetupApplyRequest{Picks: picks, UpdateCheck: x.opts.updateCheck.value()}, &r)
	if err != nil {
		return err
	}
	refused := map[string]consentError{}
	var agreed []string
	var consents []management.SetupConsent
	for _, res := range r.Results {
		if res.Status != management.SetupApplyUnverified || res.Gate == nil {
			continue
		}
		err := x.agree(*res.Gate, false)
		if err == nil {
			agreed = append(agreed, res.ID)
			consents = append(consents, management.SetupConsent{ID: res.ID, Version: res.Gate.Version, ExpectSHA256: res.Gate.SHA256})
			continue
		}
		var ce consentError
		errors.As(err, &ce)
		refused[res.ID] = ce
	}
	if len(consents) > 0 {
		var second management.SetupApplyReply
		secondBody, err := x.client.Call(x.ctx, http.MethodPost, "/setup/apply", nil, management.SetupApplyRequest{Picks: agreed, Consents: consents}, &second)
		if err != nil {
			return err
		}
		for _, res := range second.Results {
			if i := slices.IndexFunc(r.Results, func(first management.SetupApplyResult) bool { return first.ID == res.ID }); i >= 0 {
				r.Results[i] = res
			}
		}
		if body, err = mergeSetupReplies(body, secondBody); err != nil {
			return err
		}
	}
	if x.json {
		if err := x.writeBody(body); err != nil {
			return err
		}
	} else {
		rows := [][]string{{"PICK", "STATUS", "DETAIL"}}
		for _, res := range r.Results {
			detail := "-"
			if ce, ok := refused[res.ID]; ok && res.Status == management.SetupApplyUnverified {
				detail = ce.Error()
			} else if res.Gate != nil {
				detail = gateName(*res.Gate) + " is unverified: run again with --sha256 " + res.Gate.SHA256 + " to install it"
			} else if res.Error != "" {
				detail = res.Error
			} else if res.Package != nil {
				detail = res.Package.Version + " (" + res.Package.State + ")"
			}
			rows = append(rows, []string{res.ID, res.Status, detail})
		}
		x.table(rows)
		printUpdateCheck(x, r.UpdateCheck)
	}
	failed := 0
	for _, res := range r.Results {
		if res.Status == management.SetupApplyError || res.Status == management.SetupApplyUnverified {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d picks were not installed", failed, len(r.Results))
	}
	return nil
}

func mergeSetupReplies(first, second []byte) ([]byte, error) {
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(first, &merged); err != nil {
		return nil, err
	}
	var firstResults []json.RawMessage
	if err := json.Unmarshal(merged["results"], &firstResults); err != nil {
		return nil, err
	}
	var again struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(second, &again); err != nil {
		return nil, err
	}
	idOf := func(raw json.RawMessage) string {
		var r struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(raw, &r)
		return r.ID
	}
	for _, res := range again.Results {
		if i := slices.IndexFunc(firstResults, func(f json.RawMessage) bool { return idOf(f) == idOf(res) }); i >= 0 {
			firstResults[i] = res
		}
	}
	var err error
	if merged["results"], err = json.Marshal(firstResults); err != nil {
		return nil, err
	}
	return json.Marshal(merged)
}

func (x *invocation) nextStep(s management.Setup) {
	if !s.FirstRun {
		return
	}
	also := ""
	line := func() string {
		for _, im := range s.Found.Imports {
			if im.Kind == "cliproxyapi" && im.Switched == nil && im.LastImport == nil {
				return fmt.Sprintf("pluxy switch cpa %s brings that CLIProxyAPI setup across and takes its place on %s, so the tools set up for it keep working (add --dry-run to see the plan first).", quoteArg(im.Config), im.Address)
			}
		}
		if todo := suggestedUninstalled(s.Picks); len(todo) > 0 {
			return fmt.Sprintf("pluxy setup apply --yes installs what core suggests (%s).", strings.Join(todo, ", "))
		}
		if s.Scanning {
			return "core is still looking at this machine: run pluxy setup again in a moment."
		}
		accounts, err := x.client.Accounts(x.ctx)
		if err != nil {
			return ""
		}
		if len(accounts) > 0 {
			if p, ok := lonePool(s.Pools); ok {
				also = fmt.Sprintf("pluxy account add %s adds a second %s: pluxy then shares the work between them and moves on when one runs out.", p.Provider, poolWhat(p))
			}
			for _, c := range s.Found.Clients {
				if c.Installed && c.State != "configured" && slices.Contains(core.ClientSnippetTools, c.ID) {
					return fmt.Sprintf("pluxy tool show %s prints what to paste into %s's config; then pluxy setup done ends first-run setup.", c.ID, cmpOr(c.Name, c.ID))
				}
			}
			return "pluxy setup done ends first-run setup."
		}
		methods, err := x.loginMethods()
		if err != nil {
			return ""
		}
		var providers []string
		for _, e := range methods.Extensions {
			if len(e.Methods) > 0 {
				providers = append(providers, e.Extension)
			}
		}
		switch len(providers) {
		case 0:
			for _, p := range s.Picks {
				if p.Kind == "provider" && !p.Installed {
					return "install a provider with pluxy setup apply --pick <id>, an ID from the picks pluxy setup lists."
				}
			}
			return "no provider is running, so no account can be added yet: pluxy ext list shows what is installed, and pluxy ext available what can be installed."
		case 1:
			return fmt.Sprintf("add an account with pluxy account add %s (pluxy account methods lists the ways to sign in).", providers[0])
		}
		return "add an account with pluxy account add <provider> (pluxy account methods lists the providers and their ways to sign in)."
	}()
	for _, l := range []struct{ head, text string }{{"Next", line}, {"Also", also}} {
		if l.text == "" {
			continue
		}
		if stderrIsTerminal(x.stderr) {
			_ = writeEscaped(x.stderr, []byte(l.head+": "+l.text+"\n"))
		} else {
			x.eprintf("%s: %s\n", l.head, l.text)
		}
	}
}

func lonePool(pools []management.SetupPool) (management.SetupPool, bool) {
	i := slices.IndexFunc(pools, func(p management.SetupPool) bool { return p.Kind != "" && len(p.Accounts) == 1 })
	if i < 0 {
		return management.SetupPool{}, false
	}
	return pools[i], true
}

func poolWhat(p management.SetupPool) string {
	_, name, ok := strings.Cut(p.Provider, "/")
	if !ok {
		name = p.Provider
	}
	switch p.Kind {
	case "oauth":
		return name + " sign-in"
	case "api_key":
		return name + " API key"
	}
	return name + " account"
}

func suggestedUninstalled(picks []management.SetupPick) []string {
	var todo []string
	for _, p := range picks {
		if p.Suggested && !p.Installed {
			todo = append(todo, p.ID)
		}
	}
	return todo
}

func confirm(in io.Reader, out io.Writer, prompt string) bool {
	if in == nil {
		return false
	}
	fmt.Fprint(out, prompt)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

func printSetup(x *invocation, s management.Setup) {
	status := "not scanned"
	if s.Scanning {
		status = "scanning"
	} else if s.ScannedAt != nil {
		status = "scanned " + s.ScannedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	x.printf("first_run: %v  scan: %s  core: %s (network: %v)\n",
		s.FirstRun, status, dash(x.cell(s.Found.Core.Listen)), s.Found.Core.ReachableFromNetwork)
	if len(s.Found.Clients) > 0 {
		x.printf("\nClients:\n")
		rows := [][]string{{"CLIENT", "INSTALLED", "VERSION", "STATE", "CONFIG"}}
		for _, c := range s.Found.Clients {
			state := c.State
			if !c.Installed && state == "not-configured" {
				state = "-"
			}
			rows = append(rows, []string{c.ID, yesNo(c.Installed), dash(c.Version), state, c.Config})
		}
		x.table(rows)
	}
	if len(s.Found.SignIns) > 0 {
		x.printf("\nSign-ins:\n")
		rows := [][]string{{"PROVIDER", "FROM", "LABEL"}}
		for _, si := range s.Found.SignIns {
			rows = append(rows, []string{si.Provider, si.From, si.Label})
		}
		x.table(rows)
	}
	if len(s.Found.Imports) > 0 {
		x.printf("\nImports:\n")
		rows := [][]string{{"KIND", "CONFIG", "AUTH DIR", "ACCOUNTS", "ADDRESS", "RUNNING", "BROUGHT ACROSS", "SWITCHED"}}
		for _, im := range s.Found.Imports {
			brought, switched, running := "no", "no", "no"
			if im.LastImport != nil {
				brought = im.LastImport.At.UTC().Format("2006-01-02T15:04:05Z")
			}
			if im.Switched != nil {
				switched = im.Switched.At.UTC().Format("2006-01-02T15:04:05Z")
			}
			if r := im.Running; r != nil {
				running = fmt.Sprintf("PID %d", r.PID)
				if r.Unit != "" {
					running += " (" + r.Unit + ")"
				} else if r.App != "" {
					running += " (" + r.App + ")"
				}
			}
			rows = append(rows, []string{im.Kind, im.Config, im.AuthDir, fmt.Sprintf("%d", im.Accounts), dash(im.Address), running, brought, switched})
		}
		x.table(rows)
	}
	if len(s.Picks) > 0 {
		x.printf("\nPicks:\n")
		rows := [][]string{{"ID", "KIND", "TITLE", "INSTALLED", "SUGGESTED", "BECAUSE"}}
		for _, p := range s.Picks {
			suggested := yesNo(p.Suggested)
			if p.Declined {
				suggested = "no (passed over)"
			}
			rows = append(rows, []string{p.ID, p.Kind, p.Title, yesNo(p.Installed), suggested, dash(p.Because)})
		}
		x.table(rows)
	}
	if len(s.Pools) > 0 {
		x.printf("\nPools:\n")
		rows := [][]string{{"PROVIDER", "KIND", "ACCOUNTS"}}
		for _, p := range s.Pools {
			rows = append(rows, []string{p.Provider, dash(p.Kind), strconv.Itoa(len(p.Accounts))})
		}
		x.table(rows)
	}
}

func runClientShow(x *invocation) error {
	if _, ok := core.ClientSnippetFor(x.args[0], "", "", ""); !ok {
		return notFoundError{fmt.Sprintf("unknown coding tool %q (supported: %s)", x.args[0], strings.Join(core.ClientSnippetTools, ", "))}
	}
	q := url.Values{}
	if x.opts.keyID != "" {
		q.Set("key_id", x.opts.keyID)
	}
	if x.opts.model != "" {
		q.Set("model", x.opts.model)
	}
	var p management.ClientPaste
	return x.call(http.MethodGet, "/setup/clients/"+url.PathEscape(x.args[0])+"/paste", q, nil, &p, func() {
		x.printf("Client: %s\nAddress: %s\n", x.cell(p.Name), x.cell(p.BaseURL))
		terminal := stdoutIsTerminal(x.stdout)
		for _, f := range p.Files {
			x.printf("\n%s:\n", x.cell(f.Path))
			if terminal {
				_ = writeEscaped(x.stdout, []byte(f.Content))
			} else {
				x.printf("%s", f.Content)
			}
			x.printf("\n")
		}
		if p.Note != "" {
			x.printf("\n")
			if terminal {
				_ = writeEscaped(x.stdout, []byte(p.Note))
			} else {
				x.printf("%s", p.Note)
			}
			x.printf("\n")
		}
		switch {
		case p.Key == "<client-key>":
			x.eprintf("Replace <client-key> with a client key: core's config file holds them, and \"pluxy key add\" makes another.\n")
		case strings.HasPrefix(p.Key, "<client-key:"):
			x.eprintf("Replace %s with that key's full value from core's config file: pluxy never prints a stored key.\n", x.errCell(p.Key))
		}
		for _, f := range p.Files {
			if strings.Contains(f.Content, "<model-id>") {
				x.eprintf("Replace <model-id> with the name of a model your accounts serve: \"pluxy model list\" lists them.\n")
				break
			}
		}
	})
}

func runImportCPA(x *invocation) error {
	abs := func(p string) (string, error) {
		if p == "" || strings.HasPrefix(p, "~") {
			return p, nil
		}
		return filepath.Abs(p)
	}
	cfg, err := abs(x.args[0])
	if err != nil {
		return err
	}
	dir, err := abs(x.opts.authDir)
	if err != nil {
		return err
	}
	var r management.ImportReport
	req := management.SetupImportRequest{Config: cfg, AuthDir: dir, DryRun: x.opts.dryRun}
	err = x.call(http.MethodPost, "/setup/import", nil, req, &r, func() { printImportReport(x, r) })
	var ae *management.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusBadRequest && ae.Code != "" {
		return unreadableError{api: ae}
	}
	return err
}

func printImportReport(x *invocation, r management.ImportReport) {
	if r.DryRun {
		x.printf("Dry run: nothing was written.\n")
	}
	x.printf("\nBrought (%d):\n", len(r.Brought))
	rows := [][]string{{"WHAT", "NAME", "AS"}}
	for _, b := range r.Brought {
		rows = append(rows, []string{b.What, dash(b.Name), dash(b.As)})
	}
	x.table(rows)
	x.printf("\nChanged (%d):\n", len(r.Changed))
	rows = [][]string{{"WHAT", "NAME", "AS", "FROM", "TO", "WHY", "KEEP WITH"}}
	for _, c := range r.Changed {
		rows = append(rows, []string{c.What, dash(c.Name), dash(c.As), dash(c.From), dash(c.To), dash(c.Why), dash(c.KeepWith)})
	}
	x.table(rows)
	x.printf("\nNot brought (%d):\n", len(r.NotBrought))
	rows = [][]string{{"WHAT", "NAME", "WHY"}}
	for _, n := range r.NotBrought {
		rows = append(rows, []string{n.What, dash(n.Name), dash(n.Why)})
	}
	x.table(rows)
	if len(r.Needs) > 0 {
		x.printf("\nNeeds (install with pluxy ext install <pick>):\n")
		rows = [][]string{{"PICK", "WHY"}}
		for _, n := range r.Needs {
			rows = append(rows, []string{n.Pick, n.Why})
		}
		x.table(rows)
	}

}

type unreadableError struct {
	api *management.APIError
}

func (e unreadableError) Error() string { return e.api.Message }
func (e unreadableError) Unwrap() error { return e.api }
