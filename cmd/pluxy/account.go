package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var accountLoginWait = 2 * time.Second

const accountLoginAttempts = 3

var accountAnswerWait = time.Minute

const accountLoginTimeout = 30 * time.Minute

type waitingError struct{ msg string }

func (e waitingError) Error() string { return e.msg }

type inputFlag struct {
	values map[string]string
	bad    error
}

func (f *inputFlag) String() string { return "" }

func (f *inputFlag) Set(v string) error {
	name, value, ok := strings.Cut(v, "=")
	if !ok || name == "" {
		if f.bad == nil {
			f.bad = errors.New("write it as name=value")
		}
		return nil
	}
	if f.values == nil {
		f.values = map[string]string{}
	}
	f.values[name] = value
	return nil
}

func (x *invocation) loginMethods() (management.LoginMethodsReply, error) {
	var r management.LoginMethodsReply
	_, err := x.client.Call(x.ctx, http.MethodGet, "/login-methods", nil, nil, &r)
	return r, err
}

func methodsFor(r management.LoginMethodsReply, id string) (*management.LoginMethods, error) {
	var have, short []string
	found := -1
	for i := range r.Extensions {
		name := r.Extensions[i].Extension
		if name == id {
			return &r.Extensions[i], nil
		}
		have = append(have, name)
		if !strings.Contains(id, "/") && strings.HasSuffix(name, "/"+id) {
			short = append(short, name)
			found = i
		}
	}
	if len(short) == 1 {
		return &r.Extensions[found], nil
	}
	if len(short) > 1 {
		return nil, usageError{fmt.Sprintf("%q is the name of more than one extension: %s; give the whole ID", id, strings.Join(short, ", "))}
	}
	if len(have) == 0 {
		return nil, usageError{"no extension offers a sign-in: install one with pluxy ext install (pluxy ext list shows what is installed)"}
	}
	return nil, usageError{fmt.Sprintf("no extension %q offers a sign-in; these do: %s", id, strings.Join(have, ", "))}
}

func (x *invocation) installFor(provider string, cause error) (*management.LoginMethods, error) {
	var s management.Setup
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/setup", nil, nil, &s); err != nil {
		return nil, cause
	}
	i := slices.IndexFunc(s.Picks, func(p management.SetupPick) bool {
		return p.Kind == "provider" && !p.Installed && (p.ID == provider || shortID(p.ID) == provider || sameName(pickTitle(p), provider))
	})
	if i < 0 {
		return nil, cause
	}
	p := s.Picks[i]
	title := pickTitle(p)
	if x.json || !x.prompts() {
		return nil, withNextStep{notFoundError{title + " is not installed yet"}, "install it with: pluxy ext install " + p.ID}
	}
	said, err := x.asker()(title + " is not installed yet. Install it now? [Y/n]: ")
	if err != nil {
		return nil, err
	}
	if said = strings.ToLower(strings.TrimSpace(said)); said != "" && said != "y" && said != "yes" {
		return nil, withNextStep{errors.New("nothing was installed"), "pluxy ext available lists what can be"}
	}
	quietly := *x
	quietly.stdout = io.Discard
	if err := postSetupPicks(&quietly, []string{p.ID}); err != nil {
		return nil, err
	}
	methods, err := x.loginMethods()
	if err != nil {
		return nil, err
	}
	x.missing = "package"
	return methodsFor(methods, p.ID)
}

func pickMethod(m *management.LoginMethods, want, account string) (protocol.LoginMethod, error) {
	if want != "" {
		for _, method := range m.Methods {
			if method.Method == want {
				return method, nil
			}
		}
		var names []string
		for _, method := range m.Methods {
			names = append(names, method.Method)
		}
		if len(names) == 0 {
			return protocol.LoginMethod{}, usageError{fmt.Sprintf("%s has no sign-in methods; pluxy account methods shows the extensions that have one", m.Extension)}
		}
		return protocol.LoginMethod{}, usageError{fmt.Sprintf("%s has no sign-in method %q; it has %s", m.Extension, want, strings.Join(names, ", "))}
	}
	switch len(m.Methods) {
	case 0:
		return protocol.LoginMethod{}, usageError{fmt.Sprintf("%s has no sign-in methods; pluxy account methods shows the extensions that have one", m.Extension)}
	case 1:
		return m.Methods[0], nil
	}
	var labels []string
	for _, method := range m.Methods {
		label := method.Method
		if method.Label != "" {
			label += " (" + method.Label + ")"
		}
		labels = append(labels, label)
	}
	unrecorded := ""
	if account != "" {
		unrecorded = fmt.Sprintf(", and core does not record which one account %s used", account)
	}
	return protocol.LoginMethod{}, usageError{fmt.Sprintf("%s signs in %d ways%s; name one with --method: %s", m.Extension, len(m.Methods), unrecorded, strings.Join(labels, ", "))}
}

func (x *invocation) pickMethod(m *management.LoginMethods, account string) (protocol.LoginMethod, error) {
	if x.opts.method != "" || len(m.Methods) < 2 || !x.prompts() || x.typed != nil && x.missing == "" {
		return pickMethod(m, x.opts.method, account)
	}
	x.eprintf("How do you want to sign in to %s?\n", x.errCell(providerTitle(m.Extension)))
	for i, method := range m.Methods {
		x.eprintf("  %d. %s\n", i+1, x.errCell(cmpOr(method.Label, method.Method)))
		if method.About != "" {
			x.eprintf("     %s\n", x.errCell(method.About))
		}
	}
	for {
		said, err := x.asker()(fmt.Sprintf("Answer [1-%d, Enter for 1]: ", len(m.Methods)))
		if err != nil {
			return protocol.LoginMethod{}, err
		}
		said = strings.TrimSpace(said)
		if said == "" {
			return m.Methods[0], nil
		}
		if n, err := strconv.Atoi(said); err == nil && n >= 1 && n <= len(m.Methods) {
			return m.Methods[n-1], nil
		}
		x.eprintf("Type a number from 1 to %d.\n", len(m.Methods))
	}
}

func signInFlags(fs *flag.FlagSet, o *opts) {
	fs.StringVar(&o.method, "method", "", "the sign-in `method`, one of those pluxy account methods lists for the extension (default: the extension's only one)")
	signInValueFlag(fs, o)
	fs.BoolVar(&o.noWait, "no-wait", false, "print the sign-in's address or code and the command that finishes it, then stop, leaving it running in core")
	fs.StringVar(&o.loginProxy, "login-proxy", "", "sign in through this proxy (an http, https, socks5 or socks5h URL, or direct for none); it is used for this sign-in only")
}

func signInValueFlag(fs *flag.FlagSet, o *opts) {
	fs.Var(&o.input, "input", "one value the sign-in asks for, `name=value` (may be repeated). Every value not given here is read from standard input, one line each, in the order pluxy account methods lists the inputs; an empty line, or the end of standard input, leaves an optional one out. A secret is never taken from here: it is read from standard input too (on a terminal, from a prompt with echo off)")
}

func newAccountID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "acc_00000000"
	}
	return "acc_" + hex.EncodeToString(b[:])
}

func runAccountMethods(x *invocation) error {
	var r management.LoginMethodsReply
	return x.call(http.MethodGet, "/login-methods", nil, nil, &r, func() {
		if len(r.Extensions) == 0 {
			x.printf("no extension offers a sign-in: install one with pluxy ext install\n")
			return
		}
		rows := [][]string{{"EXTENSION", "METHOD", "KIND", "ACCESS", "LABEL", "INPUTS"}}
		for _, ext := range r.Extensions {
			for _, m := range ext.Methods {
				rows = append(rows, []string{ext.Extension, m.Method, m.Kind, dash(m.Access), dash(m.Label), inputsText(m.Inputs)})
			}
		}
		x.table(rows)
		for _, ext := range r.Extensions {
			for _, m := range ext.Methods {
				if !slices.ContainsFunc(m.Inputs, func(in protocol.LoginInput) bool { return in.Label != "" }) {
					continue
				}
				x.printf("\ninputs of %s %s, in the order a value is read from standard input:\n", x.cell(ext.Extension), x.cell(m.Method))
				lines := make([][]string, len(m.Inputs))
				for i, in := range m.Inputs {
					lines[i] = []string{"  " + inputsText([]protocol.LoginInput{in}), dash(in.Label)}
				}
				x.table(lines)
			}
		}
	})
}

