package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/management"
)

var (
	walkScanEvery = time.Second
	walkScanTries = 10
)

var (
	errWalkBack    = errors.New("back to setup")
	errWalkStopped = errors.New("setup stopped; run pluxy setup to carry on where it stopped")
	errWalkEnded   = errors.New("standard input ended, so setup stopped; run pluxy setup to carry on where it stopped")
)

var openStepPhrases = map[string]string{
	"switch":   "the switch from CLIProxyAPI",
	"install":  "installing a kind of AI account",
	"accounts": "signing in to an account",
	"tools":    "connecting a coding tool",
}

const updateCheckQuestion = "Check extensions for updates once a day? This also turns off any extension withdrawn for safety. [y/N]: "

func (x *invocation) walksSetup() bool {
	return x.prompts() && stdoutIsTerminal(x.stdout) && stdoutIsTerminal(x.stderr)
}

type walkInput struct {
	ctx     context.Context
	term    *os.File
	mu      sync.Mutex
	cond    *sync.Cond
	pending []byte
	eof     bool
	wanted  bool
}

func newWalkInput(ctx context.Context, src io.Reader, term *os.File) *walkInput {
	in := &walkInput{ctx: ctx, term: term}
	in.cond = sync.NewCond(&in.mu)
	context.AfterFunc(ctx, func() {
		in.mu.Lock()
		in.cond.Broadcast()
		in.mu.Unlock()
	})
	go in.pump(src)
	return in
}

