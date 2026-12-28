package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/management"
)

const (
	stepDone    = "done"
	stepSkipped = "skipped"
	stepOpen    = "open"
	stepWaiting = "waiting"
	stepFailed  = "failed"
)

const (
	cpaSwitch = "switch"
	cpaCopy   = "copy"
	cpaSkip   = "skip"
)

var cpaWays = []string{cpaSwitch, cpaCopy, cpaSkip}

func validCPA(v string) error {
	if v == "" || slices.Contains(cpaWays, v) {
		return nil
	}
	return usageError{fmt.Sprintf("--cpa %q: give %s", v, joinOr(cpaWays))}
}

type setupStep struct {
	Step  string          `json:"step"`
	State string          `json:"state"`
	Text  string          `json:"text"`
	Did   []string        `json:"did,omitempty"`
	Next  []string        `json:"next,omitempty"`
	Error json.RawMessage `json:"error,omitempty"`
}

type setupReport struct {
	Core     coreStart   `json:"core"`
	Steps    []setupStep `json:"steps"`
	Finished bool        `json:"finished"`
	Next     []string    `json:"next"`
}

type setupRun struct {
	x   *invocation
	rep setupReport
}

func runSetupYes(x *invocation) error {
	r := &setupRun{x: x}
	if err := r.ensureCore(); err != nil {
		return err
	}
	f, err := r.settled()
	if err != nil {
		return err
	}
	r.found(f)
	discovered := walkCPA(f.setup)
	for _, step := range []string{"switch", "install", "accounts", "tools"} {
		if step == "switch" && discovered == nil {
			if r.x.opts.cpa != "" {
				r.add(setupStep{Step: "switch", State: stepOpen, Text: "--cpa was given, but no CLIProxyAPI setup was found on this computer"})
			}
			continue
		}
		if f, err = r.load(); err != nil {
			return err
		}
		var st setupStep
		switch step {
		case "switch":
			cpa := walkCPA(f.setup)
			if cpa == nil || cpa.Config != discovered.Config {
				if x.opts.cpa != "" {
					r.add(r.failed("switch", errors.New("the CLIProxyAPI setup changed during discovery. Run pluxy setup to review it")))
					return r.end()
				}
				continue
			}
			st = r.switchStep(f, cpa)
		case "install":
			st = r.installStep(f)
		case "accounts":
			st = r.accountsStep(f)
		case "tools":
			st = r.toolsStep(f)
		}
		r.add(st)
		if r.stops(st) {
			return r.end()
		}
	}
	if f, err = r.load(); err != nil {
		return err
	}
	r.rep.Core.ServiceCommand = f.serviceCommand
	r.add(r.doneStep(f))
	return r.end()
}

func (r *setupRun) stops(st setupStep) bool {
	if st.State != stepFailed || st.Error == nil {
		return false
	}
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	_ = json.Unmarshal(st.Error, &body.Error)
	return body.Error.Code == "unreachable" || body.Error.Code == "unauthorized" || r.x.ctx.Err() != nil
}

func (r *setupRun) ensureCore() error {
	x := r.x
	cause := x.notRunning
	if cause == nil {
		_, err := x.client.Status(x.ctx)
		if !x.coreDown(err) {
			r.rep.Core = coreStart{URL: setupAddress.FindString(x.target.url), Config: x.target.config}
			return nil
		}
		cause = err
	}
	p, err := x.planStart(cause)
	if err != nil {
		return notRunningCause(err)
	}
	st, err := x.startCore(p)
	r.rep.Core = st
	if err != nil {
		return err
	}
	if !x.json {
		x.sayStarted(st)
	}
	return nil
}

func notRunningCause(err error) error {
	var nce noConfigError
	if errors.As(err, &nce) {
		nce.msg += ". --start no was given, so pluxy setup started nothing"
		return nce
	}
	return err
}

func (r *setupRun) load() (walkFacts, error) {
	w := &setupWalk{x: r.x}
	return w.load()
}

func (r *setupRun) settled() (walkFacts, error) {
	f, err := r.load()
	for i := 0; err == nil && f.setup.Scanning && i < walkScanTries; i++ {
		select {
		case <-r.x.ctx.Done():
			return f, r.x.ctx.Err()
		case <-time.After(walkScanEvery):
		}
		f, err = r.load()
	}
	return f, err
}