func inputsText(inputs []protocol.LoginInput) string {
	if len(inputs) == 0 {
		return "-"
	}
	names := make([]string, len(inputs))
	for i, in := range inputs {
		name := in.Name
		if in.Secret {
			name += " (secret)"
		}
		if in.Optional {
			name += " (optional)"
		}
		names[i] = name
	}
	return strings.Join(names, ", ")
}

func takesOnlyItsInputs(method protocol.LoginMethod) bool {
	return method.Kind == protocol.LoginAPIKey
}

func refuseUnknownInputs(ext *management.LoginMethods, method protocol.LoginMethod, given map[string]string) error {
	if !takesOnlyItsInputs(method) {
		return nil
	}
	var unknown []string
	for name := range given {
		if !slices.ContainsFunc(method.Inputs, func(in protocol.LoginInput) bool { return in.Name == name }) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	for i, name := range unknown {
		unknown[i] = strconv.Quote(name)
	}
	which := "sign-in"
	if len(ext.Methods) > 1 {
		which = method.Method + " sign-in"
	}
	noun := "input"
	if len(unknown) > 1 {
		noun = "inputs"
	}
	takes := "it takes no inputs"
	if len(method.Inputs) > 0 {
		takes = "it takes " + inputsText(method.Inputs)
	}
	msg := fmt.Sprintf("%s's %s has no %s %s; %s", ext.Extension, which, noun, strings.Join(unknown, ", "), takes)
	var elsewhere []string
	for _, other := range ext.Methods {
		if other.Method == method.Method {
			continue
		}
		for _, name := range unknown {
			if slices.ContainsFunc(other.Inputs, func(in protocol.LoginInput) bool { return strconv.Quote(in.Name) == name }) {
				elsewhere = append(elsewhere, fmt.Sprintf("%s is an input of --method %s", name, other.Method))
			}
		}
	}
	if len(elsewhere) > 0 {
		msg += "; " + strings.Join(elsewhere, ", ")
	}
	return usageError{msg}
}

func (x *invocation) noteUnusedInputs(in signInInputs) {
	if len(in.vals) == 0 {
		return
	}
	names := slices.Sorted(maps.Keys(in.vals))
	for i, name := range names {
		names[i] = strconv.Quote(name)
	}
	x.eprintf("not used: the sign-in never asked for %s\n", strings.Join(names, ", "))
}

func runAccountAdd(x *invocation) error {
	keptProxy := ""
	if x.opts.keepProxy {
		keptProxy = strings.TrimSpace(x.opts.loginProxy)
		if keptProxy == "" {
			return usageError{"--keep-proxy keeps the proxy of --login-proxy for the account's requests: give --login-proxy <url> with it"}
		}
	}
	provider := x.args[0]
	methods, err := x.loginMethods()
	if err != nil {
		return err
	}
	ext, err := methodsFor(methods, provider)
	if err != nil {
		ext, err = x.installFor(provider, err)
	}
	if err != nil {
		return err
	}
	method, err := x.pickMethod(ext, "")
	if err != nil {
		return err
	}
	if err := refuseUnknownInputs(ext, method, x.opts.input.values); err != nil {
		return err
	}
	id := x.opts.id
	if id == "" {
		id = newAccountID()
	}
	if !cred.ValidID(id) {
		return usageError{fmt.Sprintf("account ID %q is not valid: use 1 to 128 letters, digits, dots, underscores or hyphens, starting with a letter or digit and not ending with a dot (--id)", id)}
	}
	lines := x.lines()
	defer lines.close()
	in := signInInputs{vals: maps.Clone(x.opts.input.values), skipOptional: method.Kind == protocol.LoginBrowser}
	input, ended, err := x.startInputs(method.Inputs, in, lines)
	if err != nil {
		return err
	}
	var reply management.LoginReply
	body, err := x.client.Call(x.ctx, http.MethodPost, "/accounts", nil, management.AddAccountRequest{
		ID: id, Extension: ext.Extension, Method: method.Method, Label: x.opts.label, Input: input,
		ProxyURL: keptProxy, LoginProxyURL: x.opts.loginProxy, QuotaOnly: x.opts.quotaOnly, OnlyHere: x.opts.onlyHere,
	}, &reply)
	if err != nil {
		return err
	}
	if reply.Login.ID == "" {
		return errors.New("core started no sign-in")
	}
	return x.afterLoginStart(reply.Login, body, in, lines, ended, signedInAdded)
}

func runAccountLogin(x *invocation) error {
	id := x.args[0]
	var accounts management.AccountsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &accounts); err != nil {
		return err
	}
	i := slices.IndexFunc(accounts.Accounts, func(a management.Account) bool { return a.ID == id })
	if i < 0 {
		return &management.APIError{Status: http.StatusNotFound, Code: "not_found", Message: fmt.Sprintf("no account %q", id)}
	}
	ext := accounts.Accounts[i].Extension
	if ext == "" {
		return &management.APIError{Status: http.StatusConflict, Code: "conflict", Message: fmt.Sprintf("account %q is run by no extension", id)}
	}
	methods, err := x.loginMethods()
	if err != nil {
		return err
	}
	offered, err := methodsFor(methods, ext)
	if err != nil {
		return err
	}
	method, err := x.pickMethod(offered, id)
	if err != nil {
		return err
	}
	if err := refuseUnknownInputs(offered, method, x.opts.input.values); err != nil {
		return err
	}
	lines := x.lines()
	defer lines.close()
	in := signInInputs{vals: maps.Clone(x.opts.input.values), kept: settingsKeys(accounts.Accounts[i].Settings), skipOptional: method.Kind == protocol.LoginBrowser}
	input, ended, err := x.startInputs(method.Inputs, in, lines)
	if err != nil {
		return err
	}
	var reply management.LoginReply
	body, err := x.client.Call(x.ctx, http.MethodPost, accountPath(id)+"/login", nil, management.LoginAgainRequest{
		Method: method.Method, Input: input, LoginProxyURL: x.opts.loginProxy,
	}, &reply)
	if err != nil {
		return err
	}
	if reply.Login.ID == "" {
		return errors.New("core started no sign-in")
	}
	return x.afterLoginStart(reply.Login, body, in, lines, ended, signedInAgain)
}

const (
	signedInAdded = "added"
	signedInAgain = "signed in again"
	signedIn      = "signed in"
)

func runAccountFinish(x *invocation) error {
	id := x.args[0]
	if x.opts.cancel {
		if len(x.opts.input.values) > 0 || x.opts.noWait || x.opts.updateExisting {
			return usageError{"--cancel cancels the sign-in and cannot be combined with --input, --no-wait or --update-existing"}
		}
		err := x.call(http.MethodDelete, "/logins/"+url.PathEscape(id), nil, nil, nil, func() {
			x.printf("sign-in %s cancelled\n", x.cell(id))
		})
		return signInNotFound(id, err)
	}
	var accounts management.AccountsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &accounts); err != nil {
		return err
	}
	l, body, err := x.readLogin(x.ctx, id)
	if err != nil {
		return signInNotFound(id, err)
	}
	given := x.opts.input.values
	if l.State != management.LoginPending {
		if len(given) > 0 {
			x.eprintf("the sign-in has already ended, so nothing was sent\n")
		}
		return x.loginEnded(l, body, signedIn)
	}
	done, in := signedInAdded, signInInputs{vals: maps.Clone(given)}
	if i := slices.IndexFunc(accounts.Accounts, func(a management.Account) bool { return a.ID == l.Account }); i >= 0 {
		done, in.kept = signedInAgain, settingsKeys(accounts.Accounts[i].Settings)
	}
	if err := checkSignInValues(l.Prompt, given); err != nil {
		return err
	}
	if x.opts.noWait {
		return x.finishOnce(l, body, given, done)
	}
	lines := x.lines()
	defer lines.close()
	x.joinedLogin = true
	answered := ""
	if answersPrompt(l.Prompt, given, in.kept) {
		if err := x.sendInput(x.ctx, l.ID, given); err != nil {
			if x.ctx.Err() != nil {
				return x.cancelLogin(l.ID, errors.New("sign-in cancelled"))
			}
			return err
		}
		answered, in.vals = promptKey(l.Prompt), nil
	}
	return x.followLogin(l, body, in, lines, false, done, answered)
}