func (in *walkInput) pump(src io.Reader) {
	buf := make([]byte, 4096)
	for {
		in.mu.Lock()
		for !in.wanted && in.ctx.Err() == nil {
			in.cond.Wait()
		}
		if in.ctx.Err() != nil {
			in.mu.Unlock()
			return
		}
		in.wanted = false
		in.mu.Unlock()
		n, err := src.Read(buf)
		in.mu.Lock()
		in.wanted = false
		in.pending = append(in.pending, buf[:n]...)
		if err != nil {
			in.eof = true
		}
		in.cond.Broadcast()
		in.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (in *walkInput) want() {
	in.wanted = true
	in.cond.Broadcast()
	in.cond.Wait()
}

func (in *walkInput) take(wholeLine bool, max int) ([]byte, bool) {
	i := bytes.IndexByte(in.pending, '\n')
	switch {
	case i >= 0:
		n := i + 1
		if !wholeLine {
			n = min(n, max)
		}
		out := slices.Clone(in.pending[:n])
		in.pending = in.pending[n:]
		return out, true
	case in.eof && len(in.pending) > 0:
		n := len(in.pending)
		if !wholeLine {
			n = min(n, max)
		}
		out := slices.Clone(in.pending[:n])
		in.pending = in.pending[n:]
		return out, true
	}
	return nil, false
}

func (in *walkInput) line() (string, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for {
		if b, ok := in.take(true, 0); ok {
			return strings.TrimRight(string(b), "\r\n"), nil
		}
		switch {
		case in.eof:
			return "", io.EOF
		case in.ctx.Err() != nil:
			return "", errWalkStopped
		}
		in.want()
	}
}

type walkFlow struct {
	in     *walkInput
	closed bool
}

func (in *walkInput) flow() *walkFlow { return &walkFlow{in: in} }

func (f *walkFlow) Terminal() *os.File { return f.in.term }

func (f *walkFlow) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	in := f.in
	in.mu.Lock()
	defer in.mu.Unlock()
	for {
		if f.closed {
			return 0, io.EOF
		}
		if b, ok := in.take(false, len(p)); ok {
			return copy(p, b), nil
		}
		switch {
		case in.eof:
			return 0, io.EOF
		case in.ctx.Err() != nil:
			return 0, in.ctx.Err()
		}
		in.want()
	}
}

func (f *walkFlow) close() {
	f.in.mu.Lock()
	f.closed = true
	f.in.wanted = false
	f.in.cond.Broadcast()
	f.in.mu.Unlock()
}

type walkFacts struct {
	setup    management.Setup
	accounts []management.Account
	running  map[string]bool

	serviceCommand string
}

type providerWords struct{ title, phrase, account, ask string }

var providerWordsByID = map[string]providerWords{
	"pluxy/claude":            {"Claude", "Claude", "Claude account", ""},
	"pluxy/codex":             {"ChatGPT (Codex)", "ChatGPT (Codex)", "ChatGPT (Codex) account", ""},
	"pluxy/gemini":            {"Gemini", "Gemini", "Gemini account", ""},
	"pluxy/openai-compatible": {"Other service", "another service", "service", "Add a service by its address and key now?"},
}

func providerNamed(id, title string) providerWords {
	if w, ok := providerWordsByID[id]; ok {
		return w
	}
	if title == "" {
		_, title, _ = strings.Cut(id, "/")
		if title == "" {
			title = id
		}
	}
	return providerWords{title, title, title + " account", ""}
}

func (f walkFacts) providerWords(id string) providerWords {
	for _, p := range f.setup.Picks {
		if p.ID == id {
			return providerNamed(id, p.Title)
		}
	}
	return providerNamed(id, "")
}

func cpaImports(s management.Setup) []management.SetupImport {
	return slices.DeleteFunc(slices.Clone(s.Found.Imports), func(im management.SetupImport) bool { return im.Kind != "cliproxyapi" })
}

func walkCPA(s management.Setup) *management.SetupImport {
	found := cpaImports(s)
	for _, pick := range []func(management.SetupImport) bool{
		func(im management.SetupImport) bool { return im.Switched != nil },
		func(im management.SetupImport) bool { return im.Running != nil },
		func(management.SetupImport) bool { return true },
	} {
		if i := slices.IndexFunc(found, pick); i >= 0 {
			return &found[i]
		}
	}
	return nil
}

func walkSteps(s management.Setup) []string {
	steps := []string{"found"}
	if walkCPA(s) != nil {
		steps = append(steps, "switch")
	}
	return append(steps, "install", "accounts", "tools", "done")
}

func accountServes(a management.Account, running map[string]bool) bool {
	if a.Disabled || a.State == "reauth_required" {
		return false
	}
	if running != nil && a.Extension != "" && !running[a.Extension] {
		return false
	}
	switch a.Health.State {
	case "banned", "needs_login", "broken", "waiting_for_home", "no_provider":
		return false
	}
	return true
}

func connectedTools(s management.Setup) []management.SetupClient {
	return slices.DeleteFunc(slices.Clone(s.Found.Clients), func(c management.SetupClient) bool {
		return !c.Installed || c.State != management.ClientStateConfigured
	})
}

func (f walkFacts) providerReady(p management.SetupPick) bool {
	return p.Kind == "provider" && p.Installed && (f.running == nil || f.running[p.ID])
}

func (f walkFacts) providerUnavailable() bool {
	return !f.done("install") && len(installedProviders(f)) != 0
}

func (f walkFacts) openStepPhrase(step string) string {
	if (step == "install" || step == "accounts") && f.providerUnavailable() {
		return "checking the unavailable provider with pluxy ext list"
	}
	return openStepPhrases[step]
}

func (f walkFacts) done(step string) bool {
	switch step {
	case "switch":
		cpa := walkCPA(f.setup)
		return cpa != nil && (cpa.Switched != nil || cpa.LastImport != nil)
	case "install":
		return slices.ContainsFunc(f.setup.Picks, f.providerReady)
	case "accounts":
		return slices.ContainsFunc(f.accounts, func(a management.Account) bool { return accountServes(a, f.running) })
	case "tools":
		return len(connectedTools(f.setup)) > 0
	}
	return false
}

func (f walkFacts) skipped(step string) bool { return slices.Contains(f.setup.Skipped, step) }

func (f walkFacts) waitingFor(provider string) int {
	n := 0
	for _, a := range f.accounts {
		if a.Extension == provider {
			n++
		}
	}
	return n
}

func (f walkFacts) waitingText(provider string) string {
	switch n := f.waitingFor(provider); n {
	case 0:
		return ""
	case 1:
		return "an account pluxy already has uses it"
	default:
		return fmt.Sprintf("%d accounts pluxy already has use it", n)
	}
}

func (f walkFacts) neededPicks() []string {
	var ids []string
	for _, p := range f.setup.Picks {
		if p.Kind == "provider" && !p.Installed && f.waitingFor(p.ID) > 0 {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

var walkStepTitles = map[string]string{
	"found": "Found", "switch": "Switch", "install": "Install", "accounts": "Accounts", "tools": "Tools", "done": "Done",
}

type setupWalk struct {
	x         *invocation
	in        *walkInput
	device    bool
	elsewhere bool
	answered  bool
	steps     []string
}

func walkSetup(x *invocation) error {
	w := &setupWalk{x: x, in: newWalkInput(x.ctx, x.stdin, x.terminal())}
	x.ask = w.ask
	return w.run()
}

func (w *setupWalk) say(format string, a ...any) { w.x.printf(format, a...) }

func (w *setupWalk) load() (walkFacts, error) {
	s, err := w.x.client.Setup(w.x.ctx)
	if err != nil {
		return walkFacts{}, err
	}
	accounts, err := w.x.client.Accounts(w.x.ctx)
	if err != nil {
		return walkFacts{}, err
	}
	st, err := w.x.client.Status(w.x.ctx)
	if err != nil {
		return walkFacts{}, fmt.Errorf("checking provider status: %w", err)
	}
	f := walkFacts{setup: s, accounts: accounts, serviceCommand: st.ServiceCommand, running: make(map[string]bool, len(st.Extensions))}
	for _, e := range st.Extensions {
		if e.Current && (e.State == host.StateActive || e.State == host.StateIdle) {
			f.running[e.ID] = true
		}
	}
	return f, nil
}

func (w *setupWalk) loadSettled() (walkFacts, error) {
	f, err := w.load()
	if err != nil {
		return f, err
	}
	for i := 0; i < walkScanTries; i++ {
		waiting := w.device && i < 3 && !f.done("accounts")
		if !f.setup.Scanning && !waiting {
			break
		}
		if i == 0 {
			if waiting {
				w.say("Checking for accounts from your home…\n")
			} else {
				w.say("Looking at this computer…\n")
			}
		}
		select {
		case <-w.x.ctx.Done():
			return f, errWalkStopped
		case <-time.After(walkScanEvery):
		}
		if f, err = w.load(); err != nil {
			return f, err
		}
	}
	return f, nil
}

func (w *setupWalk) ask(prompt string) (string, error) {
	w.x.eprintf("%s", prompt)
	line, err := w.in.line()
	switch {
	case err == nil:
		return strings.TrimSpace(line), nil
	case errors.Is(err, io.EOF):
		w.x.eprintf("\n")
		return "", errWalkEnded
	}
	w.x.eprintf("\n")
	return "", err
}

func (w *setupWalk) choose(prompt, def, allowed string) (string, error) {
	for {
		raw, err := w.ask(prompt)
		if err != nil {
			return "", err
		}
		a := strings.ToLower(raw)
		switch a {
		case "":
			a = def
		case "yes":
			a = "y"
		case "no":
			a = "n"
		case "skip":
			a = "s"
		}
		if len(a) == 1 && strings.Contains(allowed, a) {
			return a, nil
		}
		help := ""
		if strings.Contains(allowed, "s") {
			help = skipHelp
		}
		w.x.eprintf("Answer %s.%s\n", answerWords(allowed), help)
	}
}

const skipHelp = " s skips this step: pluxy setup then stops asking about it."

func answerWords(allowed string) string {
	words := make([]string, 0, len(allowed))
	for _, r := range allowed {
		words = append(words, string(r))
	}
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

func (w *setupWalk) sub(args []string, tune func(*invocation), fn func(*invocation) error) error {
	flow := w.in.flow()
	defer flow.close()
	y := *w.x
	y.stdin = flow
	y.args = args
	if tune != nil {
		tune(&y)
	}
	return fn(&y)
}

func (w *setupWalk) stops(err error) bool {
	var ae *management.APIError
	return w.x.ctx.Err() != nil || management.IsUnreachable(err) ||
		(errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden))
}

func (w *setupWalk) attempt(err error) error {
	if err == nil || w.stops(err) {
		return err
	}
	printError(w.x.stderr, false, err)
	return nil
}

func (w *setupWalk) skip(step string) error {
	_, err := w.x.client.SetupSkip(w.x.ctx, step)
	if err != nil {
		return w.attempt(err)
	}
	w.say("Skipped. pluxy setup does not ask about this again; Setup in the panel can still do it.\n")
	return nil
}

func (w *setupWalk) prepare() error {
	x := w.x
	cause := x.notRunning
	if cause == nil {
		s, err := x.client.Setup(x.ctx)
		if !x.coreDown(err) {
			if err != nil || !s.FirstRun || slices.Contains(s.Skipped, "accounts") {
				return err
			}
			return w.offerLink()
		}
		cause = err
	}
	p, err := x.planStart(cause)
	if err != nil {
		return notRunningCause(err)
	}
	w.say("%s\n\n", p.explain())
	return w.chooseSetup(p)
}

func (w *setupWalk) offerLink() error {
	x := w.x
	if x.urlGiven || x.opts.start != "" || x.opts.unverified || len(x.opts.sha256) != 0 {
		return nil
	}
	accounts, err := x.client.Accounts(x.ctx)
	if err != nil || len(accounts) != 0 {
		return err
	}
	why, err := w.linkBlocker()
	var ae *management.APIError
	if errors.As(err, &ae) && !w.stops(err) &&
		(ae.Status == http.StatusNotFound || ae.Status == http.StatusMethodNotAllowed || ae.Status >= 500) {
		x.eprintf("warning: could not check links to other computers (%s). Continuing with local setup.\n", x.errCell(err.Error()))
		return nil
	}
	if err != nil || why != "" {
		return err
	}
	return w.chooseSetup(nil)
}

func (w *setupWalk) hasLinkOrRequest() (bool, error) {
	var s management.LinkStatus
	if _, err := w.x.client.Call(w.x.ctx, http.MethodGet, "/link", nil, nil, &s); err != nil {
		return false, err
	}
	return s.State != management.LinkNone || s.Attempt != nil && s.Attempt.EndedAt == nil, nil
}

func (w *setupWalk) linkBlocker() (string, error) {
	active, err := w.hasLinkOrRequest()
	if err != nil {
		return "", err
	}
	if active {
		return "this computer already has a link or a link request", nil
	}
	var d management.DevicesReply
	if _, err := w.x.client.Call(w.x.ctx, http.MethodGet, "/devices", nil, nil, &d); err != nil {
		return "", err
	}
	if d.Linking.Open || len(d.Devices) != 0 || len(d.Codes) != 0 || len(d.Requests) != 0 {
		return link.ErrIsHome.Error(), nil
	}
	return "", nil
}

func (w *setupWalk) chooseSetup(p *startPlan) error {
	for {
		w.say("How do you want to use pluxy?\n")
		w.say("  1. Sign in on this computer and connect your tools\n")
		w.say("  2. Use accounts from another computer by linking to it\n")
		prompt, allowed := "Answer [1/2, Enter for 1]: ", "12"
		if p != nil {
			w.say("  3. Manage another computer without linking or starting pluxy here\n")
			prompt, allowed = "Answer [1/2/3, Enter for 1]: ", "123"
		}
		a, err := w.choose(prompt, "1", allowed)
		if err != nil {
			return err
		}
		if a == "3" {
			w.say("%s", onAnotherComputer)
			w.elsewhere = true
			return nil
		}
		if p != nil {
			st, err := w.x.startCore(p)
			if err != nil {
				return err
			}
			w.x.sayStarted(st)
		}
		if a == "1" {
			return nil
		}
		w.say("\nLink to your home\n")
		if p != nil {
			why, err := w.linkBlocker()
			if err != nil {
				return err
			}
			if why != "" {
				return withNextStep{changeRefused{why}, linkStopped}
			}
			p = nil
		}
		err = w.linkStep()
		if !errors.Is(err, errWalkBack) {
			w.device = err == nil
			return err
		}
		w.say("Nothing linked. pluxy is running on this computer.\n\n")
	}
}

const onAnotherComputer = `This command reaches pluxy on another computer when you give it that pluxy's address and management key:
  pluxy setup --url http://<address>:7589 --key <management key>
or set PLUXY_URL and PLUXY_MANAGEMENT_KEY in your shell. pluxy keeps no saved connection, so each command needs them.
Nothing was set up on this computer.
`

func (w *setupWalk) askLink(prompt string) (string, error) {
	a, err := w.ask(prompt)
	if strings.EqualFold(a, "back") {
		return "", errWalkBack
	}
	return a, err
}

func (w *setupWalk) homeInput() (string, error) {
	lines := lineReader{term: w.in.term, stderr: w.x.stderr}
	if err := lines.hide("a join code", "use pluxy link - with a private file instead"); err != nil {
		return "", err
	}
	defer lines.show()
	value, err := w.askLink("Join code or address (hidden), Enter to search, or back: ")
	if err == nil || errors.Is(err, errWalkBack) {
		w.x.eprintf("\n")
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "pluxy link ")), err
}

func (w *setupWalk) linkStep() error {
	w.say("On the computer with your accounts, run pluxy device add.\n")
	w.say("Paste the private join code or the whole pluxy link command here.\n")
	w.say("With an address, check the match phrase on both computers before approving.\n")
	for {
		address, err := w.homeInput()
		if err != nil {
			return err
		}
		if address == "" {
			address, err = chooseHome(w.x, w.askLink)
		}
		if refused := linkRefused(err); refused != nil {
			return refused
		}
		var ae *management.APIError
		switch {
		case err == nil:
		case w.stops(err) || errors.Is(err, errWalkEnded) || errors.Is(err, errWalkBack):
			return err
		case errors.As(err, new(notFoundError)):
		case errors.As(err, &ae) && ae.Code == "link_closed":
			w.x.eprintf("None of them takes link requests now. Run pluxy device add on your home first.\n")
		default:
			printError(w.x.stderr, false, err)
		}
		if address == "" {
			continue
		}
		err = linkTo(w.x, address)
		if refused := linkRefused(err); refused != nil {
			return refused
		}
		if err == nil || w.stops(err) {
			return err
		}
		var after afterLinkError
		if errors.As(err, &after) {
			if after.stopSetup {
				w.x.eprintf("setup stopped: pluxy link status shows the current link\n")
				return err
			}
			printCLIError(w.x.stderr, false, nil, nil, w.x.target, err)
			return nil
		}
		active, checkErr := w.hasLinkOrRequest()
		if checkErr != nil || active {
			if checkErr != nil {
				err = checkErr
			}
			return withNextStep{err, "Setup stopped. Run pluxy link status to check the result. If your request is still waiting, pluxy unlink withdraws it."}
		}
		printError(w.x.stderr, false, err)
	}
}

const linkStopped = "setup stopped: pluxy link status shows this pluxy's link, and a pluxy that is a home cannot also be a device"

func linkRefused(err error) error {
	var ae *management.APIError
	if errors.As(err, &ae) && ae.Code == "conflict" {
		return withNextStep{err, linkStopped}
	}
	return nil
}

func (w *setupWalk) run() error {
	if err := w.prepare(); err != nil || w.elsewhere {
		return err
	}
	f, err := w.loadSettled()
	if err != nil {
		return err
	}
	steps := walkSteps(f.setup)
	if w.device {
		steps = []string{"tools", "done"}
	}
	w.steps = steps
	for i, step := range steps {
		if f, err = w.load(); err != nil {
			return err
		}
		head := fmt.Sprintf("%d/%d %s", i+1, len(steps), walkStepTitles[step])
		switch {
		case step == "found":
			w.say("\n%s\n", head)
			w.showFound(f)
			continue
		case step == "done":
			w.say("\n%s\n", head)
			return w.finish(f)
		case f.done(step):
			w.say("\n%s: done already\n", head)
			continue
		case f.skipped(step):
			w.say("\n%s: skipped earlier\n", head)
			continue
		}
		w.say("\n%s\n", head)
		var err error
		switch step {
		case "switch":
			err = w.switchStep(f)
		case "install":
			err = w.installStep(f)
		case "accounts":
			err = w.accountsStep(f)
		case "tools":
			err = w.toolsStep(f)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (w *setupWalk) showFound(f walkFacts) {
	s := f.setup
	said := false
	installed := map[string]bool{}
	for _, c := range s.Found.Clients {
		if !c.Installed {
			continue
		}
		installed[c.ID] = true
		if !said {
			w.say("Coding tools installed:\n")
		}
		said = true
		line := cmpOr(c.Name, c.ID)
		if c.Version != "" {
			line += " " + c.Version
		}
		var notes []string
		for _, si := range s.Found.SignIns {
			if si.From == c.ID {
				notes = append(notes, "signed in to "+f.providerWords(si.Provider).title)
			}
		}
		if c.State == management.ClientStateConfigured {
			notes = append(notes, "uses pluxy")
		}
		if len(notes) > 0 {
			line += ": " + strings.Join(notes, ", ")
		}
		w.say("  %s\n", w.x.cell(line))
	}
	for _, si := range s.Found.SignIns {
		if !installed[si.From] {
			said = true
			w.say("Sign-in found: %s (%s)\n", w.x.cell(si.Label), w.x.cell(f.providerWords(si.Provider).title))
		}
	}
	for _, im := range cpaImports(s) {
		said = true
		state := "not running"
		if im.Running != nil {
			state = "running"
		}
		if im.Address != "" {
			if im.Running != nil {
				state += " at " + im.Address
			} else {
				state += ", would answer at " + im.Address
			}
		}
		line := fmt.Sprintf("CLIProxyAPI setup with %s, %s (%s)", countOf(im.Accounts, "account", "accounts"), state, im.Config)
		switch {
		case im.Switched != nil:
			line += ". Already switched to pluxy."
		case im.LastImport != nil:
			line += ". Its accounts are already in pluxy."
		}
		w.say("%s\n", w.x.cell(line))
	}
	if s.Scanning {
		w.say("Still looking at this computer: run pluxy setup again later to see more.\n")
	}
	if !said {
		w.say("Nothing found on this computer. Next you pick the AI accounts you use.\n")
	}
}

func (w *setupWalk) switchStep(f walkFacts) error {
	var open []management.SetupImport
	for _, im := range cpaImports(f.setup) {
		if im.Switched == nil && im.LastImport == nil {
			open = append(open, im)
		}
	}
	cfg, err := foundSetup(open)
	if err != nil {
		printError(w.x.stderr, false, err)
		return nil
	}
	w.say("CLIProxyAPI is another proxy for AI coding tools, found on this computer.\n")
	w.say("Switching brings across its accounts, keys and settings, stops it, and answers at its address so your tools keep working. You can switch back.\n")
	w.say("c only copies its accounts, keys and settings into pluxy, and leaves CLIProxyAPI running as it is.\n")
	a, err := w.choose("Switch to pluxy now? [y/N/c/s]: ", "n", "yncs")
	if err != nil {
		return err
	}
	switch a {
	case "s":
		return w.skip("switch")
	case "y":
		w.say("\n")
		return w.attempt(w.sub([]string{cfg}, nil, runSwitchCPA))
	case "c":
		w.say("\n")
		return w.attempt(w.sub([]string{cfg}, nil, runImportCPA))
	}
	return nil
}

var installRank = []string{"pluxy/claude", "pluxy/codex", "pluxy/gemini", "pluxy/openai-compatible", "pluxy/xai", "pluxy/antigravity"}

func installable(picks []management.SetupPick) []management.SetupPick {
	var providers, extras []management.SetupPick
	for _, p := range picks {
		switch p.Kind {
		case "client":
		case "provider":
			providers = append(providers, p)
		default:
			extras = append(extras, p)
		}
	}
	var out []management.SetupPick
	used := map[string]bool{}
	add := func(p management.SetupPick) {
		if !used[p.ID] {
			used[p.ID] = true
			out = append(out, p)
		}
	}
	for _, id := range installRank {
		for _, p := range providers {
			if p.ID == id && (p.Installed || p.Suggested) {
				add(p)
			}
		}
	}
	for _, p := range providers {
		if p.Installed || p.Suggested {
			add(p)
		}
	}
	for _, id := range installRank {
		for _, p := range providers {
			if p.ID == id {
				add(p)
			}
		}
	}
	for _, p := range providers {
		add(p)
	}
	for _, p := range extras {
		add(p)
	}
	return out
}

func pickTitle(p management.SetupPick) string {
	if w, ok := providerWordsByID[p.ID]; ok {
		return w.title
	}
	return cmpOr(p.Title, p.ID)
}

func (w *setupWalk) installStep(f walkFacts) error {
	picks := installable(f.setup.Picks)
	if len(picks) == 0 {
		w.say("pluxy has nothing to install here: pluxy ext available shows what can be installed.\n")
		return nil
	}
	ticked := map[string]bool{}
	for _, p := range picks {
		ticked[p.ID] = (p.Suggested || f.waitingFor(p.ID) > 0) && !p.Installed
	}
	w.say("Tick the AI accounts you pay for. You can add or remove any of them later.\n")
	list := true
	for {
		if list {
			w.x.sayPicks(picks, ticked, f)
			for i, p := range picks {
				if w.x.screen().drawn() {
					break
				}
				box, why := "[ ]", cmpOr(p.Because, cmpOr(f.waitingText(p.ID), p.Summary))
				switch {
				case p.Installed:
					box, why = "[x]", "installed"
				case ticked[p.ID]:
					box = "[x]"
				}
				w.say("  %d. %s %s", i+1, box, w.x.cell(pickTitle(p)))
				if why != "" {
					w.say(": %s", w.x.cell(why))
				}
				w.say("\n")
			}
		}
		list = false
		var names, ids []string
		for _, p := range picks {
			if ticked[p.ID] && !p.Installed {
				names, ids = append(names, pickTitle(p)), append(ids, p.ID)
			}
		}
		prompt := "Nothing ticked. Enter moves on, s skips, or give numbers to tick: "
		if len(ids) > 0 {
			prompt = fmt.Sprintf("Install %s? [Y/n/s, or numbers to change the ticks]: ", w.x.errCell(joinNames(names)))
		}
		raw, err := w.ask(prompt)
		if err != nil {
			return err
		}
		switch a := strings.ToLower(raw); a {
		case "", "y", "yes":
			if len(ids) == 0 {
				return nil
			}
			var table bytes.Buffer
			err := w.sub(nil, func(y *invocation) { y.stdout = &table }, func(y *invocation) error { return postSetupPicks(y, ids) })
			if err != nil {
				_, _ = w.x.stdout.Write(table.Bytes())
				return w.attempt(err)
			}
			w.say("Installed %s.\n", w.x.cell(joinNames(names)))
			return nil
		case "n", "no":
			return nil
		case "s", "skip":
			return w.skip("install")
		default:
			toggled, bad := w.toggle(a, picks, ticked)
			list = toggled
			if bad != "" {
				w.x.eprintf("%s\n", w.x.errCell(bad))
			}
		}
	}
}

func (x *invocation) sayPicks(picks []management.SetupPick, ticked map[string]bool, f walkFacts) {
	x.draw(func(width int) []line {
		var out []line
		var rows [][]line
		flush := func() {
			out = append(out, fitGrid([]column{{right: true}, {}, {min: 16}, {min: 24, wraps: true}}, rows, width)...)
			rows = nil
		}
		extras := false
		for i, p := range picks {
			if p.Kind != "provider" && !extras {
				extras = true
				flush()
				out = append(out, nil, toned(strong, "Not accounts, but useful"))
			}
			box, note := toned(quiet, "[ ]"), toned(quiet, cmpOr(f.waitingText(p.ID), firstSentence(p.Summary)))
			if p.Because != "" {
				note = toned(plainTone, p.Because)
			}
			switch {
			case p.Installed:
				box, note = toned(good, "[✓]"), toned(good, "installed")
			case ticked[p.ID]:
				box = toned(accent, "[x]")
			}
			rows = append(rows, []line{toned(accent, strconv.Itoa(i+1)), box, text(pickTitle(p)), note})
		}
		flush()
		return append(out, nil)
	})
}

func firstSentence(s string) string {
	first, _, _ := strings.Cut(s, ". ")
	return strings.TrimSuffix(first, ".")
}

func (w *setupWalk) toggle(answer string, picks []management.SetupPick, ticked map[string]bool) (bool, string) {
	fields := strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	var nums []int
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil {
			return false, "Answer Y, n, s, or numbers from the list." + skipHelp
		}
		if n < 1 || n > len(picks) {
			return false, fmt.Sprintf("There is no number %d in the list.", n)
		}
		nums = append(nums, n)
	}
	if len(nums) == 0 {
		return false, "Answer Y, n, s, or numbers from the list." + skipHelp
	}
	for _, n := range nums {
		p := picks[n-1]
		if p.Installed {
			w.say("%s is installed already.\n", w.x.cell(pickTitle(p)))
			continue
		}
		ticked[p.ID] = !ticked[p.ID]
	}
	return true, ""
}

func joinNames(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (f walkFacts) accountNames(ids []string) []string {
	accounts := make([]namedAccount, 0, len(ids))
	for _, id := range ids {
		named := namedAccount{id: id}
		if i := slices.IndexFunc(f.accounts, func(a management.Account) bool { return a.ID == id }); i >= 0 {
			named.name, named.provider = f.accounts[i].Name, f.accounts[i].Extension
		}
		accounts = append(accounts, named)
	}
	labels := distinctNames(accounts)
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, labels[id])
	}
	return names
}

func (f walkFacts) hasAccount(provider string) bool {
	return slices.ContainsFunc(f.accounts, func(a management.Account) bool {
		return a.Extension == provider && accountServes(a, f.running)
	})
}

func (w *setupWalk) accountsStep(f walkFacts) error {
	if !f.done("install") {
		if len(installedProviders(f)) > 0 {
			w.say("No installed provider is ready. Run pluxy ext list to check its state.\n")
		} else {
			w.say("No kind of AI account is installed yet, so there is nothing to sign in to. The Install step adds one.\n")
		}
		return nil
	}
	asked := false
	for _, p := range installable(f.setup.Picks) {
		if !f.providerReady(p) || f.hasAccount(p.ID) {
			continue
		}
		asked = true
		skipped, err := w.signInTo(p)
		if err != nil || skipped {
			return err
		}
	}
	if !asked {
		w.say("Every kind of AI account you installed has an account already.\n")
	}
	return nil
}

func (w *setupWalk) signInTo(p management.SetupPick) (bool, error) {
	words := providerNamed(p.ID, p.Title)
	for {
		a, err := w.choose(w.x.errCell(cmpOr(words.ask, "Sign in to "+words.phrase+" now?"))+" [Y/n/s]: ", "y", "yns")
		if err != nil {
			return false, err
		}
		switch a {
		case "s":
			return true, w.skip("accounts")
		case "n":
			return false, nil
		}
		for {
			id, cannot, err := w.addAccount(p.ID, words)
			if err != nil || cannot {
				return false, err
			}
			if id == "" {
				break
			}
			again, err := w.poolAfter(id, words)
			if err != nil || !again {
				return false, err
			}
		}
	}
}

func (w *setupWalk) addAccount(provider string, words providerWords) (id string, cannot bool, err error) {
	methods, err := w.x.loginMethods()
	if err != nil {
		return "", false, w.attempt(err)
	}
	ext, err := methodsFor(methods, provider)
	if err != nil || len(ext.Methods) == 0 {
		w.say("%s is installed but cannot sign in yet: pluxy ext list shows whether it is running.\n", w.x.cell(words.title))
		return "", true, nil
	}
	method := ext.Methods[0].Method
	if len(ext.Methods) > 1 {
		w.say("How do you sign in to %s?\n", w.x.cell(words.phrase))
		for i, m := range ext.Methods {
			w.say("  %d. %s\n", i+1, w.x.cell(cmpOr(m.Label, m.Method)))
			if m.About != "" {
				w.say("     %s\n", w.x.cell(m.About))
			}
		}
		for {
			raw, err := w.ask(fmt.Sprintf("Number [1-%d, Enter for 1]: ", len(ext.Methods)))
			if err != nil {
				return "", false, err
			}
			if raw == "" {
				break
			}
			if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= len(ext.Methods) {
				method = ext.Methods[n-1].Method
				break
			}
			w.x.eprintf("Answer a number from 1 to %d.\n", len(ext.Methods))
		}
	}
	id = newAccountID()
	err = w.sub([]string{provider}, func(y *invocation) { y.opts.method, y.opts.id = method, id }, runAccountAdd)
	if err != nil {
		return "", false, w.attempt(err)
	}
	return id, false, nil
}

func (w *setupWalk) poolAfter(accountID string, words providerWords) (bool, error) {
	f, err := w.load()
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(f.setup.Pools, func(p management.SetupPool) bool { return slices.Contains(p.Accounts, accountID) })
	if i < 0 {
		return false, nil
	}
	names := f.accountNames(f.setup.Pools[i].Accounts)
	if len(names) >= 2 {
		w.say("%s: %d accounts, pooled: pluxy shares the work between %s and moves on when one runs out.\n", w.x.cell(words.title), len(names), w.x.cell(joinNames(names)))
		return false, nil
	}
	w.say("Add another %s and pluxy pools them: it shares the work and moves on when one runs out.\n", w.x.cell(words.account))
	a, err := w.choose(fmt.Sprintf("Add another %s? [y/N]: ", w.x.errCell(words.account)), "n", "yn")
	return a == "y", err
}

func (w *setupWalk) toolsStep(f walkFacts) error {
	var connect, byHand []management.SetupClient
	for _, c := range f.setup.Found.Clients {
		if !c.Installed || c.State == management.ClientStateConfigured {
			continue
		}
		switch {
		case c.CanConnect:
			connect = append(connect, c)
		case slices.Contains(core.ClientSnippetTools, c.ID):
			byHand = append(byHand, c)
		}
	}
	if len(connect) == 0 && len(byHand) == 0 {
		w.say("No coding tool here needs connecting.\n")
		return nil
	}
	switch {
	case len(connect) == 0 || f.done("accounts"):
	case w.device:
		w.say("%s\n", w.noAccountYet())
	case f.providerUnavailable():
		w.say("A tool you connect will get errors until a provider is ready.\n")
	default:
		w.say("pluxy has no working account yet, so a tool you connect gets errors until you add one.\n")
	}
	for _, c := range connect {
		name := cmpOr(c.Name, c.ID)
		a, err := w.choose(fmt.Sprintf("Connect %s? pluxy writes its settings into %s and keeps a copy of the file. [Y/n/s]: ", w.x.errCell(name), w.x.errCell(c.Config)), "y", "yns")
		if err != nil {
			return err
		}
		switch a {
		case "s":
			return w.skip("tools")
		case "y":
			if err := w.attempt(w.sub([]string{c.ID}, nil, func(y *invocation) error { return runClientConnect(y, "connect") })); err != nil {
				return err
			}
		}
	}
	for _, c := range byHand {
		w.say("pluxy cannot connect %s itself: pluxy tool show %s prints what to paste into its settings.\n", w.x.cell(cmpOr(c.Name, c.ID)), w.x.cell(c.ID))
	}
	return nil
}

func (w *setupWalk) finish(f walkFacts) error {
	s := f.setup
	if len(s.Pools) == 0 && w.device {
		w.say("Accounts: none from your home yet.\n")
	} else if len(s.Pools) == 0 {
		w.say("Accounts: none yet.\n")
	}
	for _, p := range s.Pools {
		names := f.accountNames(p.Accounts)
		w.say("%s: %s (%s)\n", w.x.cell(f.providerWords(p.Provider).title), countOf(len(p.Accounts), "account", "accounts"), w.x.cell(strings.Join(names, ", ")))
	}
	var used []string
	for _, c := range connectedTools(s) {
		used = append(used, cmpOr(c.Name, c.ID))
	}
	if len(used) == 0 {
		w.say("Tools using pluxy: none yet.\n")
	} else {
		w.say("Tools using pluxy: %s.\n", w.x.cell(joinNames(used)))
	}
	var open []string
	for _, step := range w.steps {
		switch {
		case step == "found" || step == "done" || f.done(step):
		case f.skipped(step):
			open = append(open, openStepPhrases[step]+" (skipped)")
		default:
			open = append(open, f.openStepPhrase(step))
		}
	}
	if len(open) > 0 {
		w.say("Not done yet: %s.\n", strings.Join(slices.Compact(open), ", "))
	}
	if !s.UpdateCheck && !s.UpdateCheckAsked {
		a, err := w.choose(updateCheckQuestion, "n", "yn")
		if err != nil {
			return err
		}
		if err := w.attempt(setUpdateCheck(w.x, a == "y")); err != nil {
			return err
		}
		if w.device {
			current, err := w.load()
			if err != nil {
				return err
			}
			if !f.done("accounts") && current.done("accounts") {
				w.say("An account is ready now.\n")
			}
			f = current
		}
	}
	if s.FirstRun || w.device {
		if err := w.tryTool(f); err != nil {
			return err
		}
	}
	if !s.FirstRun && w.device {
		w.say("Setup is finished.\n")
		w.nextSteps(f, used)
		return nil
	}
	if !s.FirstRun {
		if len(open) == 0 {
			w.say("Setup is finished already.\n")
		}
		w.x.sayStartsWithComputer(f.serviceCommand)
		return nil
	}
	if !w.answered {
		a, err := w.choose("Finish setup? [Y/n]: ", "y", "yn")
		if err != nil {
			return err
		}
		if a == "n" {
			w.say("Setup is not finished: pluxy setup carries on from here, and pluxy setup done ends it.\n")
			return nil
		}
	}
	var r management.SetupDoneReply
	return w.attempt(w.x.call(http.MethodPost, "/setup/done", nil, nil, &r, func() {
		w.say("Setup is finished.\n")
		w.nextSteps(f, used)
	}))
}

func (w *setupWalk) tryTool(f walkFacts) error {
	tools := connectedTools(f.setup)
	if !f.done("accounts") {
		return nil
	}
	if len(tools) == 0 {
		a, err := w.choose("Send one short message through pluxy now, to see that it works? [Y/n]: ", "y", "yn")
		if err != nil || a == "n" {
			return err
		}
		err = w.sub([]string{"Say hello in one short sentence."}, nil, runAsk)
		w.answered = err == nil
		return w.attempt(err)
	}
	name := cmpOr(tools[0].Name, tools[0].ID)
	a, err := w.choose(fmt.Sprintf("Send one short message through pluxy now, as %s would, to see that it works? [Y/n]: ", w.x.errCell(name)), "y", "yn")
	if err != nil || a == "n" {
		return err
	}
	err = w.sub([]string{tools[0].ID}, nil, runClientTest)
	w.answered = err == nil
	return w.attempt(err)
}

func (w *setupWalk) noAccountYet() string {
	if w.device {
		return "pluxy uses the accounts your home lends. None is ready yet. Run pluxy link status to check the connection and providers, and pluxy account list to see your accounts."
	}
	return "pluxy cannot take requests until it has a working account: pluxy account add <provider> adds one."
}

func (w *setupWalk) nextSteps(f walkFacts, used []string) {
	if !f.done("accounts") {
		if !w.device && f.providerUnavailable() {
			w.say("Run pluxy ext list to check why no installed provider is ready.\n")
		} else {
			w.say("%s\n", w.noAccountYet())
		}
	}
	switch len(used) {
	case 0:
	case 1:
		w.say("Start %s again if it is open, so it reads the new settings.\n", w.x.cell(used[0]))
	default:
		w.say("Start %s again if they are open, so they read the new settings.\n", w.x.cell(joinNames(used)))
	}
	tools := connectedTools(f.setup)
	if includesCodex(tools...) {
		w.say("%s\n", codexServerNote)
	}
	if len(tools) > 0 && f.done("accounts") && !w.answered {
		w.say("pluxy tool test %s sends one short message through pluxy, as %s would.\n", w.x.cell(tools[0].ID), w.x.cell(cmpOr(tools[0].Name, tools[0].ID)))
	}
	if len(used) == 0 && f.done("accounts") && !w.device {
		w.say("\nAny app that speaks to OpenAI, Claude or Gemini can use pluxy:\n")
		w.say("  address  %s\n", w.x.cell(strings.TrimSuffix(w.x.client.URL, "/")))
		w.say("  key      pluxy key show%s\n", w.x.firstKey())
	}
	w.say("\npluxy shows what is going on, and pluxy help the everyday commands.\n")
	if w.x.overSSH() {
		w.say("pluxy open shows how to see it in the browser of the computer you sit at.\n")
	}
	w.x.sayStartsWithComputer(f.serviceCommand)
}