func (r *setupRun) add(st setupStep) {
	for i, command := range st.Next {
		st.Next[i] = r.onTarget(command)
	}
	r.rep.Steps = append(r.rep.Steps, st)
	if r.x.json {
		return
	}
	title := walkStepTitles[st.Step]
	line := title + ": " + st.Text
	if st.State == stepSkipped && st.Text == "" {
		line = title + ": skipped earlier"
	}
	r.x.printf("%s\n", r.x.cell(line))
	for _, n := range st.Next {
		r.x.printf("  next: %s\n", r.x.cell(n))
	}
}

func (r *setupRun) sub(args []string, tune func(*invocation), fn func(*invocation) error) error {
	y := *r.x
	y.args, y.tty, y.stdin = args, false, nil
	if r.x.json {
		y.json, y.stdout = false, io.Discard
	}
	if tune != nil {
		tune(&y)
	}
	return fn(&y)
}

func (r *setupRun) failed(step string, err error) setupStep {
	var b bytes.Buffer
	printError(&b, true, err)
	var body struct {
		Error json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(b.Bytes(), &body)
	if !r.x.json {
		printError(r.x.stderr, false, err)
	}
	return setupStep{Step: step, State: stepFailed, Text: "failed: " + err.Error(), Error: body.Error}
}

func (r *setupRun) found(f walkFacts) {
	var parts []string
	var tools []string
	for _, c := range f.setup.Found.Clients {
		if c.Installed {
			tools = append(tools, cmpOr(c.Name, c.ID))
		}
	}
	if len(tools) > 0 {
		parts = append(parts, "coding tools "+joinNames(tools))
	}
	for _, im := range cpaImports(f.setup) {
		parts = append(parts, "a CLIProxyAPI setup"+accountsPart(im.Accounts)+" ("+im.Config+")")
	}
	for _, si := range f.setup.Found.SignIns {
		parts = append(parts, fmt.Sprintf("a %s sign-in in %s", f.providerWords(si.Provider).title, si.From))
	}
	text := "nothing on this computer"
	if len(parts) > 0 {
		text = strings.Join(parts, "; ")
	}
	if f.setup.Scanning {
		text += " (core is still looking)"
	}
	r.add(setupStep{Step: "found", State: stepDone, Text: text})
}

func (r *setupRun) switchStep(f walkFacts, cpa *management.SetupImport) setupStep {
	switch {
	case cpa.Switched != nil:
		return setupStep{Step: "switch", State: stepDone, Text: "switched from CLIProxyAPI already; pluxy answers at " + cpa.Switched.Address}
	case cpa.LastImport != nil:
		return setupStep{Step: "switch", State: stepDone, Text: "CLIProxyAPI's accounts were brought across already"}
	case f.skipped("switch") && r.x.opts.cpa == "":
		return setupStep{Step: "switch", State: stepSkipped, Text: "skipped earlier"}
	}
	if _, err := foundSetup(f.setup.Found.Imports); err != nil && r.x.opts.cpa != cpaSkip {
		if r.x.opts.cpa == "" {
			return setupStep{Step: "switch", State: stepOpen, Text: err.Error()}
		}
		return r.failed("switch", fmt.Errorf("%w. Use pluxy switch cpa <config.yaml> to switch or pluxy import cpa <config.yaml> to copy", err))
	}
	switch r.x.opts.cpa {
	case cpaSwitch:
		if err := r.sub([]string{cpa.Config}, func(y *invocation) { y.opts.yes = true }, runSwitchCPA); err != nil {
			return r.failed("switch", err)
		}
		return setupStep{Step: "switch", State: stepDone, Text: "switched from CLIProxyAPI: its accounts, keys and settings are in pluxy, it is stopped, and pluxy answers at its address", Did: []string{cpa.Config}}
	case cpaCopy:
		if err := r.sub([]string{cpa.Config}, nil, runImportCPA); err != nil {
			return r.failed("switch", err)
		}
		return setupStep{Step: "switch", State: stepDone, Text: "copied CLIProxyAPI's accounts, keys and settings into pluxy; CLIProxyAPI is not stopped or changed", Did: []string{cpa.Config}}
	case cpaSkip:
		if _, err := r.x.client.SetupSkip(r.x.ctx, "switch"); err != nil {
			return r.failed("switch", err)
		}
		return setupStep{Step: "switch", State: stepSkipped, Text: "skipped: pluxy setup stops suggesting the switch"}
	}
	return setupStep{Step: "switch", State: stepOpen,
		Text: "a CLIProxyAPI setup" + accountsPart(cpa.Accounts) + " is on this computer (" + cpa.Config + "); left as it is",
		Next: []string{r.setupCommand(r.x.opts.picks) + " --cpa switch", r.setupCommand(r.x.opts.picks) + " --cpa copy"}}
}

func providerIDs(picks []management.SetupPick) []string {
	var ids []string
	for _, p := range installable(picks) {
		if p.Kind == "provider" {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

func (r *setupRun) installStep(f walkFacts) setupStep {
	todo := []string(r.x.opts.picks)
	if len(todo) == 0 && !f.skipped("install") {
		todo = suggestedUninstalled(f.setup.Picks)
		for _, id := range f.neededPicks() {
			if !slices.Contains(todo, id) {
				todo = append(todo, id)
			}
		}
	}
	if len(todo) == 0 {
		if check := r.x.opts.updateCheck; check.set {
			if err := r.sub(nil, nil, func(y *invocation) error { return setUpdateCheck(y, check.on) }); err != nil {
				return r.failed("install", fmt.Errorf("saving --update-check: %w", err))
			}
		}
		if f.skipped("install") {
			return setupStep{Step: "install", State: stepSkipped, Text: "skipped earlier"}
		}
		installed := installedProviders(f)
		if f.done("install") {
			return setupStep{Step: "install", State: stepDone, Text: "installed already: " + joinNames(installed)}
		}
		if len(installed) != 0 {
			return setupStep{Step: "install", State: stepWaiting, Text: "installed but unavailable: " + joinNames(installed), Next: []string{"pluxy ext list"}}
		}
		next := []string{"pluxy ext available"}
		ids := providerIDs(f.setup.Picks)
		text := "nothing is suggested to install, and no kind of AI account is installed"
		if len(ids) > 0 {
			text += "; pick one of " + strings.Join(ids, ", ")
			next = []string{r.setupCommand([]string{ids[0]})}
		}
		return setupStep{Step: "install", State: stepWaiting, Text: text, Next: next}
	}
	var reply bytes.Buffer
	err := r.sub(nil, func(y *invocation) { y.json, y.stdout = true, &reply }, func(y *invocation) error { return postSetupPicks(y, todo) })
	if err != nil {
		st := r.failed("install", err)
		var got management.SetupApplyReply
		if json.Unmarshal(reply.Bytes(), &got) == nil {
			for _, res := range got.Results {
				switch {
				case res.Status == management.SetupApplyUnverified && res.Gate != nil:
					var picks []string
					if len(r.x.opts.picks) > 0 {
						picks = []string{res.ID}
					}
					st.Next = append(st.Next, r.setupCommand(picks)+" --sha256 "+res.Gate.SHA256)
					st.Text += fmt.Sprintf("; %s is unverified, and is installed only once you agree to its digest %s", res.ID, res.Gate.SHA256)
				case res.Status == management.SetupApplyDone:
					st.Did = append(st.Did, res.ID)
				}
			}
		}
		return st
	}
	names := make([]string, 0, len(todo))
	for _, id := range todo {
		names = append(names, f.providerWords(id).title+" ("+id+")")
	}
	return setupStep{Step: "install", State: stepDone, Text: "installed " + joinNames(names), Did: todo}
}

func installedProviders(f walkFacts) []string {
	var out []string
	for _, p := range f.setup.Picks {
		if p.Kind == "provider" && p.Installed {
			out = append(out, pickTitle(p))
		}
	}
	return out
}

func (r *setupRun) accountsStep(f walkFacts) setupStep {
	if f.done("accounts") {
		var working []string
		for _, a := range f.accounts {
			if accountServes(a, f.running) {
				working = append(working, a.ID)
			}
		}
		return setupStep{Step: "accounts", State: stepDone, Text: "working accounts: " + joinNames(f.accountNames(working))}
	}
	if f.skipped("accounts") {
		return setupStep{Step: "accounts", State: stepSkipped, Text: "skipped earlier; pluxy takes no requests until an account works"}
	}
	methods, _ := r.x.loginMethods()
	var next, names []string
	asksSecret := false
	for _, p := range installable(f.setup.Picks) {
		if f.providerReady(p) && !f.hasAccount(p.ID) {
			line, secret := accountAddLine(methods, p.ID)
			next = append(next, line)
			asksSecret = asksSecret || secret
			names = append(names, providerNamed(p.ID, p.Title).phrase)
		}
	}
	if len(next) == 0 && len(installedProviders(f)) > 0 {
		return setupStep{Step: "accounts", State: stepWaiting, Text: "waiting for an installed provider to be ready", Next: []string{"pluxy ext list"}}
	}
	if len(next) == 0 {
		return setupStep{Step: "accounts", State: stepWaiting, Text: "install a provider before signing in. For example, if your service uses a base URL and an API key, run " + r.onTarget(r.setupCommand([]string{"pluxy/openai-compatible"})), Next: []string{"pluxy setup"}}
	}
	return setupStep{Step: "accounts", State: stepWaiting,
		Text: fmt.Sprintf("waiting for a sign-in to %s, which needs you: pluxy account add prints an address to open or asks for a key (pluxy account methods lists the ways to sign in and what each value is)%s", joinOr(names), secretNote(asksSecret)),
		Next: next}
}

func accountAddLine(methods management.LoginMethodsReply, provider string) (string, bool) {
	line := "pluxy account add " + provider
	ext, err := methodsFor(methods, provider)
	if err != nil || len(ext.Methods) != 1 {
		return line, false
	}
	secret := false
	for _, in := range ext.Methods[0].Inputs {
		switch {
		case in.Secret:
			secret = true
		case !in.Optional:
			line += fmt.Sprintf(" --input %s=<%s>", in.Name, in.Name)
		}
	}
	return line, secret
}

func secretNote(secret bool) string {
	if !secret {
		return ""
	}
	return "; replace each <...> with its value, and give the key on standard input, as in printf '%s\\n' \"$KEY\" | pluxy account add ..."
}

func (r *setupRun) toolsStep(f walkFacts) setupStep {
	want := []string(r.x.opts.tools)
	none := slices.Contains(want, "none")
	if none {
		return setupStep{Step: "tools", State: stepOpen, Text: "--tool none: no coding tool connected"}
	}
	var connect, byHand []management.SetupClient
	var unknown []string
	for _, id := range want {
		if !slices.ContainsFunc(f.setup.Found.Clients, func(c management.SetupClient) bool { return c.ID == id }) {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		var ids []string
		for _, c := range f.setup.Found.Clients {
			ids = append(ids, c.ID)
		}
		return r.failed("tools", usageError{fmt.Sprintf("--tool %s: not a coding tool pluxy knows (it knows %s)", strings.Join(unknown, ", "), strings.Join(ids, ", "))})
	}
	for _, c := range f.setup.Found.Clients {
		if !c.Installed || c.State == management.ClientStateConfigured || (len(want) > 0 && !slices.Contains(want, c.ID)) {
			continue
		}
		switch {
		case c.CanConnect:
			connect = append(connect, c)
		case slices.Contains(core.ClientSnippetTools, c.ID):
			byHand = append(byHand, c)
		}
	}
	var hand []string
	for _, c := range byHand {
		hand = append(hand, "pluxy tool show "+c.ID)
	}
	if len(connect) == 0 {
		if used := connectedTools(f.setup); len(used) > 0 {
			return setupStep{Step: "tools", State: stepDone, Text: "using pluxy already: " + joinNames(clientNames(used)), Next: hand}
		}
		if len(byHand) > 0 {
			return setupStep{Step: "tools", State: stepOpen, Text: "pluxy cannot connect " + joinNames(clientNames(byHand)) + " itself: pluxy tool show prints what to paste into its settings", Next: hand}
		}
		return setupStep{Step: "tools", State: stepOpen, Text: "no coding tool pluxy can connect is installed here; pluxy tool show <tool> prints what to paste into one"}
	}
	if !f.done("accounts") {
		return setupStep{Step: "tools", State: stepWaiting, Text: "waiting for a working account before connecting " + joinNames(clientNames(connect)) + ", so no tool is pointed at a pluxy that cannot answer yet"}
	}
	var did []string
	for _, c := range connect {
		if err := r.sub([]string{c.ID}, nil, func(y *invocation) error { return runClientConnect(y, "connect") }); err != nil {
			st := r.failed("tools", err)
			st.Did = did
			return st
		}
		did = append(did, c.ID)
	}
	restart := "; start them again if they are open, so they read their new settings"
	if len(connect) == 1 {
		restart = "; start it again if it is open, so it reads its new settings"
	}
	if includesCodex(connect...) {
		restart += ". " + codexServerNote
	}
	return setupStep{Step: "tools", State: stepDone, Text: "connected " + joinNames(clientNames(connect)) + restart, Did: did, Next: hand}
}

func accountsPart(n int) string {
	if n == 0 {
		return ""
	}
	return " with " + countOf(n, "account", "accounts")
}

func clientNames(cs []management.SetupClient) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, cmpOr(c.Name, c.ID))
	}
	return out
}

var setupAddress = regexp.MustCompile(`(?i)^https?://[a-z0-9.:_\[\]-]+/?$`)

func (r *setupRun) onTarget(cmd string) string {
	x := r.x
	if x.configFlag != "" {
		cmd += " --config " + quoteArg(x.configFlag)
	}
	if x.target.urlFrom == "--url" {
		cmd += " --url " + quoteArg(cmpOr(r.rep.Core.URL, "<core address>"))
	}
	if x.target.keyFrom == "--key" {
		cmd += ` --key "<your management key>"`
	}
	return cmd
}

func (r *setupRun) resume() string {
	return r.onTarget(r.setupCommand(r.x.opts.picks))
}

func (r *setupRun) setupCommand(picks []string) string {
	cmd := "pluxy setup --yes"
	for _, id := range picks {
		cmd += " --pick " + quoteArg(id)
	}
	for _, id := range r.x.opts.tools {
		cmd += " --tool " + quoteArg(id)
	}
	if r.x.opts.start != "" {
		cmd += " --start " + r.x.opts.start
	}
	if r.x.opts.updateCheck.set {
		cmd += " --update-check=" + r.x.opts.updateCheck.String()
	}
	return cmd
}

func (r *setupRun) doneStep(f walkFacts) setupStep {
	var open []string
	for _, st := range r.rep.Steps {
		if st.State == stepWaiting || st.State == stepFailed {
			open = append(open, f.openStepPhrase(st.Step))
		}
	}
	if len(open) > 0 {
		return setupStep{Step: "done", State: stepOpen, Text: "not finished yet: " + joinNames(slices.Compact(open)) + " still to do; run " + r.resume() + " again after that"}
	}
	if !f.setup.FirstRun {
		return setupStep{Step: "done", State: stepDone, Text: "setup was finished already"}
	}
	if _, err := r.x.client.Call(r.x.ctx, http.MethodPost, "/setup/done", nil, nil, nil); err != nil {
		return r.failed("done", err)
	}
	return setupStep{Step: "done", State: stepDone, Text: "setup is finished"}
}

func (r *setupRun) end() error {
	rep := &r.rep
	waiting, failed := false, false
	for _, st := range rep.Steps {
		switch st.State {
		case stepWaiting:
			waiting = true
		case stepFailed:
			failed = true
		}
		if st.State == stepWaiting || st.State == stepFailed {
			rep.Next = append(rep.Next, st.Next...)
		}
	}
	last := rep.Steps[len(rep.Steps)-1]
	rep.Finished = last.Step == "done" && last.State == stepDone
	if waiting || failed {
		rep.Next = append(rep.Next, r.resume())
	} else if f, err := r.load(); err == nil {
		for _, c := range connectedTools(f.setup) {
			rep.Next = append(rep.Next, r.onTarget("pluxy tool test "+c.ID))
			break
		}
	}
	rep.Next = slices.Compact(rep.Next)
	if rep.Next == nil {
		rep.Next = []string{}
	}
	if r.x.json {
		b, err := json.Marshal(rep)
		if err != nil {
			return err
		}
		if _, err := r.x.stdout.Write(append(b, '\n')); err != nil {
			return err
		}
	} else if waiting || failed {
		r.x.printf("Setup is not finished: do what the steps above say, then run %s again.\n", r.x.cell(r.resume()))
	} else {
		if len(rep.Next) > 0 {
			r.x.printf("Try it: %s sends one short message through pluxy, as that tool would.\n", r.x.cell(rep.Next[0]))
		}
		r.x.sayStartsWithComputer(rep.Core.ServiceCommand)
	}
	switch {
	case failed:
		return exitStatus(exitFailed)
	case waiting:
		return exitStatus(exitWaiting)
	}
	return nil
}