func (x *invocation) finishOnce(l management.Login, body []byte, given map[string]string, done string) error {
	if len(given) > 0 {
		sentFor := promptKey(l.Prompt)
		if err := x.sendInput(x.ctx, l.ID, given); err != nil {
			return err
		}
		select {
		case <-x.ctx.Done():
			return errors.New("interrupted; the sign-in goes on in core")
		case <-time.After(accountLoginWait):
		}
		var err error
		if l, body, err = x.readLogin(x.ctx, l.ID); err != nil {
			return err
		}
		if l.State == management.LoginPending && promptKey(l.Prompt) == sentFor {
			x.eprintf("the value was sent, and the sign-in has not finished with it yet or did not take it; read it again with: %s --no-wait\n", x.errCell(x.finishCommand(l, false)))
		}
	}
	if l.State != management.LoginPending {
		return x.loginEnded(l, body, done)
	}
	return x.leaveWaiting(l, body)
}

func signInNotFound(id string, err error) error {
	var ae *management.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound || ae.Code != "not_found" {
		return err
	}
	return &management.APIError{Status: http.StatusNotFound, Code: "not_found", Message: fmt.Sprintf("no such sign-in %q: core forgets a sign-in when it restarts and some time after it ends; pluxy account list shows the accounts", id)}
}

func checkSignInValues(p *protocol.Prompt, given map[string]string) error {
	var fields []protocol.LoginInput
	if p != nil {
		fields = p.Inputs
	}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		i := slices.IndexFunc(fields, func(f protocol.LoginInput) bool { return f.Name == name })
		if i < 0 {
			asks := "no value"
			if len(fields) > 0 {
				asks = inputsText(fields)
			}
			return usageError{"--input names a value the sign-in does not ask for now; it asks for " + asks}
		}
		if fields[i].Secret {
			return secretInInput(fields[i])
		}
	}
	return nil
}

func answersPrompt(p *protocol.Prompt, given map[string]string, kept map[string]bool) bool {
	if p == nil || len(given) == 0 {
		return false
	}
	return !slices.ContainsFunc(p.Inputs, func(f protocol.LoginInput) bool {
		_, ok := given[f.Name]
		return !ok && !optionalInput(f, kept)
	})
}

func secretInInput(f protocol.LoginInput) error {
	return usageError{fmt.Sprintf("%s is secret: the sign-in reads it from a prompt or standard input, never from --input", fieldName(f))}
}

func (x *invocation) afterLoginStart(l management.Login, body []byte, in signInInputs, lines *lineReader, ended bool, done string) error {
	if x.opts.noWait && l.State == management.LoginPending {
		if l.Prompt != nil && l.Prompt.Kind == protocol.PromptInput {
			var names []string
			for _, f := range l.Prompt.Inputs {
				names = append(names, fieldName(f))
			}
			need := "a value"
			if len(names) > 0 {
				need = strings.Join(names, ", ")
			}
			return x.cancelLogin(l.ID, usageError{fmt.Sprintf("the sign-in waits for %s, and --no-wait leaves nothing to answer it: run it again without --no-wait", need)})
		}
		return x.leaveWaiting(l, body)
	}
	err := x.followLogin(l, body, in, lines, ended, done, "")
	x.noteUnusedInputs(in)
	return err
}

func (x *invocation) leaveWaiting(l management.Login, body []byte) error {
	x.loginPrompt(l, "and put it in the command below.")
	x.nextSteps(l)
	if x.json {
		if err := x.writeBody(body); err != nil {
			return err
		}
	}
	return waitingError{fmt.Sprintf("waiting for the sign-in for %s to finish: it goes on in core, and the account appears in pluxy account list when it does", l.Account)}
}

func (x *invocation) nextSteps(l management.Login) {
	x.eprintf("sign-in: %s (core gives up on it %s after it started)\n", x.errCell(l.ID), humanSpan(cred.LoginTimeout))
	var fields []protocol.LoginInput
	if l.Prompt != nil {
		fields = l.Prompt.Inputs
	}
	switch {
	case len(fields) == 0:
		x.eprintf("check on it with: %s\n", x.errCell(x.finishCommand(l, false)))
	case len(valueFields(fields)) == 0:
		x.eprintf("finish it with this, which reads %s from a prompt or standard input: %s\n", x.errCell(inputsText(fields)), x.errCell(x.finishCommand(l, false)))
	default:
		x.eprintf("finish it with: %s\n", x.errCell(x.finishCommand(l, true)))
		if finishesItself(l) {
			x.eprintf("or, once your browser shows that you are signed in, check on it with: %s\n", x.errCell(x.finishCommand(l, false)))
		}
	}
}

func finishesItself(l management.Login) bool {
	return l.FromThisComputer && l.Prompt != nil && l.Prompt.Kind == protocol.PromptBrowser &&
		!slices.ContainsFunc(l.Prompt.Inputs, func(f protocol.LoginInput) bool { return !f.Optional })
}

func valueFields(fields []protocol.LoginInput) []protocol.LoginInput {
	var required, all []protocol.LoginInput
	for _, f := range fields {
		if f.Secret {
			continue
		}
		all = append(all, f)
		if !f.Optional {
			required = append(required, f)
		}
	}
	if len(required) > 0 {
		return required
	}
	return all
}

func (x *invocation) finishCommand(l management.Login, withValues bool) string {
	cmd := "pluxy account finish " + l.ID
	if x.configFlag != "" {
		cmd += " --config " + quoteArg(x.configFlag)
	}
	if x.target.urlFrom == "--url" {
		cmd += " --url " + quoteArg(x.target.url)
	}
	if x.target.keyFrom == "--key" {
		cmd += ` --key "<your management key>"`
	}
	if !withValues || l.Prompt == nil {
		return cmd
	}
	value := "<value>"
	if l.Prompt.Kind == protocol.PromptBrowser {
		value = "<the address your browser ends on>"
	}
	for _, f := range valueFields(l.Prompt.Inputs) {
		cmd += fmt.Sprintf(` --input %s="%s"`, f.Name, value)
	}
	return cmd
}

func (x *invocation) pasteHow(l management.Login, ended bool) string {
	switch {
	case ended:
		return "and run: " + x.finishCommand(l, true)
	case x.prompts():
		return "and paste it here."
	}
	return "and give it on standard input, or run: " + x.finishCommand(l, true)
}

func (x *invocation) browserInputEnded(l management.Login) {
	then, how := "", "Finish it from another shell with: "
	if finishesItself(l) {
		then, how = "The sign-in still finishes by itself when your browser returns to pluxy. ", "If the page your browser ends on does not load, finish it from another shell with: "
	}
	x.eprintf("standard input has ended, so nothing more can be pasted here. %sCore gives up on the sign-in %s after it started. Ctrl-C cancels it.\n", then, humanSpan(cred.LoginTimeout))
	x.eprintf("%s%s\n", how, x.errCell(x.finishCommand(l, true)))
}

func (x *invocation) followLogin(l management.Login, body []byte, in signInInputs, lines *lineReader, ended bool, done, answeredPrompt string) error {
	ctx, stop := context.WithTimeout(x.ctx, accountLoginTimeout)
	defer stop()
	x.restoreEcho = lines.show
	defer func() { x.restoreEcho = nil }()

	shown := answeredPrompt
	var prompt *promptInput
	answered, reshown := answeredPrompt != "", false
	var giveUp <-chan time.Time
	var unanswered protocol.LoginInput
	browserLeft, waitSaid := false, false
	failures := 0
	timer := time.NewTimer(accountLoginWait)
	defer timer.Stop()
	for {
		if l.State != management.LoginPending {
			if !ended {
				x.leaveAskedLine(prompt)
			}
			return x.loginEnded(l, body, done)
		}
		if key := promptKey(l.Prompt); l.Prompt != nil && (key != shown || reshown) {
			repeated := key == shown
			shown, answered, reshown, giveUp, browserLeft = key, false, false, nil, false
			if !ended {
				x.leaveAskedLine(prompt)
			}
			var err error
			if prompt, err = x.newPromptInput(l.Prompt, in); err != nil {
				return x.cancelLogin(l.ID, err)
			}
			prompt.repeated = repeated
			if ended {
				lines.show()
			} else if err := lines.field(prompt.next()); err != nil {
				return x.cancelLogin(l.ID, err)
			}
			lines.dropTyped()
			if !(repeated && ended) {
				if repeated {
					x.eprintf("the sign-in is still asking; give the value again if the last one was wrong\n")
				}
				how := ""
				if prompt.next() != nil {
					how = x.pasteHow(l, ended)
				}
				x.loginPrompt(l, how)
			}
		}
		var field *protocol.LoginInput
		if prompt != nil {
			field = prompt.next()
		}
		if ended {
			lines.show()
		} else if err := lines.field(field); err != nil {
			return x.cancelLogin(l.ID, err)
		}
		if prompt != nil && field == nil {
			answer := prompt
			prompt = nil
			if answer.answerable() {
				if err := x.sendInput(ctx, l.ID, answer.got); err != nil {
					if ended || !loginRetryable(ctx, err) {
						return x.cancelLogin(l.ID, err)
					}
					msg := fmt.Sprintf("the sign-in did not take that (%v); give it again\n", err)
					if stderrIsTerminal(x.stderr) {
						_ = writeEscaped(x.stderr, []byte(msg))
					} else {
						x.eprintf("%s", msg)
					}
					shown = ""
					continue
				}
				answered = true
				timer.Reset(accountLoginWait)
				if next, nextBody, err := x.readLogin(ctx, l.ID); err == nil {
					l, body = next, nextBody
				}
				continue
			}
		}
		var input <-chan lineRead
		if field != nil {
			if err := x.asks(*field); err != nil {
				if x.joinedLogin {
					lines.show()
					return err
				}
				return x.cancelLogin(l.ID, err)
			}
			if x.prompts() && !ended {
				prompt.ask(x)
			}
			lines.start()
			input = lines.lines
		}
		var inputEnd <-chan struct{}
		if browserLeft && !waitSaid {
			lines.start()
			inputEnd = lines.finished
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return x.cancelLogin(l.ID, fmt.Errorf("the sign-in did not finish in %s", accountLoginTimeout))
			}
			return x.cancelLogin(l.ID, errors.New("sign-in cancelled"))
		case <-giveUp:
			return x.cancelLogin(l.ID, usageError{fmt.Sprintf("the sign-in still asks for %s after the value it was given: %s", fieldName(unanswered), inputHint(unanswered))})
		case <-inputEnd:
			waitSaid = true
			x.browserInputEnded(l)
		case r := <-input:
			if !r.ok {
				if prompt.kind == protocol.PromptBrowser {
					if !waitSaid {
						waitSaid = true
						if x.prompts() && !ended {
							x.eprintf("\n")
						}
						x.browserInputEnded(l)
					}
				} else if lines.hidden() {
					x.eprintf("\n")
				}
				ended = true
				if prompt.repeated && len(prompt.done) == 0 {
					if prompt.kind == protocol.PromptInput {
						unanswered = *field
						giveUp = time.After(accountAnswerWait)
					}
					prompt = nil
					continue
				}
				if err := prompt.endOfInput(x, l.ID); err != nil {
					return err
				}
				continue
			}
			complete, err := prompt.take(r)
			if err != nil {
				return x.cancelLogin(l.ID, err)
			}
			if complete && lines.hidden() {
				x.eprintf("\n")
			}
		case <-timer.C:
			next, nextBody, err := x.readLogin(ctx, l.ID)
			switch {
			case err == nil:
				failures = 0
				if answered && promptKey(next.Prompt) == shown {
					if x.prompts() {
						reshown = true
					} else if next.Prompt.Kind == protocol.PromptBrowser {
						browserLeft = true
					} else if giveUp == nil && next.Prompt.Kind == protocol.PromptInput && len(next.Prompt.Inputs) > 0 {
						unanswered = next.Prompt.Inputs[0]
						giveUp = time.After(accountAnswerWait)
					}
				}
				l, body = next, nextBody
				timer.Reset(accountLoginWait)
			case !loginRetryable(ctx, err) || failures+1 >= accountLoginAttempts:
				return x.cancelLogin(l.ID, fmt.Errorf("the sign-in could not be read: %w", err))
			default:
				failures++
				msg := fmt.Sprintf("could not read the sign-in (%v); trying again\n", err)
				if stderrIsTerminal(x.stderr) {
					_ = writeEscaped(x.stderr, []byte(msg))
				} else {
					x.eprintf("%s", msg)
				}
				timer.Reset(accountLoginWait << failures)
			}
		}
	}
}

type signInInputs struct {
	vals         map[string]string
	kept         map[string]bool
	skipOptional bool
}

func optionalInput(f protocol.LoginInput, kept map[string]bool) bool {
	return f.Optional || (!f.Secret && kept[f.Name])
}

func settingsKeys(raw json.RawMessage) map[string]bool {
	keys := map[string]bool{}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return keys
	}
	for k := range m {
		keys[k] = true
	}
	return keys
}

type promptInput struct {
	kind     string
	fields   []protocol.LoginInput
	kept     map[string]bool
	got      map[string]string
	done     map[string]bool
	asked    map[string]bool
	eof      bool
	value    *inputValue
	repeated bool
}

func (x *invocation) newPromptInput(p *protocol.Prompt, in signInInputs) (*promptInput, error) {
	g := &promptInput{kind: p.Kind, fields: p.Inputs, kept: in.kept,
		got: map[string]string{}, done: map[string]bool{}, asked: map[string]bool{}}
	var secret *protocol.LoginInput
	for i, f := range p.Inputs {
		v, ok := in.vals[f.Name]
		if !ok {
			continue
		}
		delete(in.vals, f.Name)
		if f.Secret && secret == nil {
			secret = &p.Inputs[i]
		}
		g.got[f.Name] = v
		g.done[f.Name] = true
	}
	if secret != nil {
		return nil, secretInInput(*secret)
	}
	return g, nil
}

func (g *promptInput) next() *protocol.LoginInput {
	if g.eof {
		return nil
	}
	for i := range g.fields {
		if !g.done[g.fields[i].Name] {
			return &g.fields[i]
		}
	}
	return nil
}

func (g *promptInput) answerable() bool { return len(g.fields) > 0 && !g.eof }

func (g *promptInput) ask(x *invocation) {
	f := g.next()
	if f == nil || g.asked[f.Name] {
		return
	}
	g.asked[f.Name] = true
	x.askField(*f)
}

func (x *invocation) leaveAskedLine(g *promptInput) {
	if g == nil || !x.prompts() {
		return
	}
	if f := g.next(); f != nil && g.asked[f.Name] {
		x.eprintf("\n")
	}
}

func (g *promptInput) waitsPast(f protocol.LoginInput, line lineRead) bool {
	if g.kind != protocol.PromptBrowser || g.value != nil || line.tooLong || strings.TrimSpace(line.text) != "" {
		return false
	}
	skips := optionalInput(f, g.kept) && slices.ContainsFunc(g.fields, func(o protocol.LoginInput) bool { return !optionalInput(o, g.kept) })
	return !skips
}

const maxInputValue = 1 << 20

func documentField(f protocol.LoginInput) bool { return f.Name == "service_account" }

func hiddenField(f protocol.LoginInput) bool { return f.Secret || documentField(f) }

type inputValue struct {
	document bool
	text     strings.Builder
	open     bool
	depth    int
	inString bool
	escaped  bool
}

func newInputValue(f protocol.LoginInput) *inputValue {
	return &inputValue{document: documentField(f)}
}

func (v *inputValue) add(r lineRead) (string, bool, error) {
	size := len(r.text)
	if v.open {
		size += v.text.Len() + 1
	}
	if r.tooLong || size > maxInputValue {
		return "", false, usageError{fmt.Sprintf("a value is over the %d KiB a sign-in takes", maxInputValue>>10)}
	}
	if !v.open {
		if !v.document || !strings.HasPrefix(strings.TrimSpace(r.text), "{") {
			return r.text, true, nil
		}
		v.open = true
	} else {
		v.text.WriteByte('\n')
	}
	v.text.WriteString(r.text)
	if !v.closes(r.text) {
		return "", false, nil
	}
	s := v.text.String()
	if !json.Valid([]byte(s)) {
		return "", false, usageError{"the value is not a valid JSON document"}
	}
	return s, true, nil
}

func (v *inputValue) closes(line string) bool {
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case v.escaped:
			v.escaped = false
		case v.inString:
			if c == '\\' {
				v.escaped = true
			} else if c == '"' {
				v.inString = false
			}
		case c == '"':
			v.inString = true
		case c == '{' || c == '[':
			v.depth++
		case c == '}' || c == ']':
			v.depth--
			if v.depth == 0 {
				return true
			}
		}
	}
	return false
}

func (g *promptInput) take(r lineRead) (bool, error) {
	f := g.next()
	if f == nil {
		return false, nil
	}
	if g.waitsPast(*f, r) {
		if !hiddenField(*f) {
			delete(g.asked, f.Name)
		}
		return false, nil
	}
	if g.value == nil {
		g.value = newInputValue(*f)
	}
	v, complete, err := g.value.add(r)
	if err != nil || !complete {
		return false, err
	}
	g.value = nil
	g.done[f.Name] = true
	if v != "" || !optionalInput(*f, g.kept) {
		g.got[f.Name] = v
	}
	return true, nil
}

func (g *promptInput) endOfInput(x *invocation, login string) error {
	f := g.next()
	if g.kind != protocol.PromptInput {
		g.eof = true
		return nil
	}
	if g.value != nil && f != nil {
		return x.cancelLogin(login, usageError{fmt.Sprintf("%s is not a complete JSON document, and standard input ended before its end", fieldName(*f))})
	}
	for _, f := range g.fields {
		if g.done[f.Name] || optionalInput(f, g.kept) {
			continue
		}
		return x.cancelLogin(login, usageError{fmt.Sprintf("the sign-in needs %s and standard input has no more lines: %s", fieldName(f), inputHint(f))})
	}
	for _, f := range g.fields {
		g.done[f.Name] = true
	}
	return nil
}

func (x *invocation) sendInput(ctx context.Context, id string, input map[string]string) error {
	_, err := x.client.Call(ctx, http.MethodPost, "/logins/"+url.PathEscape(id)+"/input", nil, management.LoginInputRequest{Input: input}, nil)
	return err
}

func loginRetryable(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var ae *management.APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return false
		}
	}
	return true
}

func (x *invocation) readLogin(ctx context.Context, id string) (management.Login, []byte, error) {
	var reply management.LoginReply
	body, err := x.client.Call(ctx, http.MethodGet, "/logins/"+url.PathEscape(id), nil, nil, &reply)
	if err != nil {
		return management.Login{}, nil, err
	}
	return reply.Login, body, nil
}

func (x *invocation) writeBody(body []byte) error {
	if _, err := x.stdout.Write(body); err != nil {
		return err
	}
	if !strings.HasSuffix(string(body), "\n") {
		x.printf("\n")
	}
	return nil
}

func onlyHereFlag(fs *flag.FlagSet, o *opts) {
	fs.BoolVar(&o.onlyHere, "only-here", false, "on a linked computer: keep the account here, off your home")
}

func updateExistingFlag(fs *flag.FlagSet, o *opts) {
	fs.BoolVar(&o.updateExisting, "update-existing", false, "when the sign-in is for an account pluxy already has, put it on that account instead of adding none")
}

func (x *invocation) sameAccount(l management.Login) (management.Login, []byte, error) {
	if !x.opts.updateExisting {
		return l, nil, &management.APIError{Status: http.StatusConflict, Code: cred.CodeSameAccount, Message: fmt.Sprintf(
			"the sign-in is for account %s, which pluxy already has, so no account was added; to put the new sign-in on that account, run: %s --update-existing",
			l.SameAs, x.finishCommand(l, false))}
	}
	var reply management.LoginReply
	body, err := x.client.Call(x.ctx, http.MethodPost, "/logins/"+url.PathEscape(l.ID)+"/update-account", nil, nil, &reply)
	if err != nil {
		return l, nil, err
	}
	return reply.Login, body, nil
}

func (x *invocation) loginEnded(l management.Login, body []byte, done string) error {
	if l.State == management.LoginFailed && l.Error != nil && l.Error.Code == cred.CodeSameAccount {
		if l.SameAs == "" {
			return &management.APIError{Status: http.StatusConflict, Code: cred.CodeSameAccount, Message: l.Error.Message}
		}
		var err error
		if l, body, err = x.sameAccount(l); err != nil {
			return err
		}
		done = signedInAgain
	}
	if x.json {
		if err := x.writeBody(body); err != nil {
			return err
		}
	}
	switch l.State {
	case management.LoginDone:
		if !x.json {
			if s := x.screen(); s.drawn() {
				x.put(s, toned(good, "✓ ").say(strong, cmpOr(l.Name, l.Account)).say(plainTone, " "+done+"."))
			} else {
				x.printf("account %s %s\n", x.cell(accountShown(l.Account, l.Name)), done)
			}
			if l.MoveCancelled {
				x.printf("%s\n", moveCancelled)
			}
			if l.ToHome {
				x.printf("it goes to your home by itself, which lends it to this computer and your others (--only-here keeps an account on this computer)\n")
			}
		}
		return nil
	case management.LoginCancelled:
		return errors.New("the sign-in was cancelled")
	}
	reason := ""
	if l.Error != nil && l.Error.Message != "" {
		reason = l.Error.Message
	}
	if reason == "" {
		return fmt.Errorf("the sign-in failed (%s)", l.State)
	}
	return fmt.Errorf("the sign-in failed: %s", reason)
}

func (x *invocation) cancelLogin(id string, err error) error {
	if x.restoreEcho != nil {
		x.restoreEcho()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(x.ctx), 5*time.Second)
	defer cancel()
	if _, cerr := x.client.Call(ctx, http.MethodDelete, "/logins/"+url.PathEscape(id), nil, nil, nil); cerr != nil {
		return fmt.Errorf("%w (the sign-in was not cancelled in core: %v)", err, cerr)
	}
	return err
}

func (x *invocation) loginPrompt(l management.Login, pasteHow string) {
	p := l.Prompt
	if p == nil {
		return
	}
	if p.Message != "" {
		if screenOf(x.stderr, x.getenv).drawn() {
			for _, l := range strings.Split(strings.TrimRight(p.Message, "\n"), "\n") {
				x.eprintf("%s\n", x.errCell(l))
			}
		} else if stderrIsTerminal(x.stderr) {
			_ = writeEscaped(x.stderr, []byte(p.Message+"\n"))
		} else {
			x.eprintf("%s\n", p.Message)
		}
	}
	if p.Kind == protocol.PromptDevice && p.UserCode != "" {
		x.eprintf("code: %s\n", x.errCell(p.UserCode))
	}
	if u := promptURL(p); u != "" {
		x.eprintf("open: %s\n", x.errCell(u))
	}
	if p.Kind == protocol.PromptBrowser && len(p.Inputs) > 0 && l.FromThisComputer && x.prompts() && x.overSSH() {
		x.eprintf("Open it in the browser of the computer you sit at. The page you end on will not load there: copy its whole address from the address bar and paste it here.\n")
	}
	if p.Kind == protocol.PromptBrowser && len(p.Inputs) > 0 && !l.FromThisComputer && pasteHow != "" {
		x.eprintf("pluxy runs on another computer, so the page your browser ends on after you sign in will not load. Copy that page's whole address from the address bar %s\n", x.errCell(pasteHow))
	}
}

func promptKey(p *protocol.Prompt) string {
	if p == nil {
		return ""
	}
	b, _ := json.Marshal(p)
	return string(b)
}

func promptURL(p *protocol.Prompt) string {
	if p.Kind == protocol.PromptDevice {
		if p.VerificationURIComplete != "" {
			return p.VerificationURIComplete
		}
		return p.VerificationURI
	}
	return p.URL
}

func (x *invocation) startInputs(fields []protocol.LoginInput, in signInInputs, lines *lineReader) (map[string]string, bool, error) {
	out := map[string]string{}
	ended := false
	read := 0
	for _, f := range fields {
		if v, ok := in.vals[f.Name]; ok {
			if f.Secret {
				return nil, false, secretInInput(f)
			}
			out[f.Name] = v
			delete(in.vals, f.Name)
			continue
		}
		if in.skipOptional && f.Optional {
			continue
		}
		if err := x.asks(f); err != nil {
			return nil, false, err
		}
		if ended {
			if optionalInput(f, in.kept) {
				continue
			}
			return nil, false, x.missingInputs(fields, in, f, read)
		}
		if err := lines.field(&f); err != nil {
			return nil, false, err
		}
		if x.prompts() {
			x.askField(f)
		}
		value := newInputValue(f)
		var text string
		for {
			r, err := lines.next(x.ctx)
			if err != nil {
				return nil, false, err
			}
			if !r.ok {
				if lines.hidden() || x.prompts() {
					x.eprintf("\n")
				}
				lines.show()
				ended = true
				if value.open {
					return nil, false, usageError{fmt.Sprintf("%s is not a complete JSON document, and standard input ended before its end", fieldName(f))}
				}
				if optionalInput(f, in.kept) {
					break
				}
				return nil, false, x.missingInputs(fields, in, f, read)
			}
			read++
			var complete bool
			if text, complete, err = value.add(r); err != nil {
				return nil, false, err
			}
			if complete {
				if lines.hidden() {
					x.eprintf("\n")
				}
				break
			}
		}
		if text != "" || !optionalInput(f, in.kept) {
			out[f.Name] = text
		}
	}
	lines.show()
	return out, ended, nil
}

func (x *invocation) missingInputs(fields []protocol.LoginInput, in signInInputs, first protocol.LoginInput, read int) error {
	var missing, order []string
	secret, flagOK := false, false
	started := false
	for _, f := range fields {
		if _, ok := x.opts.input.values[f.Name]; ok || in.skipOptional && f.Optional {
			continue
		}
		name := fieldName(f)
		if optionalInput(f, in.kept) {
			name += " (optional)"
		}
		order = append(order, name)
		if f.Name == first.Name {
			started = true
		}
		if started && !optionalInput(f, in.kept) {
			missing = append(missing, fieldName(f))
			if f.Secret {
				secret = true
			} else {
				flagOK = true
			}
		}
	}
	taken := "no line"
	switch {
	case read == 1:
		taken = "1 line"
	case read > 1:
		taken = fmt.Sprintf("%d lines", read)
	}
	msg := fmt.Sprintf("the sign-in needs %s: standard input gave %s, and it reads one line for each value, in this order: %s", strings.Join(missing, ", "), taken, strings.Join(order, ", "))
	if secret {
		msg += " (a secret is never taken from a flag)"
	}
	if flagOK {
		msg += "; a value that is not secret can be given with --input name=<value> instead, which leaves its line out"
	}
	return usageError{msg}
}

func fieldName(f protocol.LoginInput) string {
	if f.Label != "" {
		return f.Label
	}
	return f.Name
}

func (x *invocation) askField(f protocol.LoginInput) {
	name := fieldName(f)
	if screenOf(x.stderr, x.getenv).drawn() {
		short, help := promptWords(name)
		if help != "" {
			x.eprintf("%s\n", x.errCell(help))
		}
		name = short
	}
	x.eprintf("%s: ", x.errCell(name))
}

func promptWords(label string) (short, help string) {
	short, help, _ = strings.Cut(label, ". ")
	return strings.TrimSuffix(short, "."), help
}

func inputHint(f protocol.LoginInput) string {
	if f.Secret {
		return "write it on standard input, one line for each value the sign-in asks for (it is secret, so no flag takes it)"
	}
	return fmt.Sprintf("give it with --input %s=<value>, or on standard input, one line for each value the sign-in asks for", f.Name)
}

type lineReader struct {
	src      *bufio.Reader
	term     *os.File
	lines    chan lineRead
	done     chan struct{}
	started  sync.Once
	closed   sync.Once
	restore  func() error
	stderr   io.Writer
	finished chan struct{}
}

type lineRead struct {
	text    string
	ok      bool
	tooLong bool
}

const typedAhead = 16

func newLineReader(r io.Reader, term *os.File, stderr io.Writer) *lineReader {
	return &lineReader{src: bufio.NewReaderSize(r, 64<<10), term: term, stderr: stderr,
		lines: make(chan lineRead, typedAhead), done: make(chan struct{}), finished: make(chan struct{})}
}

func (l *lineReader) start() { l.started.Do(func() { go l.read() }) }

func (l *lineReader) read() {
	defer close(l.finished)
	defer close(l.lines)
	for {
		text, tooLong, err := readBoundedLine(l.src)
		if err != nil && text == "" && !tooLong {
			return
		}
		select {
		case l.lines <- lineRead{text: text, ok: true, tooLong: tooLong}:
		case <-l.done:
			return
		}
		if tooLong || err != nil {
			return
		}
	}
}

func readBoundedLine(src *bufio.Reader) (string, bool, error) {
	var line []byte
	for {
		part, err := src.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > maxInputValue+len("\r\n") {
			return "", true, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return strings.TrimRight(string(line), "\r\n"), false, err
	}
}

var setNoEcho = terminalNoEcho

func (l *lineReader) field(f *protocol.LoginInput) error {
	if f == nil || !hiddenField(*f) {
		l.show()
		return nil
	}
	return l.hide(fieldName(*f), inputHint(*f))
}

func (l *lineReader) hide(name, hint string) error {
	if l.restore == nil && l.term != nil {
		restore, err := setNoEcho(l.term)
		if err != nil {
			return usageError{fmt.Sprintf("could not hide what you type (%v), so pluxy will not read %s from the terminal: %s", err, name, hint)}
		}
		l.restore = restore
	}
	return nil
}

func (l *lineReader) show() {
	if l.restore == nil {
		return
	}
	restore := l.restore
	l.restore = nil
	if err := restore(); err != nil && l.stderr != nil {
		fmt.Fprintf(l.stderr, "pluxy: echo may still be off on this terminal (%v): %s\n", err, echoBackHint())
	}
}

func echoBackHint() string {
	if runtime.GOOS == "windows" {
		return "close this console window to get it back"
	}
	return "run stty echo to get it back, or close this terminal"
}

func (l *lineReader) hidden() bool { return l.restore != nil }

func (l *lineReader) dropTyped() {
	if l.term == nil {
		return
	}
	for {
		select {
		case _, open := <-l.lines:
			if !open {
				return
			}
		default:
			return
		}
	}
}

func (l *lineReader) close() {
	l.closed.Do(func() {
		close(l.done)
		l.show()
	})
}

func (l *lineReader) next(ctx context.Context) (lineRead, error) {
	l.start()
	select {
	case <-ctx.Done():
		return lineRead{}, ctx.Err()
	case r := <-l.lines:
		return r, nil
	}
}

func runAccountRemove(x *invocation) error {
	return x.call(http.MethodDelete, accountPath(x.args[0]), nil, nil, nil, func() {
		x.printf("account %s removed\n", x.args[0])
	})
}

func runAccountRefresh(x *invocation) error {
	var r management.AccountReply
	return x.call(http.MethodPost, accountPath(x.args[0])+"/refresh", nil, nil, &r, func() {
		line := fmt.Sprintf("account %s refreshed", x.cell(accountShown(r.Account.ID, r.Account.Name)))
		if r.Account.ExpiresAt > 0 {
			line += ": its credential expires " + time.Unix(r.Account.ExpiresAt, 0).Local().Format(time.DateTime)
		}
		x.printf("%s\n", line)
	})
}

func runAccountMoveToHome(x *invocation) error {
	var r management.MoveToHomeReply
	return x.call(http.MethodPost, accountPath(x.args[0])+"/move-to-home", nil, nil, &r, func() {
		if r.AccountHere != "" && r.AccountHere != r.Account {
			x.printf("account %s moved to your home %s, which has it as %s; it is lent back to this pluxy as %s, since %s is another account here\n", x.args[0], r.Home.Name, r.Account, r.AccountHere, r.Account)
			return
		}
		x.printf("account %s moved to your home %s as %s; it is lent back to this pluxy\n", x.args[0], r.Home.Name, r.Account)
	})
}

func sourceShown(keyID, label, pkg string) string {
	if pkg != "" {
		return "package " + pkg
	}
	return accountShown(keyID, label)
}

func accountShown(id, name string) string {
	if name == "" || name == id {
		return id
	}
	return name + " (" + id + ")"
}

type namedAccount struct{ id, name, provider string }

func distinctNames(accounts []namedAccount) map[string]string {
	var unique []namedAccount
	at := map[string]int{}
	for _, a := range accounts {
		if i, ok := at[a.id]; ok {
			unique[i].name = cmpOr(unique[i].name, a.name)
			unique[i].provider = cmpOr(unique[i].provider, a.provider)
			continue
		}
		at[a.id] = len(unique)
		unique = append(unique, a)
	}
	names := map[string]int{}
	pairs := map[[2]string]int{}
	for _, a := range unique {
		name := cmpOr(a.name, a.id)
		names[name]++
		pairs[[2]string{name, a.provider}]++
	}
	labels := make(map[string]string, len(unique))
	for _, a := range unique {
		name := cmpOr(a.name, a.id)
		switch {
		case names[name] == 1:
			labels[a.id] = name
		case a.provider != "" && pairs[[2]string{name, a.provider}] == 1:
			labels[a.id] = name + " (" + a.provider + ")"
		default:
			labels[a.id] = accountShown(a.id, name)
		}
	}
	return labels
}

var accountSetJSON = map[string]bool{
	"disabled":         true,
	"only_here":        true,
	"label":            false,
	"add_tag":          false,
	"remove_tag":       false,
	"priority":         true,
	"weight":           true,
	"quota_only":       true,
	"spend_paid_usage": true,
	"only_for":         true,
	"not_for":          true,
	"disable_cooling":  true,
	"max_concurrency":  true,
	"request_retry":    true,
	"prefix":           false,
	"models":           true,
	"excluded_models":  true,
	"model_alias":      true,
	"proxy_url":        false,
	"headers":          true,
	"timeouts":         true,
	"settings":         true,
}

func runAccountSet(x *invocation) error {
	body := map[string]json.RawMessage{}
	wantAPIKey := false
	for _, pair := range x.args[1:] {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return usageError{fmt.Sprintf("%q is not name=value: write each change as name=value, such as label=work or disabled=true", pair)}
		}
		if name == "api_key" {
			if value != "-" {
				return usageError{"api_key is secret: write api_key=- to read the new key from standard input (never put it on the command line)"}
			}
			if wantAPIKey {
				return usageError{"api_key is given twice: give it once"}
			}
			wantAPIKey = true
			continue
		}
		jsonValue, known := accountSetJSON[name]
		if name == "name" {
			shown := value
			if strings.ContainsAny(value, " \t'\"") {
				shown = strconv.Quote(value)
			}
			return usageError{"an account's name is its label: write label=" + shown}
		}
		if !known {
			names := append(slices.Collect(maps.Keys(accountSetJSON)), "api_key")
			slices.Sort(names)
			return usageError{fmt.Sprintf("%q cannot be changed here: send any of %s", name, strings.Join(names, ", "))}
		}
		if name == "add_tag" || name == "remove_tag" {
			if len(x.args) != 2 {
				return usageError{"give add_tag or remove_tag on its own"}
			}
			body[name], _ = json.Marshal(value)
			continue
		}
		if name == "only_for" || name == "not_for" {
			body[name] = namesOrNull(value)
			continue
		}
		raw, err := setValue(name, value, jsonValue)
		if err != nil {
			return err
		}
		body[name] = raw
	}
	if wantAPIKey {
		defer x.lines().close()
		key, err := x.readSecretValue("api_key", "api_key=- reads a line from standard input, which had none")
		if err != nil {
			return err
		}
		b, err := json.Marshal(key)
		if err != nil {
			return err
		}
		body["api_key"] = b
	}
	var r management.AccountReply
	return x.call(http.MethodPatch, accountPath(x.args[0]), nil, body, &r, func() {
		x.printf("account %s changed\n", x.cell(accountShown(r.Account.ID, r.Account.Name)))
	})
}

func namesOrNull(value string) json.RawMessage {
	value = strings.TrimSpace(value)
	if value == "null" || strings.HasPrefix(value, "[") && json.Valid([]byte(value)) {
		return json.RawMessage(value)
	}
	names := []string{}
	for name := range strings.SplitSeq(value, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	raw, _ := json.Marshal(names)
	return raw
}

func (x *invocation) readSecretValue(name, missing string) (string, error) {
	if x.json && x.tty {
		return "", usageError{fmt.Sprintf("with --json nothing is asked on a terminal: write the value of %s on standard input", name)}
	}
	lines := x.lines()
	if err := lines.hide(name, "write it on standard input from a pipe or a file instead of this terminal"); err != nil {
		return "", err
	}
	if x.prompts() {
		x.eprintf("%s: ", x.errCell(name))
	}
	r, err := lines.next(x.ctx)
	if err != nil {
		return "", err
	}
	if lines.hidden() || x.prompts() {
		x.eprintf("\n")
	}
	lines.show()
	switch {
	case !r.ok:
		return "", usageError{missing}
	case r.tooLong:
		return "", usageError{fmt.Sprintf("the value of %s is longer than the %d bytes pluxy reads", name, maxInputValue)}
	case strings.TrimSpace(r.text) == "":
		return "", usageError{fmt.Sprintf("the line for %s was empty: give the new value on standard input", name)}
	}
	return r.text, nil
}

func setValue(name, value string, jsonValue bool) (json.RawMessage, error) {
	if value == "null" {
		return json.RawMessage("null"), nil
	}
	if !jsonValue {
		b, err := json.Marshal(value)
		return b, err
	}
	if !json.Valid([]byte(value)) {
		return nil, usageError{fmt.Sprintf("%s takes a JSON value, such as 5, true, [\"m\"], {...} or null", name)}
	}
	return json.RawMessage(value), nil
}

const maxImportFile = 1 << 20

func runAccountImport(x *invocation) error {
	path := x.args[0]
	var raw []byte
	var name string
	var err error
	if path == "-" {
		raw, err = bounded.ReadAll(x.stdin, maxImportFile)
	} else {
		var st os.FileInfo
		if st, err = os.Stat(path); err != nil {
			return missingFile(err, path, "a credential file: a Google service account key or a CLIProxyAPI credential file")
		}
		if !st.Mode().IsRegular() {
			return usageError{fmt.Sprintf("%s is not a regular file: give it a credential file", path)}
		}
		if st.Size() > maxImportFile {
			return fmt.Errorf("%s is larger than the 1 MiB core reads", path)
		}
		var f *os.File
		if f, err = private.Open(path); err != nil {
			return err
		}
		defer f.Close()
		raw, err = bounded.ReadAll(f, maxImportFile)
		name = filepath.Base(path)
	}
	if errors.Is(err, bounded.ErrTooLarge) {
		return fmt.Errorf("%s is larger than the 1 MiB core reads", dash(path))
	}
	if err != nil {
		return err
	}
	fields := map[string]string{}
	if x.opts.onlyHere {
		fields["only_here"] = "true"
	}
	if serviceAccountKey(raw) {
		if x.opts.location != "" {
			fields["location"] = x.opts.location
		}
		form, err := management.NewMultipartBody("file", "service-account.json", raw, fields)
		if err != nil {
			return err
		}
		var r management.VertexImportReply
		body, err := x.client.CallForm(x.ctx, http.MethodPost, "/vertex/import", nil, form, &r)
		if err != nil {
			return err
		}
		if x.json {
			return x.writeBody(body)
		}
		line := fmt.Sprintf("account %s imported: project %s, location %s", x.cell(r.Account), x.cell(r.ProjectID), x.cell(r.Location))
		if r.Email != "" {
			line += ", " + x.cell(r.Email)
		}
		x.printf("%s\n", line)
		return nil
	}
	if x.opts.location != "" {
		return usageError{"--location is only for Google service account keys (Vertex)"}
	}
	if codexSignIn(raw) {
		form, err := management.NewMultipartBody("file", "auth.json", raw, fields)
		if err != nil {
			return err
		}
		var r struct {
			Account       string `json:"account"`
			Email         string `json:"email"`
			MoveCancelled bool   `json:"move_cancelled"`
		}
		body, err := x.client.CallForm(x.ctx, http.MethodPost, "/codex/import", nil, form, &r)
		if err != nil {
			return err
		}
		if x.json {
			return x.writeBody(body)
		}
		x.printf("account %s imported: %s; Codex keeps its own copy, so sign out of Codex or point it at pluxy\n", x.cell(r.Account), x.cell(dash(r.Email)))
		if r.MoveCancelled {
			x.printf("%s\n", moveCancelled)
		}
		return nil
	}
	if path == "-" {
		return usageError{"standard input holds no service account key (a JSON object with a private_key and a project_id); a credential file read from standard input has no name, and its name gives the account's ID"}
	}
	if !strings.HasSuffix(strings.ToLower(name), ".json") || len(name) <= len(".json") {
		return usageError{fmt.Sprintf("%s is not a .json credential file: its name gives the account's ID", path)}
	}
	var r management.AuthImportReply
	return x.call(http.MethodPost, "/accounts/import", nil, management.AuthImportRequest{Name: name, Content: string(raw), OnlyHere: x.opts.onlyHere}, &r, func() {
		if len(r.Imported) == 0 && len(r.Skipped) == 0 {
			x.printf("no account imported\n")
		}
		if len(r.Imported) > 0 {
			rows := [][]string{{"ACCOUNT", "EXTENSION", "LEFT OUT"}}
			for _, a := range r.Imported {
				left := "-"
				if len(a.Ignored) > 0 {
					left = strings.Join(a.Ignored, ", ")
				}
				rows = append(rows, []string{a.ID, dash(a.Extension), left})
			}
			x.table(rows)
		}
		for _, why := range r.Skipped {
			x.printf("skipped: %s\n", x.cell(why))
		}
	})
}

const moveCancelled = "its pending move to your home was cancelled: this pluxy keeps the new sign-in and refreshes it"

func codexSignIn(raw []byte) bool {
	var f struct {
		AuthMode *string         `json:"auth_mode"`
		Tokens   json.RawMessage `json:"tokens"`
		Type     string          `json:"type"`
	}
	return json.Unmarshal(raw, &f) == nil && f.Type == "" && (f.AuthMode != nil || len(f.Tokens) > 0 && string(f.Tokens) != "null")
}

func serviceAccountKey(raw []byte) bool {
	var key struct {
		PrivateKey string `json:"private_key"`
		ProjectID  string `json:"project_id"`
	}
	if json.Unmarshal(raw, &key) != nil {
		return false
	}
	return strings.TrimSpace(key.PrivateKey) != "" && strings.TrimSpace(key.ProjectID) != ""
}

func runAccountQuota(x *invocation) error {
	var q url.Values
	if x.opts.maxAge != "" {
		q = url.Values{"max_age": {x.opts.maxAge}}
	}
	var r management.QuotaReply
	err := x.call(http.MethodGet, accountPath(x.args[0])+"/quota", q, nil, &r, func() {
		if !x.draw(func(width int) []line { return x.around(true, false).quotaLines(x.args[0], r, width) }) {
			printQuota(x, r)
		}
	})
	var ae *management.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusUnprocessableEntity && ae.Code == "unsupported" {
		if x.json {
			body, merr := json.Marshal(map[string]any{"quota": nil, "message": ae.Message})
			if merr != nil {
				return merr
			}
			_, werr := x.stdout.Write(append(body, '\n'))
			return werr
		}
		x.printf("no usage to report: %s\n", x.cell(ae.Message))
		return nil
	}
	return err
}

func runAccountQuotaHistory(x *invocation) error {
	q := url.Values{}
	if x.opts.since != "" {
		q.Set("since", x.opts.since)
	}
	if x.opts.until != "" {
		q.Set("until", x.opts.until)
	}
	var r management.QuotaHistoryReply
	return x.call(http.MethodGet, accountPath(x.args[0])+"/quota/history", q, nil, &r, func() {
		if len(r.Readings) == 0 {
			x.printf("no quota readings kept\n")
			return
		}
		rows := [][]string{{"READ", "FROM", "LEFT"}}
		for _, k := range r.Readings {
			rows = append(rows, []string{k.FetchedAt.Local().Format(time.DateTime), dash(k.Source), quotaWindows(k.Quota)})
		}
		x.table(rows)
	})
}

func printQuota(x *invocation, r management.QuotaReply) {
	q := r.Quota
	if q == nil {
		x.printf("no quota reported\n")
		return
	}
	if q.Plan != "" {
		x.printf("plan: %s\n", x.cell(q.Plan))
	}
	if q.PlanEndsAt > 0 {
		x.printf("subscription ends: %s\n", time.Unix(q.PlanEndsAt, 0).Local().Format("2006-01-02 15:04"))
	}
	if !r.FetchedAt.IsZero() {
		x.printf("fetched: %s\n", r.FetchedAt.Local().Format(time.DateTime))
	}
	limits := q.Limits
	if len(q.Resets) > 0 {
		x.printf("resets:\n")
		for _, r := range q.Resets {
			x.printf("  %s\n", x.cell(resetLine(r)))
		}
	}
	if len(limits) == 0 {
		x.printf("no usage limits reported\n")
		return
	}
	rows := [][]string{{"LIMIT", "USED", "LEFT", "RESETS", "WINDOW"}}
	for _, l := range limits {
		rows = append(rows, []string{quotaLabel(l), quotaAmount(l), quotaLeft(l), quotaReset(l), quotaWindow(l)})
	}
	x.printf("\n")
	x.table(rows)
	for _, l := range limits {
		if l.Note != "" {
			x.printf("%s: %s\n", x.cell(quotaLabel(l)), x.cell(l.Note))
		}
	}
}

func resetName(r protocol.QuotaReset) string { return cmpOr(r.Label, r.ID) }

func resetLine(r protocol.QuotaReset) string {
	parts := []string{resetName(r), r.ID}
	if r.Left > 0 {
		parts = append(parts, fmt.Sprintf("%d left", r.Left))
	}
	if r.ExpiresAt > 0 {
		parts = append(parts, "expires "+time.Unix(r.ExpiresAt, 0).Local().Format("2006-01-02 15:04"))
	}
	if !r.Usable {
		parts = append(parts, "not usable: "+cmpOr(r.Reason, "no reason given"))
	}
	return strings.Join(parts, ", ")
}

func quotaCell(r *management.QuotaReply) string {
	if r == nil || r.Quota == nil {
		return "-"
	}
	now := time.Now().Unix()
	var plain, grouped []protocol.QuotaLimit
	for _, l := range r.Quota.Limits {
		if l.Feature || l.Paid || (l.ResetsAt != 0 && l.ResetsAt <= now) {
			continue
		}
		if _, ok := accountview.LeftPercent(l); !ok {
			continue
		}
		if len(l.Models) > 0 {
			grouped = append(grouped, l)
		} else {
			plain = append(plain, l)
		}
	}
	candidates := plain
	if len(candidates) == 0 {
		candidates = grouped
	}
	var tightest *protocol.QuotaLimit
	var tightestLeft int
	for i := range candidates {
		l := &candidates[i]
		left, ok := accountview.LeftPercent(*l)
		if !ok {
			continue
		}
		if tightest == nil || left < tightestLeft {
			tightest = l
			tightestLeft = left
		}
	}
	if tightest == nil {
		return "-"
	}
	return fmt.Sprintf("%d%% left (%s)", tightestLeft, quotaLabel(*tightest))
}

func quotaWindows(q *protocol.Quota) string {
	var parts []string
	if q != nil {
		for _, l := range q.Limits {
			if !l.Feature {
				if left, ok := accountview.LeftPercent(l); ok {
					parts = append(parts, fmt.Sprintf("%s %d%% left", quotaLabel(l), left))
				}
			}
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}

func quotaLabel(l protocol.QuotaLimit) string {
	if l.Label != "" {
		return l.Label
	}
	return dash(l.ID)
}

func quotaLeft(l protocol.QuotaLimit) string {
	left, ok := accountview.LeftPercent(l)
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%d%% left", left)
}

func quotaAmount(l protocol.QuotaLimit) string {
	var parts []string
	unit := strings.ToLower(strings.TrimSpace(l.Unit))
	amount := func(v float64) string {
		if unit == "usd" {
			return usd(v)
		}
		return comma(v)
	}
	suffix := ""
	if unit != "" && unit != "usd" {
		suffix = " " + l.Unit
	}
	switch {
	case l.Unlimited:
		parts = append(parts, "unlimited")
	case l.Used != nil && l.Limit != nil:
		parts = append(parts, amount(*l.Used)+" / "+amount(*l.Limit)+suffix)
	case l.Used != nil:
		parts = append(parts, amount(*l.Used)+suffix+" used")
	case l.Limit != nil:
		parts = append(parts, "limit "+amount(*l.Limit)+suffix)
	}
	if l.Remaining != nil {
		parts = append(parts, amount(*l.Remaining)+suffix+" left")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, " · ")
}

func quotaReset(l protocol.QuotaLimit) string {
	if l.ResetsAt == 0 {
		return "-"
	}
	at := time.Unix(l.ResetsAt, 0).Local()
	return at.Format("2006-01-02 15:04") + " (in " + humanSpan(time.Until(at)) + ")"
}

func quotaWindow(l protocol.QuotaLimit) string {
	if l.WindowSeconds <= 0 {
		return "-"
	}
	return humanSpan(time.Duration(l.WindowSeconds) * time.Second)
}

func humanSpan(d time.Duration) string {
	seconds := int64(math.Ceil(max(d, 0).Seconds()))
	if seconds < 60 {
		return plural(seconds, "second")
	}
	minutes := ceilDiv(seconds, 60)
	if minutes < 60 {
		return plural(minutes, "minute")
	}
	if minutes < 24*60 {
		return twoUnits(minutes/60, "hour", minutes%60, "minute")
	}
	hours := ceilDiv(seconds, 3600)
	return twoUnits(hours/24, "day", hours%24, "hour")
}

func ceilDiv(n, d int64) int64 {
	return (n + d - 1) / d
}

func twoUnits(n int64, unit string, rest int64, restUnit string) string {
	if rest == 0 {
		return plural(n, unit)
	}
	return plural(n, unit) + " " + plural(rest, restUnit)
}

func plural(n int64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.FormatInt(n, 10) + " " + unit + "s"
}

func comma(v float64) string {
	if v == math.Trunc(v) {
		return groupThousands(strconv.FormatFloat(v, 'f', 0, 64))
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	whole, frac, _ := strings.Cut(s, ".")
	return groupThousands(whole) + "." + frac
}

func groupThousands(whole string) string {
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	var b strings.Builder
	for i := range len(whole) {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(whole[i])
	}
	return sign + b.String()
}

func accountPath(id string) string { return "/accounts/" + url.PathEscape(id) }
