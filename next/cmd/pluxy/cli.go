package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode/utf16"

	"github.com/stdotwork/pluxy/next/internal/buildinfo"
	"github.com/stdotwork/pluxy/next/internal/core"
	"github.com/stdotwork/pluxy/next/internal/home"
	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/routers"
	"github.com/stdotwork/pluxy/next/internal/rules"
	"github.com/stdotwork/pluxy/next/internal/service"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	exitOK          = 0
	exitFailed      = 1
	exitUsage       = 2
	exitUnreachable = 3
	exitRefused     = 4
	exitNotFound    = 5
	exitChange      = 6
	exitWaiting     = 7
)

type command struct {
	words         string
	args          []string
	optional      bool
	more          bool
	routes        []string
	summary       string
	readOnly      bool
	local         bool
	noCore        bool
	alone         bool
	startsCore    bool
	flags         func(fs *flag.FlagSet, o *opts)
	verbatimAfter int
	run           func(x *invocation) error
}

type opts struct {
	model, version, registry                       string
	since, until, by, account, provider, clientKey string
	after, before, failed                          string
	limit                                          int
	yes                                            bool
	picks                                          stringSliceFlag
	keyID                                          string
	id                                             string
	authDir                                        string
	dryRun                                         bool
	method                                         string
	input                                          inputFlag
	noWait                                         bool
	loginProxy                                     string
	keepProxy                                      bool
	showKey                                        bool
	replace                                        bool
	unverified                                     bool
	sha256                                         digestFlag
	eventTypes                                     eventTypesFlag
	kind, sdk                                      string
	format                                         string
	check                                          bool
	updateCheck                                    optionalBool
	start, cpa                                     string
	tools                                          stringSliceFlag
	linkFor                                        time.Duration
	linkName                                       string
}

func installSourceFlags(fs *flag.FlagSet, o *opts) {
	fs.StringVar(&o.version, "version", "", "the `release` to install, such as 1.2.0 (default: the newest this core can run)")
	fs.StringVar(&o.registry, "registry", "", "the registry to install from (default: the first that has it)")
	fs.BoolVar(&o.replace, "replace", false, "replace the package when it is installed from another source, or with other files at the same version")
	consentFlags(fs, o, "install it even when no key core trusts vouches for it, without asking on a terminal (it runs as you and can read pluxy's keys and every account's sign-in)")
}

func consentFlags(fs *flag.FlagSet, o *opts, unverifiedHelp string) {
	fs.BoolVar(&o.unverified, "unverified", false, unverifiedHelp)
	fs.Var(&o.sha256, "sha256", "agree to install the unverified package whose `digest` (sha256, in hex) core showed in its consent text or gate, for agents and scripts that run without a terminal (may be repeated)")
}

type invocation struct {
	ctx         context.Context
	client      *management.Client
	args        []string
	opts        opts
	json        bool
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer
	tty         bool
	restoreEcho func()
	joinedLogin bool
	target      target
	configFlag  string
	getenv      func(string) string
	urlGiven    bool
	notRunning  error
	settingUp   bool
}

func (x *invocation) call(method, path string, q url.Values, in, out any, show func()) error {
	if x.json {
		body, err := x.client.Call(x.ctx, method, path, q, in, nil)
		if err != nil {
			return err
		}
		if out != nil {
			_ = json.Unmarshal(body, out)
		}
		if len(bytes.TrimSpace(body)) == 0 {
			_, err = io.WriteString(x.stdout, "{}\n")
			return err
		}
		_, err = x.stdout.Write(body)
		return err
	}
	if _, err := x.client.Call(x.ctx, method, path, q, in, out); err != nil {
		return err
	}
	if show != nil {
		show()
	}
	return nil
}

func writeEscaped(w io.Writer, b []byte) error {
	ew := &escapeWriter{w: w}
	if _, err := ew.Write(b); err != nil {
		return err
	}
	return ew.flush()
}

// a CR directly before an LF cannot overwrite anything
func writeEscapedText(w io.Writer, b []byte) error {
	return writeEscaped(w, bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
}

func (x *invocation) cell(s string) string {
	if stdoutIsTerminal(x.stdout) {
		return escapeTableCell(s)
	}
	return s
}

func (x *invocation) errCell(s string) string {
	if stderrIsTerminal(x.stderr) {
		return escapeTableCell(s)
	}
	return s
}

func stderrShows(stderr io.Writer) func(string) string {
	if stderrIsTerminal(stderr) {
		return escapeTableCell
	}
	return func(s string) string { return s }
}

func (x *invocation) table(rows [][]string) {
	terminal := stdoutIsTerminal(x.stdout)
	tw := tabwriter.NewWriter(x.stdout, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		if terminal {
			escaped := make([]string, len(r))
			for i, c := range r {
				escaped[i] = escapeTableCell(c)
			}
			r = escaped
		}
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	tw.Flush()
}

func (x *invocation) printf(format string, a ...any) { fmt.Fprintf(x.stdout, format, a...) }

func (x *invocation) eprintf(format string, a ...any) { fmt.Fprintf(x.stderr, format, a...) }

func (x *invocation) prompts() bool { return x.tty && !x.json }

func (x *invocation) asks(f protocol.LoginInput) error {
	if x.json && x.tty {
		return usageError{"with --json nothing is asked on a terminal: " + inputHint(f)}
	}
	return nil
}

func (x *invocation) terminal() *os.File {
	if !x.tty {
		return nil
	}
	switch in := x.stdin.(type) {
	case *os.File:
		return in
	case interface{ Terminal() *os.File }:
		return in.Terminal()
	}
	return nil
}

func requestAge(d time.Duration) string {
	return max(d, 0).Truncate(time.Second).String()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func accountPath(id string) string { return "/accounts/" + url.PathEscape(id) }

func init() {
	commands = append(commands, setupCommands()...)
	commands = append(commands, switchCommands()...)
	commands = append(commands, updateCommands()...)
}

var commands = []command{
	{words: "status", routes: []string{"GET /status"}, summary: "core's state: config versions, extensions, build",
		run: func(x *invocation) error {
			var s management.Status
			return x.call(http.MethodGet, "/status", nil, nil, &s, func() { printStatus(x, s) })
		}},
	{words: "reload", routes: []string{"POST /reload"}, summary: "reload the config file now",
		run: func(x *invocation) error {
			var s management.Status
			err := x.call(http.MethodPost, "/reload", nil, nil, &s, func() { x.printf("config revision %d is active\n", s.Active.Revision) })
			var ae *management.APIError
			if errors.As(err, &ae) && ae.Status == http.StatusUnprocessableEntity && json.Unmarshal(ae.Body, &s) == nil && s.Desired.Error != "" {
				ae.Message = "core refused the config: " + s.Desired.Error
			}
			return err
		}},
	{words: "requests", routes: []string{"GET /requests"}, summary: "the requests core is serving now, oldest first",
		run: func(x *invocation) error {
			var r management.RequestsReply
			return x.call(http.MethodGet, "/requests", nil, nil, &r, func() {
				now := time.Now()
				rows := [][]string{{"AGE", "MODEL", "ACCOUNT", "KEY", "ENDPOINT", "TRACE"}}
				for _, q := range r.Requests {
					rows = append(rows, []string{requestAge(now.Sub(q.StartedAt)), dash(q.Model), dash(accountShown(q.Account, q.AccountName)), dash(q.KeyID), q.Endpoint, q.ID})
				}
				x.table(rows)
			})
		}},
	eventsCommand,
	notificationsCommand,
	{words: "request cancel", args: []string{"trace"}, routes: []string{"POST /requests/{trace}/cancel"}, summary: "cancel a request core is serving, by its trace ID",
		run: func(x *invocation) error {
			var r management.RequestReply
			return x.call(http.MethodPost, management.RequestCancelPath(x.args[0]), nil, nil, &r, func() {
				x.printf("request %s cancelled\n", x.cell(r.Request.ID))
			})
		}},
	{words: "config show", routes: []string{"GET /config"}, summary: "the config file, with its secrets replaced by placeholders",
		run: func(x *invocation) error {
			var c management.Config
			return x.call(http.MethodGet, "/config", nil, nil, &c, func() {
				if stdoutIsTerminal(x.stdout) {
					_ = writeEscapedText(x.stdout, []byte(c.Content))
				} else {
					x.printf("%s", c.Content)
				}
				if !strings.HasSuffix(c.Content, "\n") {
					x.printf("\n")
				}
			})
		}},
	{words: "settings", routes: []string{"GET /settings"}, summary: "the basic and routing settings by name",
		run: func(x *invocation) error {
			var s management.Settings
			return x.call(http.MethodGet, "/settings", nil, nil, &s, func() { printFlat(x, s) })
		}},
	{words: "settings set", args: []string{"name=value"}, more: true, routes: []string{"PATCH /settings"},
		summary: "change settings by the names pluxy settings prints, such as observability.logs.logging-to-file=true; a value is read as JSON when it is JSON (true, 3, null, {...}), else as text",
		run:     runSettingsSet},
	{words: "key list", routes: []string{"GET /client-keys"}, summary: "the client keys, masked",
		run: func(x *invocation) error {
			var r management.ClientKeysReply
			return x.call(http.MethodGet, "/client-keys", nil, nil, &r, func() {
				rows := [][]string{{"ID", "KEY", "LABEL"}}
				for _, k := range r.Keys {
					rows = append(rows, []string{k.ID, k.Masked, dash(k.Label)})
				}
				x.table(rows)
			})
		}},
	{words: "key add", routes: []string{"POST /client-keys"}, summary: "add a new client key and print it",
		run: func(x *invocation) error {
			var r management.NewClientKeyReply
			return x.call(http.MethodPost, "/client-keys", nil, nil, &r, func() {
				x.printf("%s\n", r.Value)
				x.eprintf("pluxy key show %s prints it again.\n", r.Key.ID)
			})
		}},
	{words: "key show", args: []string{"id"}, routes: []string{"POST /client-keys/{id}/reveal"},
		summary: "print a client key, to point a tool at core with it",
		run: func(x *invocation) error {
			var r management.NewClientKeyReply
			return x.call(http.MethodPost, "/client-keys/"+url.PathEscape(x.args[0])+"/reveal", nil, nil, &r, func() {
				x.printf("%s\n", r.Value)
			})
		}},
	{words: "key remove", args: []string{"id"}, routes: []string{"DELETE /client-keys/{id}"}, summary: "remove a client key",
		run: func(x *invocation) error {
			return x.call(http.MethodDelete, "/client-keys/"+url.PathEscape(x.args[0]), nil, nil, nil, func() {
				x.printf("client key %s removed\n", x.args[0])
			})
		}},
	{words: "key management", local: true, summary: "where the management key the pluxy commands use comes from; --show-key prints it when they hold it",
		flags: showKeyFlag, run: runKeyManagement},
	{words: "key rotate-management", routes: []string{"POST /management-key/rotate/stage", "POST /management-key/rotate/commit", "GET /status"},
		summary: "replace the management key with a new one, of which pluxy keeps only a hash; --show-key prints it once",
		flags: func(fs *flag.FlagSet, o *opts) {
			showKeyFlag(fs, o)
			fs.BoolVar(&o.yes, "yes", false, "rotate without asking")
		},
		run: runKeyRotate},
	{words: "logs", routes: []string{"GET /logs"}, summary: "lines of core's log files",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.after, "after", "", "only lines after this time, in `unix-seconds` as a reply's latest-timestamp gives it")
			fs.IntVar(&o.limit, "limit", 0, "at most this many lines (default: core's, 1000)")
		},
		run: func(x *invocation) error {
			q := url.Values{}
			if x.opts.after != "" {
				q.Set("after", x.opts.after)
			}
			if x.opts.limit > 0 {
				q.Set("limit", strconv.Itoa(x.opts.limit))
			}
			var l management.LogLines
			return x.call(http.MethodGet, "/logs", q, nil, &l, func() {
				if !stdoutIsTerminal(x.stdout) {
					for _, line := range l.Lines {
						x.printf("%s\n", line)
					}
					return
				}
				w := &escapeWriter{w: x.stdout}
				for _, line := range l.Lines {
					fmt.Fprintf(w, "%s\n", line)
				}
				_ = w.flush()
			})
		}},
	logsErrorsCommand, logsRequestCommand, logsClearCommand,
	{words: "ext list", routes: []string{"GET /packages", "GET /packages/updates"}, summary: "installed extension packages and their state",
		run: func(x *invocation) error {
			var r management.PackagesReply
			return x.call(http.MethodGet, "/packages", nil, nil, &r, func() {
				defer x.printLastCheck()
				rows := [][]string{{"ID", "VERSION", "TITLE", "KINDS", "ENABLED", "STATE", "TRUST", "SOURCE"}}
				for _, p := range r.Packages {
					state := p.State
					if p.Error != "" {
						state += ": " + p.Error
					}
					if p.Revoked != "" {
						state += ": " + p.Revoked
					}
					if p.Trial {
						state += " (on trial until core stops)"
					}
					if p.RolledBack != nil {
						state += ": " + rolledBackText(p.RolledBack)
					}
					rows = append(rows, []string{p.ID, versionCell(p), dash(p.Title), dash(kindsText(p.Kinds, p.Contributions)), yesNo(p.Enabled), state, trustText(p.Installed), dash(p.From().String())})
				}
				x.table(rows)
			})
		}},
	{words: "ext available", routes: []string{"GET /registries"}, summary: "what each registry offers",
		run: func(x *invocation) error {
			var r management.RegistriesReply
			return x.call(http.MethodGet, "/registries", nil, nil, &r, func() {
				if len(r.Registries) == 0 {
					x.printf("This build has no extension registry.\nFrom next/ in the source tree, run: go run ./cmd/pluxy-pack -out <dir>\nThen put the bundled folder beside pluxy, or start core with -bundled <dir>/bundled/index.json.\n")
					return
				}
				rows := [][]string{availableHeader}
				for _, reg := range r.Registries {
					if reg.Error != "" {
						rows = append(rows, []string{reg.Name, "-", "-", "-", "-", "error: " + reg.Error})
					}
					for _, p := range reg.Packages {
						rows = append(rows, availableRow(reg.Name, p))
					}
				}
				x.table(rows)
			})
		}},
	{words: "ext install", args: []string{"source", "id"}, optional: true, routes: []string{"POST /packages", "POST /packages/upload"},
		summary: "install a package and enable it, from: a name in the configured registries (publisher/name[@version]); a registry URL and a name; github:owner/repo[@tag]; git+https://...[#ref]; a folder on core's machine; or a package file (.tar.gz), which is uploaded to core",
		flags:   installSourceFlags,
		run:     runExtInstall},
	{words: "ext try", args: []string{"source", "id"}, optional: true, routes: []string{"POST /packages", "POST /packages/upload"},
		summary: "install a package for this run of core only, from the same sources as ext install: it is gone when core stops, unless ext keep keeps it",
		flags:   installSourceFlags,
		run:     runExtTry},
	{words: "ext keep", args: []string{"id"}, routes: []string{"POST /packages/{publisher}/{name}/keep"},
		summary: "keep a package on trial: it stays installed when core stops",
		run:     runExtKeep},
	{words: "ext search", args: []string{"words"}, more: true, routes: []string{"GET /registries"},
		summary: "search every configured registry for packages whose ID, publisher, title or summary has every word",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.kind, "kind", "", "only packages that add this kind, such as provider or theme")
		},
		run: runExtSearch},
	{words: "ext new", args: []string{"folder"}, alone: true,
		summary: "write a new package into an empty folder, ready for ext dev: a provider, a hook, a router or a command (Go programs on pluxy's SDK), a theme or rules",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.kind, "kind", "", "what the package adds: "+strings.Join(newKindNames(), ", "))
			fs.StringVar(&o.id, "id", "", "the package's ID, publisher/name (default: local/ and the folder's name)")
			fs.StringVar(&o.sdk, "sdk", "", "pluxy's next folder, for a provider, hook, router or command to build against instead of this build's commit")
		},
		run: runExtNew},
	extCommandsCommand,
	extRunCommand,
	{words: "ext dev", args: []string{"folder"}, routes: []string{"POST /packages", "GET /events", "GET /packages", "DELETE /packages/{publisher}/{name}"},
		summary: "try a package folder in the core on this machine and reload it on each save: builds it first when it has a go.mod, shows its log lines, and removes it on Ctrl-C",
		run:     runExtDev},
	{words: "ext keys", routes: []string{"GET /trusted-keys"}, summary: "the keys core trusts to vouch for packages: a registry whose index one of them signed shows its packages as verified",
		run: func(x *invocation) error {
			var r management.TrustedKeysReply
			return x.call(http.MethodGet, "/trusted-keys", nil, nil, &r, func() {
				if len(r.Keys) == 0 {
					x.printf("Core trusts no keys yet. pluxy ext keys add <name> <key> adds one (pluxy-pack -keygen makes one).\n")
					return
				}
				rows := [][]string{{"NAME", "KEY ID", "KIND", "KEY"}}
				for _, k := range r.Keys {
					kind := "yours"
					if k.Official {
						kind = "pluxy's own"
					}
					rows = append(rows, []string{k.Name, k.KeyID, kind, k.Key})
				}
				x.table(rows)
			})
		}},
	{words: "ext keys add", args: []string{"name", "key"}, routes: []string{"POST /trusted-keys"},
		summary: "trust a key to vouch for packages: give the public key line pluxy-pack -keygen printed, or its .pub file",
		run:     runExtKeysAdd},
	{words: "ext keys remove", args: []string{"name"}, routes: []string{"DELETE /trusted-keys/{name}"}, summary: "stop trusting a key; packages already installed keep the trust they were installed with",
		run: func(x *invocation) error {
			return x.call(http.MethodDelete, "/trusted-keys/"+url.PathEscape(x.args[0]), nil, nil, nil, func() {
				x.printf("key %s removed\n", x.cell(x.args[0]))
			})
		}},
	packageVerb("enable", "start routing to an installed package"),
	packageVerb("disable", "stop routing to an installed package"),
	{words: "ext remove", args: []string{"id"}, routes: []string{"DELETE /packages/{publisher}/{name}"}, summary: "remove a package's files; its accounts stay",
		run: func(x *invocation) error {
			return x.call(http.MethodDelete, management.PackagePath(x.args[0]), nil, nil, nil, func() {
				x.printf("%s removed\n", x.args[0])
			})
		}},
	extSettingsCommand,
	{words: "account methods", routes: []string{"GET /login-methods"}, summary: "how each running extension can add an account: its sign-in methods and what each asks for",
		run: runAccountMethods},
	{words: "account add", args: []string{"provider"}, routes: []string{"POST /accounts", "GET /logins/{id}", "POST /logins/{id}/input", "DELETE /logins/{id}"},
		summary: "add an account by signing in, following the sign-in to its end and asking for what it needs",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.id, "id", "", "the account's ID (default: a new one, account- and 12 hex digits)")
			signInFlags(fs, o)
			fs.BoolVar(&o.keepProxy, "keep-proxy", false, "with --login-proxy: save that proxy as the account's proxy_url, so its requests keep using it")
		},
		run: runAccountAdd},
	{words: "account login", args: []string{"id"}, routes: []string{"POST /accounts/{id}/login"},
		summary: "sign in to an account again, following the sign-in as account add does",
		flags:   signInFlags,
		run:     runAccountLogin},
	{words: "account finish", args: []string{"sign-in"}, routes: []string{"GET /logins/{id}", "GET /accounts", "POST /logins/{id}/input", "DELETE /logins/{id}"},
		summary: "finish or check on a sign-in that is still running, such as one --no-wait left, following it as account add does",
		flags: func(fs *flag.FlagSet, o *opts) {
			signInValueFlag(fs, o)
			fs.BoolVar(&o.noWait, "no-wait", false, "send the values, read the sign-in once and stop, leaving it running in core")
		},
		run: runAccountFinish},
	{words: "account remove", args: []string{"id"}, routes: []string{"DELETE /accounts/{id}"}, summary: "remove an account and its credential",
		run: runAccountRemove},
	{words: "account refresh", args: []string{"id"}, routes: []string{"POST /accounts/{id}/refresh"}, summary: "renew an account's credential now",
		run: runAccountRefresh},
	{words: "account set", args: []string{"id", "name=value"}, more: true, routes: []string{"PATCH /accounts/{id}"},
		summary: "change an account: disabled (true or false), label (its name), priority, weight, quota_only (true: only show its quota), disable_cooling, max_concurrency, request_retry, prefix, models, excluded_models, model_alias, proxy_url, headers, timeouts or settings (null sets any but disabled back)",
		run:     runAccountSet},
	{words: "account import", args: []string{"file"}, routes: []string{"POST /accounts/import", "POST /vertex/import"},
		summary: "add an account from a credential file: a Google service account key (a JSON object with a private_key and a project_id) is imported as a Vertex account, any other file as a CLIProxyAPI credential file (- reads a service account key from standard input)",
		run:     runAccountImport},
	{words: "account list", routes: []string{"GET /accounts"}, summary: "every account and its state",
		run: func(x *invocation) error {
			var r management.AccountsReply
			return x.call(http.MethodGet, "/accounts", nil, nil, &r, func() {
				rows := [][]string{{"ID", "NAME", "PUBLIC ID", "EXTENSION", "SOURCE", "HEALTH", "QUOTA", "UNTIL", "WHY", "FIX"}}
				for _, a := range r.Accounts {
					health := dash(a.Health.State)
					if a.Health.Source == management.SourceUnverified {
						health += " (unverified)"
					}
					until := "-"
					switch {
					case a.Health.Until != nil:
						until = a.Health.Until.Local().Format(time.DateTime)
					case a.Health.NextCheck != nil:
						until = "tries again " + a.Health.NextCheck.Local().Format(time.DateTime)
					}
					rows = append(rows, []string{a.ID, cmp.Or(a.Name, a.Label, a.ID), a.PublicID, dash(a.Extension), a.Source, health, quotaCell(a.Quota), until,
						healthWhy(a.Health), healthFix(a.ID, a.Health.Action)})
				}
				x.table(rows)
			})
		}},
	routeCommand(),
	{words: "chain list", routes: []string{"GET /chains"}, summary: "the fallback chains",
		run: func(x *invocation) error {
			var r management.ChainsReply
			return x.call(http.MethodGet, "/chains", nil, nil, &r, func() {
				if len(r.Chains) == 0 {
					x.printf("no chains: each model is served by the accounts of one provider\n")
					return
				}
				rows := [][]string{{"NAME", "STEPS"}}
				for _, c := range r.Chains {
					rows = append(rows, []string{c.Name, chainText(c.Steps)})
				}
				x.table(rows)
			})
		}},
	{words: "chain set", args: []string{"name", "step"}, more: true, routes: []string{"PUT /chains/{name}"},
		summary: "set a model name's fallback chain; a step is model[@provider][:account,account] (a model with a colon in its name ends with @: llama3:8b@; what follows the last @ is a provider only when it is an extension ID, so claude-opus-4-7@20260416 is a model)",
		run: func(x *invocation) error {
			var steps []management.ChainStep
			for _, a := range x.args[1:] {
				s, err := parseStep(a)
				if err != nil {
					return err
				}
				steps = append(steps, s)
			}
			var r management.Chain
			return x.call(http.MethodPut, management.ChainPath(x.args[0]), nil, management.ChainRequest{Steps: steps}, &r, func() {
				x.printf("chain %s: %s\n", r.Name, chainText(r.Steps))
			})
		}},
	{words: "chain remove", args: []string{"name"}, routes: []string{"DELETE /chains/{name}"}, summary: "remove a fallback chain: the name goes back to one provider's accounts",
		run: func(x *invocation) error {
			return x.call(http.MethodDelete, management.ChainPath(x.args[0]), nil, nil, nil, func() {
				x.printf("chain %s removed\n", x.args[0])
			})
		}},
	accountSwitch("enable", false, "turn an account on"),
	accountSwitch("disable", true, "turn an account off"),
	{words: "account clear", args: []string{"id"}, routes: []string{"POST /accounts/{id}/cooldown/reset"}, summary: "forget what routing holds against an account",
		run: func(x *invocation) error {
			var r management.CooldownResetReply
			return x.call(http.MethodPost, accountPath(x.args[0])+"/cooldown/reset", nil, nil, &r, func() {
				x.printf("account %s: %d cooldowns cleared\n", accountShown(x.args[0], r.Account.Name), r.Cleared)
			})
		}},
	{words: "account test", args: []string{"id"}, routes: []string{"POST /accounts/{id}/test"}, summary: "send one small request through an account", readOnly: true,
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.model, "model", "", "the model to ask (default: one the account serves)")
		},
		run: func(x *invocation) error {
			var r management.TestReply
			err := x.call(http.MethodPost, accountPath(x.args[0])+"/test", nil, management.TestRequest{Model: x.opts.model}, &r, func() {
				res := r.Result
				if res.OK {
					x.printf("ok: %s answered in %d ms: %q\n", x.cell(cmpOr(res.Served, res.Model)), res.LatencyMS, res.Reply)
				}
			})
			if err == nil && !r.Result.OK {
				msg := "the test request failed"
				if r.Result.Error != nil {
					msg += ": " + r.Result.Error.Message
				}
				return errors.New(msg)
			}
			return err
		}},
	{words: "account quota", args: []string{"id"}, routes: []string{"GET /accounts/{id}/quota"}, summary: "an account's usage windows, as its provider reports them",
		run: runAccountQuota},
	{words: "account quota-history", args: []string{"id"}, routes: []string{"GET /accounts/{id}/quota/history"},
		summary: "the quota readings pluxy kept of an account, oldest first, without asking its provider",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.since, "since", "", "from this time (RFC 3339) or this long ago (such as 24h or 7d)")
			fs.StringVar(&o.until, "until", "", "up to this time (RFC 3339)")
		},
		run: runAccountQuotaHistory},
	{words: "account models", args: []string{"id"}, routes: []string{"GET /accounts/{id}/models"}, summary: "the models an account serves",
		run: func(x *invocation) error {
			var r management.AccountModelsReply
			return x.call(http.MethodGet, accountPath(x.args[0])+"/models", nil, nil, &r, func() {
				if r.From != "" {
					x.printf("from: %s\n", x.cell(r.From))
				}
				rows := [][]string{{"ID", "NAMES", "OWNED BY", "CONTEXT", "MAX OUTPUT", "EXCLUDED"}}
				for _, m := range r.Models {
					names := strings.Join(m.Names, ",")
					if names == "" {
						names = "-"
					}
					ctxLen := m.ContextLength
					if ctxLen == 0 {
						ctxLen = m.InputTokenLimit
					}
					maxOut := m.MaxCompletionTokens
					if maxOut == 0 {
						maxOut = m.OutputTokenLimit
					}
					ctxStr, outStr := "-", "-"
					if ctxLen > 0 {
						ctxStr = strconv.Itoa(ctxLen)
					}
					if maxOut > 0 {
						outStr = strconv.Itoa(maxOut)
					}
					rows = append(rows, []string{m.ID, names, dash(m.OwnedBy), ctxStr, outStr, yesNo(m.Excluded)})
				}
				x.table(rows)
			})
		}},
	{words: "model list", routes: []string{"GET /models"}, summary: "every model clients can ask for, and the accounts that serve it",
		run: func(x *invocation) error {
			var r management.ModelsReply
			return x.call(http.MethodGet, "/models", nil, nil, &r, func() {
				rows := [][]string{{"MODEL", "EXTENSION", "UPSTREAM", "CONTEXT", "MAX OUTPUT", "CAPABILITIES", "FROM", "ACCOUNTS"}}
				for _, m := range r.Models {
					ctxStr, outStr := "-", "-"
					if m.ContextLength > 0 {
						ctxStr = strconv.Itoa(m.ContextLength)
					}
					maxOut := m.MaxOutputTokens
					if maxOut == 0 {
						maxOut = m.MaxCompletionTokens
					}
					if maxOut > 0 {
						outStr = strconv.Itoa(maxOut)
					}
					rows = append(rows, []string{m.ID, dash(m.Extension), dash(m.Upstream), ctxStr, outStr, formatCapabilities(m.Capabilities), dash(m.From), dash(strings.Join(m.Accounts, ","))})
				}
				x.table(rows)
			})
		}},
	{words: "strategy list", routes: []string{"GET /routing/strategies"}, summary: "the routing strategies: core's own and those installed packages add",
		run: func(x *invocation) error {
			var r management.StrategiesReply
			return x.call(http.MethodGet, "/routing/strategies", nil, nil, &r, func() {
				rows := [][]string{{"STRATEGY", "TITLE", "FROM", "SELECTED", "ABOUT"}}
				for _, st := range r.Strategies {
					from := "core"
					if !st.BuiltIn {
						from = st.Package
					}
					rows = append(rows, []string{st.ID, x.cell(st.Title), from, yesNo(st.Selected), x.cell(st.Summary)})
				}
				x.table(rows)
				if r.InUse != r.Selected {
					x.printf("\n%s is not installed or turned off: requests are routed with %s until it is back\n", r.Selected, r.InUse)
				}
				x.printf("\nchange it with: pluxy settings set routing.strategy=<strategy>\n")
			})
		}},
	{words: "model refresh", routes: []string{"POST /models/refresh"}, summary: "ask providers for their model lists again now",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.account, "account", "", "refresh only this account (default: every account)")
		},
		run: func(x *invocation) error {
			var in any
			if x.opts.account != "" {
				in = management.RefreshModelsRequest{Account: x.opts.account}
			}
			var r management.RefreshModelsReply
			return x.call(http.MethodPost, "/models/refresh", nil, in, &r, func() {
				if len(r.Accounts) == 0 {
					x.printf("no accounts to refresh (%d models served)\n", len(r.Models))
					return
				}
				rows := [][]string{{"ACCOUNT", "MODELS", "STATUS"}}
				for _, a := range r.Accounts {
					status := "ok"
					if a.Error != "" {
						if a.Kept {
							status = "kept previous list: " + a.Error
						} else {
							status = "failed: " + a.Error
						}
					}
					rows = append(rows, []string{a.Account, strconv.Itoa(a.Models), status})
				}
				x.table(rows)
			})
		}},
	{words: "usage", routes: []string{"GET /usage"}, summary: "request and token totals, broken down by model, account, key or provider",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.since, "since", "", "from this time (RFC 3339) or this long ago (such as 24h or 7d)")
			fs.StringVar(&o.until, "until", "", "up to this time (RFC 3339)")
			fs.StringVar(&o.by, "by", "", "breakdown to show: model, account, key or provider (default: model)")
			fs.StringVar(&o.model, "model", "", "only this model")
			fs.StringVar(&o.account, "account", "", "only this account")
			fs.StringVar(&o.provider, "provider", "", "only this provider (extension)")
			fs.StringVar(&o.clientKey, "client-key", "", "only this client key ID")
		},
		run: func(x *invocation) error {
			q := url.Values{}
			for k, v := range map[string]string{
				"since":    x.opts.since,
				"until":    x.opts.until,
				"by":       x.opts.by,
				"model":    x.opts.model,
				"account":  x.opts.account,
				"provider": x.opts.provider,
				"key":      x.opts.clientKey,
			} {
				if v != "" {
					q.Set(k, v)
				}
			}
			var u management.UsageReply
			return x.call(http.MethodGet, "/usage", q, nil, &u, func() {
				if !u.Enabled {
					x.printf("usage is not recorded (usage-statistics-enabled is off)\n")
				}
				x.printf("%d requests, %d failed, %d input and %d output tokens\n", u.Requests, u.Failure, u.Tokens.Input, u.Tokens.Output)
				x.printf("%s\n", costLine(u.Totals))
				header := "MODEL"
				groups := u.Models
				switch u.By {
				case "account":
					header = "ACCOUNT"
					groups = u.Breakdown
				case "key":
					header = "KEY"
					groups = u.Breakdown
				case "provider":
					header = "PROVIDER"
					groups = u.Breakdown
				case "model":
					header = "MODEL"
					groups = u.Breakdown
				}
				if len(groups) == 0 {
					return
				}
				var rows [][]string
				if header == "ACCOUNT" {
					rows = [][]string{{"ACCOUNT", "PROVIDER", "REQUESTS", "FAILED", "INPUT", "OUTPUT", "COST", "SUB AT API PRICES", "FIRST TOKEN"}}
					for _, g := range groups {
						rows = append(rows, append([]string{accountShown(g.Name, g.Label), dash(g.Provider), strconv.FormatInt(g.Requests, 10), strconv.FormatInt(g.Failure, 10),
							strconv.FormatInt(g.Tokens.Input, 10), strconv.FormatInt(g.Tokens.Output, 10)}, spendCells(g.Totals)...))
					}
				} else {
					rows = [][]string{{header, "REQUESTS", "FAILED", "INPUT", "OUTPUT", "COST", "SUB AT API PRICES", "FIRST TOKEN"}}
					for _, g := range groups {
						rows = append(rows, append([]string{g.Name, strconv.FormatInt(g.Requests, 10), strconv.FormatInt(g.Failure, 10),
							strconv.FormatInt(g.Tokens.Input, 10), strconv.FormatInt(g.Tokens.Output, 10)}, spendCells(g.Totals)...))
					}
				}
				x.table(rows)
			})
		}},
	{words: "usage events", routes: []string{"GET /usage/events"}, summary: "recorded requests, oldest first or newest first with --before",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.after, "after", "", "oldest first: only events with `seq` above this")
			fs.StringVar(&o.before, "before", "", "newest first: only events with `seq` below this (0 or no value for the latest page)")
			fs.IntVar(&o.limit, "limit", 0, "at most this many events (default: core's, 100)")
			usageFilterFlags(fs, o)
		},
		run: func(x *invocation) error {
			q := url.Values{}
			addUsageFilterQuery(q, x.opts)
			for k, v := range map[string]string{
				"after":  x.opts.after,
				"before": x.opts.before,
			} {
				if v != "" {
					q.Set(k, v)
				}
			}
			if x.opts.limit > 0 {
				q.Set("limit", strconv.Itoa(x.opts.limit))
			}
			var r management.UsageEventsReply
			return x.call(http.MethodGet, "/usage/events", q, nil, &r, func() {
				if !r.Enabled {
					x.printf("usage is not recorded (usage-statistics-enabled is off)\n")
				}
				if len(r.Events) == 0 {
					x.printf("no matching events\n")
					return
				}
				rows := [][]string{{"SEQ", "TIME", "MODEL", "ACCOUNT", "KEY", "STATUS", "TRIES", "WHY", "LATENCY", "FIRST TOKEN", "TOKENS", "COST"}}
				for _, ev := range r.Events {
					status := strconv.Itoa(ev.Status)
					if ev.Status == 0 {
						status = "-"
					}
					if ev.Failed {
						if ev.ErrorCode != "" {
							status = status + " (" + ev.ErrorCode + ")"
						} else {
							status = status + " (failed)"
						}
					}
					tries := "-"
					if ev.Attempts > 0 {
						tries = strconv.Itoa(ev.Attempts)
					}
					tokens := "-"
					if ev.Tokens.Total != nil {
						tokens = strconv.FormatInt(*ev.Tokens.Total, 10)
					}
					rows = append(rows, []string{
						strconv.FormatUint(ev.Seq, 10),
						ev.Timestamp.Local().Format(time.DateTime),
						dash(ev.Model),
						dash(accountShown(ev.Account, ev.AccountName)),
						dash(sourceShown(ev.KeyID, ev.Package)),
						status,
						tries,
						dash(ev.Why),
						fmt.Sprintf("%dms", ev.LatencyMS),
						millis(ev.TTFTMS),
						tokens,
						costShown(ev),
					})
				}
				x.table(rows)
			})
		}},
	usageExportCommand,
	usageImportCommand,
	{words: "theme list", routes: []string{"GET /themes"}, summary: "the selected theme, stored themes and the themes of enabled packages",
		run: func(x *invocation) error {
			var r management.ThemesReply
			return x.call(http.MethodGet, "/themes", nil, nil, &r, func() {
				x.printf("current: %s\n", dash(x.cell(r.Current)))
				if len(r.Themes) == 0 {
					return
				}
				rows := [][]string{{"ID", "NAME", "BYTES", "SOURCE"}}
				for _, t := range r.Themes {
					rows = append(rows, []string{t.ID, dash(t.Name), strconv.Itoa(t.Bytes), dash(t.Source)})
				}
				x.table(rows)
			})
		}},
	{words: "theme show", args: []string{"id"}, routes: []string{"GET /themes/{publisher}/{name}", "GET /themes/{publisher}/{name}/{theme}"}, summary: "a stored or package theme's JSON",
		run: func(x *invocation) error {
			path, err := themeAPIPath(x.args[0])
			if err != nil {
				return err
			}
			body, err := x.client.Call(x.ctx, http.MethodGet, path, nil, nil, nil)
			if err != nil {
				return err
			}
			if !x.json && stdoutIsTerminal(x.stdout) {
				if err := writeEscapedText(x.stdout, body); err != nil {
					return err
				}
			} else if _, err := x.stdout.Write(body); err != nil {
				return err
			}
			if !x.json && !bytes.HasSuffix(body, []byte("\n")) {
				x.printf("\n")
			}
			return nil
		}},
	{words: "theme add", args: []string{"file"}, routes: []string{"PUT /themes/{publisher}/{name}", "GET /themes"}, summary: "store a theme JSON file",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.id, "id", "", "theme ID (publisher/name)")
		},
		run: func(x *invocation) error {
			raw, err := os.ReadFile(x.args[0])
			if err != nil {
				return missingFile(err, x.args[0], "a theme JSON file")
			}
			id := resolveThemeID(x.opts.id, x.args[0], raw)
			if err := checkNewThemeID(id); err != nil {
				return err
			}
			var summary management.ThemeSummary
			var out any = &summary
			if x.json {
				out = nil
			}
			body, err := x.client.CallBytes(x.ctx, http.MethodPut, management.ThemePath(id), nil, raw, out)
			if err != nil {
				return err
			}
			if x.json {
				_, err := x.stdout.Write(body)
				return err
			}
			x.printf("%s\n", summary.ID)
			var themes struct {
				Current string `json:"current"`
			}
			if _, err := x.client.Call(x.ctx, http.MethodGet, "/themes", nil, nil, &themes); err == nil && themes.Current != summary.ID {
				x.eprintf("Stored but not turned on. To turn it on, run: pluxy theme set %s\n", summary.ID)
			}
			return nil
		}},
	{words: "theme remove", args: []string{"id"}, routes: []string{"DELETE /themes/{publisher}/{name}", "DELETE /themes/{publisher}/{name}/{theme}"}, summary: "remove a stored theme",
		run: func(x *invocation) error {
			path, err := themeAPIPath(x.args[0])
			if err != nil {
				return err
			}
			return x.call(http.MethodDelete, path, nil, nil, nil, func() {
				x.printf("theme %s removed\n", x.args[0])
			})
		}},
	{words: "theme set", args: []string{"id"}, routes: []string{"PUT /theme"}, summary: "select a theme ID",
		run: func(x *invocation) error {
			var r management.ThemeSelection
			return x.call(http.MethodPut, "/theme", nil, management.ThemeSelection{ID: x.args[0]}, &r, func() {
				x.printf("theme %s selected\n", r.ID)
			})
		}},
	{words: "theme clear", routes: []string{"PUT /theme"}, summary: "clear the selected theme",
		run: func(x *invocation) error {
			var r management.ThemeSelection
			return x.call(http.MethodPut, "/theme", nil, management.ThemeSelection{ID: ""}, &r, func() {
				x.printf("theme cleared\n")
			})
		}},
}

func resolveThemeID(flagID, filePath string, raw []byte) string {
	if flagID != "" {
		return flagID
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		var id, name string
		if err := json.Unmarshal(fields["id"], &id); err != nil {
			id = ""
		}
		if err := json.Unmarshal(fields["name"], &name); err != nil {
			name = ""
		}
		if _, pluxyFile := fields["theme_version"]; !pluxyFile {
			if validT3ThemeID(id) {
				return "t3/" + id
			}
			if strings.TrimSpace(name) != "" {
				return "t3/" + themeIDFromName(name)
			}
		} else if validThemeID(id) {
			return id
		}
	}
	return themeFileID(filePath)
}

func themeFileID(filePath string) string {
	base := filepath.Base(filePath)
	if len(base) >= 5 && strings.EqualFold(base[len(base)-5:], ".json") {
		base = base[:len(base)-5]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		if b.Len() >= 64 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return "t3/" + b.String()
}

func validT3ThemeID(id string) bool {
	if len(id) < 1 || len(id) > 48 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (i > 0 && c == '-') {
			continue
		}
		return false
	}
	return true
}

func themeIDFromName(name string) string {
	label := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	hyphen := false
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			hyphen = false
		} else if b.Len() > 0 && !hyphen {
			b.WriteByte('-')
			hyphen = true
		}
	}
	normalized := strings.Trim(b.String(), "-")
	if len(normalized) > 48 {
		normalized = normalized[:48]
	}
	if normalized != "" {
		return normalized
	}
	if label == "" {
		return "custom-theme"
	}

	hash := uint32(2166136261)
	for _, unit := range utf16.Encode([]rune(label)) {
		hash ^= uint32(unit)
		hash *= 16777619
	}
	return "theme-" + strconv.FormatUint(uint64(hash), 36)
}

func validThemeID(id string) bool {
	pub, name, ok := strings.Cut(id, "/")
	if !ok || pub == "current" {
		return false
	}
	return validThemePart(pub) && validThemePart(name)
}

func checkNewThemeID(id string) error {
	if validThemeID(id) {
		return nil
	}
	if pub, name, ok := strings.Cut(id, "/"); ok && pub == "current" && validThemePart(name) {
		return usageError{fmt.Sprintf(`theme ID %q is not valid: "current" cannot be the publisher, so use another, such as my/%s`, id, name)}
	}
	return usageError{fmt.Sprintf("theme ID %q is not valid: write it as publisher/name, such as my/paper, with each part 1 to 64 characters from a-z, 0-9 and -", id)}
}

func themeAPIPath(id string) (string, error) {
	if !validThemeID(id) && !validPackageThemeID(id) {
		return "", usageError{fmt.Sprintf("theme ID %q is not valid: write it as publisher/name, or publisher/name/theme for a package's theme", id)}
	}
	return management.ThemePath(id), nil
}

func validPackageThemeID(id string) bool {
	i := strings.LastIndexByte(id, '/')
	return i > 0 && host.ValidID(id[:i]) && validThemePart(id[i+1:])
}

func kindsText(kinds []string, counts map[string]int) string {
	parts := make([]string, 0, len(kinds))
	for _, k := range kinds {
		if n := counts[k]; n > 0 {
			k += " (" + strconv.Itoa(n) + ")"
		}
		parts = append(parts, k)
	}
	return strings.Join(parts, ", ")
}

func validThemePart(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func windowText(seconds int64) string {
	d := time.Duration(seconds) * time.Second
	switch {
	case d%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	}
	return d.String()
}

func chainText(steps []management.ChainStep) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = s.String()
	}
	return strings.Join(parts, " -> ")
}

func parseStep(s string) (management.ChainStep, error) {
	step := management.ChainStep{Model: s}
	accounts, hasAccounts := "", false
	i := strings.LastIndexByte(s, '@')
	provider := ""
	if i >= 0 {
		provider, _, _ = strings.Cut(s[i+1:], ":")
	}
	if i >= 0 && (provider == "" || host.ValidID(provider)) {
		step.Model = s[:i]
		step.Provider, accounts, hasAccounts = strings.Cut(s[i+1:], ":")
	} else if i := strings.LastIndexByte(s, ':'); i >= 0 {
		step.Model, accounts, hasAccounts = s[:i], s[i+1:], true
	}
	if hasAccounts {
		for _, a := range strings.Split(accounts, ",") {
			if a == "" {
				return step, usageError{fmt.Sprintf("step %q: an account ID is empty", s)}
			}
			step.Accounts = append(step.Accounts, a)
		}
	}
	if step.Model == "" {
		return step, usageError{fmt.Sprintf("step %q names no model", s)}
	}
	return step, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func normalizeOptionalFlagValue(args []string, name, def string) []string {
	out := make([]string, len(args))
	copy(out, args)
	for i, a := range out {
		if a == "--"+name || a == "-"+name {
			if i+1 == len(out) || strings.HasPrefix(out[i+1], "-") {
				out[i] = a + "=" + def
			}
		}
	}
	return out
}

func packageVerb(verb, summary string) command {
	return command{words: "ext " + verb, args: []string{"id"}, routes: []string{"POST /packages/{publisher}/{name}/" + verb}, summary: summary,
		run: func(x *invocation) error {
			var r management.PackageReply
			return x.call(http.MethodPost, management.PackagePath(x.args[0])+"/"+verb, nil, nil, &r, func() {
				x.printf("%s %sd: %s\n", x.cell(r.Package.ID), verb, x.cell(r.Package.State))
			})
		}}
}

func healthWhy(h management.Health) string {
	why := dash(h.Why)
	f := h.Failures
	if f == nil || f.Count == 0 {
		return why
	}
	if f.Said != "" && h.Why == "" {
		why = f.Said
	}
	times := "once"
	if f.Count > 1 {
		times = fmt.Sprintf("%d times in a row", f.Count)
	}
	return fmt.Sprintf("%s (failed %s, since %s)", why, times, f.Since.Local().Format(time.DateTime))
}

func healthFix(id, action string) string {
	switch action {
	case management.ActionSignIn:
		return "sign in again: pluxy account login " + id
	case management.ActionNewKey:
		return "enter a new key: pluxy account login " + id
	case management.ActionEditConfig:
		return "change its key in the config file"
	case management.ActionCheckProvider:
		return "fix it with the provider, then: pluxy account enable " + id
	case management.ActionTurnOn:
		return "pluxy account enable " + id
	case management.ActionWait:
		return "wait, or: pluxy account clear " + id
	}
	return "-"
}

func accountSwitch(verb string, disabled bool, summary string) command {
	return command{words: "account " + verb, args: []string{"id"}, routes: []string{"PATCH /accounts/{id}"}, summary: summary,
		run: func(x *invocation) error {
			var r management.AccountReply
			return x.call(http.MethodPatch, accountPath(x.args[0]), nil, management.AccountPatch{Disabled: &disabled}, &r, func() {
				x.printf("account %s %sd\n", x.cell(accountShown(r.Account.ID, r.Account.Name)), verb)
			})
		}}
}

func printStatus(x *invocation, s management.Status) {
	x.printf("%s\n", buildinfo.Format(s.Version, s.Commit, s.Built))
	x.printf("config revision %d active", s.Active.Revision)
	if s.Desired.Revision != s.Active.Revision {
		x.printf("; revision %d refused: %s", s.Desired.Revision, x.cell(s.Desired.Error))
	}
	x.printf("\n")
	if s.FirstRun {
		x.printf("first run: setup is not finished (pluxy setup --yes finishes what it can and names what is left; pluxy setup done marks it finished)\n")
	}
	if s.SafeMode {
		x.printf("safe mode: no extension runs\n")
	}
	if len(s.Extensions) > 0 {
		rows := [][]string{{"EXTENSION", "VERSION", "STATE", "GENERATION", "CURRENT", "ACTIVE REQUESTS", "PID", "RESTARTS"}}
		for _, e := range s.Extensions {
			state := e.State
			if e.LastError != "" {
				state += ": " + e.LastError
			}
			pid := "-"
			if e.PID > 0 {
				pid = strconv.Itoa(e.PID)
			}
			rows = append(rows, []string{e.ID, e.Version, state, strconv.FormatUint(e.Generation, 10), yesNo(e.Current), strconv.Itoa(e.ActiveRequests), pid, strconv.Itoa(e.Restarts)})
		}
		x.table(rows)
	}
	printRules(x, s.Rules)
	printHooks(x, s.Hooks)
	printRouters(x, s.Routers, s.Strategy)
}

func printRouters(x *invocation, pkgs []routers.PackageStatus, strategy *management.StrategyStatus) {
	if strategy != nil && !strategy.Installed {
		x.printf("\nrouting strategy %s: no package that is turned on offers it, so requests are routed with %s\n", strategy.Name, strategy.Default)
	}
	if len(pkgs) == 0 {
		return
	}
	x.printf("\n")
	rows := [][]string{{"PACKAGE", "ROUTER", "KIND", "IN USE", "CALLS", "DECIDED", "FELL BACK", "TIMEOUTS", "OVERLOADS", "ERRORS", "SKIPPED", "P50", "P99", "BREAKER"}}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + " ms" }
	var notes []string
	for _, p := range pkgs {
		for _, r := range p.Routers {
			inUse := yesNo(r.InUse)
			if r.Shadowed != "" {
				inUse = "no: " + x.cell(r.Shadowed)
			}
			rows = append(rows, []string{p.Package, r.Router, r.Kind, inUse, n(r.Calls), n(r.Decided), n(r.Fallbacks), n(r.Timeouts),
				n(r.Overloads), n(r.Errors), n(r.Skipped), ms(r.P50MS), ms(r.P99MS), r.Breaker})
			if r.LastError != "" {
				notes = append(notes, fmt.Sprintf("%s/%s last failed: %s", p.Package, r.Router, x.cell(r.LastError)))
			}
		}
	}
	x.table(rows)
	for _, line := range notes {
		x.printf("%s\n", line)
	}
}

func printRules(x *invocation, sets []rules.SetStatus) {
	if len(sets) == 0 {
		return
	}
	x.printf("\n")
	rows := [][]string{{"PACKAGE", "RULE", "PHASE", "RUNS", "MATCHES", "REFUSED", "OVER BUDGET", "TIME", "PAUSED"}}
	for _, set := range sets {
		paused := "no"
		if set.Breaker == rules.BreakerOpen {
			paused = "yes"
		}
		for _, r := range set.Rules {
			rows = append(rows, []string{set.Package, r.Rule, r.Phase, strconv.FormatInt(r.Runs, 10), strconv.FormatInt(r.Matches, 10),
				strconv.FormatInt(r.Refused, 10), strconv.FormatInt(r.Overruns, 10), strconv.FormatFloat(r.TimeMS, 'f', 1, 64) + " ms", paused})
		}
	}
	x.table(rows)
}

func printHooks(x *invocation, pkgs []hooks.PackageStatus) {
	if len(pkgs) == 0 {
		return
	}
	x.printf("\n")
	rows := [][]string{{"PACKAGE", "HOOK", "PHASE", "MODE", "CALLS", "REFUSED", "TIMEOUTS", "OVERLOADS", "ERRORS", "DROPPED", "P50", "P99", "BREAKER"}}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + " ms" }
	for _, p := range pkgs {
		for _, h := range p.Hooks {
			rows = append(rows, []string{p.Package, h.Hook, h.Phase, h.Mode, n(h.Calls), n(h.Refused), n(h.Timeouts), n(h.Overloads),
				n(h.Errors), n(h.Dropped), ms(h.P50MS), ms(h.P99MS), h.Breaker})
		}
	}
	x.table(rows)
}

func runSettingsSet(x *invocation) error {
	body := map[string]any{}
	for _, pair := range x.args {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return usageError{fmt.Sprintf("%q is not name=value: name a setting as pluxy settings prints it, such as observability.logs.logging-to-file=true", pair)}
		}
		var raw json.RawMessage
		if json.Valid([]byte(value)) {
			raw = json.RawMessage(value)
		} else {
			raw, _ = json.Marshal(value)
		}
		if err := nestSetting(body, name, raw); err != nil {
			return err
		}
	}
	var s management.Settings
	return x.call(http.MethodPatch, "/settings", nil, body, &s, func() { printFlat(x, s) })
}

func nestSetting(body map[string]any, name string, value json.RawMessage) error {
	parts := strings.Split(name, ".")
	node := body
	for i, part := range parts {
		if part == "" {
			return usageError{fmt.Sprintf("%q is not a setting's name: its parts between dots cannot be empty", name)}
		}
		if i == len(parts)-1 {
			if _, taken := node[part]; taken {
				return usageError{fmt.Sprintf("%q is given twice, or also as a part of another name", name)}
			}
			node[part] = value
			return nil
		}
		next, ok := node[part].(map[string]any)
		if !ok {
			if _, taken := node[part]; taken {
				return usageError{fmt.Sprintf("%q is given twice, or also as a part of another name", name)}
			}
			next = map[string]any{}
			node[part] = next
		}
		node = next
	}
	return nil
}

func printFlat(x *invocation, v any) {
	b, _ := json.Marshal(v)
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var tree any
	if d.Decode(&tree) != nil {
		return
	}
	var rows [][]string
	var walk func(prefix string, t any)
	walk = func(prefix string, t any) {
		switch t := t.(type) {
		case map[string]any:
			for k, v := range t {
				walk(strings.TrimPrefix(prefix+"."+k, "."), v)
			}
		case []any:
			if len(t) == 0 {
				rows = append(rows, []string{prefix, "[]"})
			}
			for i, v := range t {
				walk(fmt.Sprintf("%s[%d]", prefix, i), v)
			}
		case nil:
			rows = append(rows, []string{prefix, "null"})
		default:
			rows = append(rows, []string{prefix, fmt.Sprint(t)})
		}
	}
	walk("", tree)
	sort.Slice(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })
	x.table(rows)
}

func formatCapabilities(c *protocol.ModelCapabilities) string {
	if c == nil {
		return "-"
	}
	var parts []string
	if c.Tools {
		parts = append(parts, "tools")
	}
	if c.StructuredOutput {
		parts = append(parts, "structured_output")
	}
	if c.Vision {
		parts = append(parts, "vision")
	}
	if c.PDF {
		parts = append(parts, "pdf")
	}
	if c.Reasoning {
		parts = append(parts, "reasoning")
	}
	if c.DeprecatedAt > 0 {
		parts = append(parts, "deprecated")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}

func argsUsage(cmd *command) string {
	out := ""
	for i, a := range cmd.args {
		if cmd.optional && i == len(cmd.args)-1 {
			out += " [" + a + "]"
			continue
		}
		out += " <" + a + ">"
	}
	if cmd.more {
		out += "..."
	}
	return out
}

func find(args []string) (*command, []string) {
	var best *command
	n := 0
	for i := range commands {
		w := strings.Fields(commands[i].words)
		if len(w) > len(args) || len(w) <= n || !slices.Equal(w, args[:len(w)]) {
			continue
		}
		best, n = &commands[i], len(w)
	}
	return best, args[n:]
}

func groupPrefix(word string) string {
	prefix := word + " "
	if slices.ContainsFunc(commands, func(c command) bool { return strings.HasPrefix(c.words, prefix) }) {
		return prefix
	}
	return ""
}

func groupHelp(w io.Writer, prefix string) {
	fmt.Fprintf(w, "usage: pluxy %s<command> [flags]\n", prefix)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		fmt.Fprintf(tw, "  %s\t%s\n", c.words+argsUsage(c), c.summary)
	}
	tw.Flush()
}

func groupExample(prefix string) string {
	first := ""
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		if c.words == prefix+"list" {
			return c.words
		}
		if first == "" {
			first = c.words
		}
	}
	return first
}

func isHelpFlag(arg string) bool {
	return slices.Contains([]string{"-h", "--h", "-help", "--help"}, arg)
}

func help(w io.Writer, prefix string) {
	fmt.Fprintln(w, "usage: pluxy serve [-config file] [flags]          run core (pluxy with no subcommand does too)")
	fmt.Fprintln(w, "       pluxy init [-config file] [-port n] [-json]  write a first config (pluxy serve does when there is none)")
	fmt.Fprintln(w, "       pluxy <command> [--json] [--verbose] [--config file | --url address --key key]")
	fmt.Fprintln(w, "       pluxy -version                              print the build's version, commit and build date")
	if prefix == "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "start here:")
		fmt.Fprintln(w, "  pluxy setup                         on a terminal: start pluxy, sign in and connect your coding tools, asking at each step")
		fmt.Fprintln(w, "  pluxy setup --yes --json            for scripts and agents: the same with no questions; it lists what needs a person")
		fmt.Fprintln(w, "  pluxy <command> -h                  a command's flags and examples")
		fmt.Fprintln(w)
		if dir, err := home.Dir(os.Getenv); err == nil {
			fmt.Fprintf(w, "With no config file named, pluxy reads config.json in this folder when there is one, else in\npluxy's home, %s (%s names another).\n", dir, home.Env)
		} else {
			fmt.Fprintf(w, "With no config file named, pluxy reads config.json in this folder when there is one, else in\npluxy's home, which cannot be found: %v.\n", err)
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, "examples:")
		fmt.Fprintln(w, "  pluxy status                        core's state and running extensions")
		fmt.Fprintln(w, "  pluxy usage --since 24h --by model  request and token totals over the last 24 hours")
		fmt.Fprintln(w, "  pluxy account set <id> priority=5   change an account's routing priority")
	}
	fmt.Fprintln(w)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		line := c.words + argsUsage(c)
		fmt.Fprintf(tw, "  %s\t%s\n", line, c.summary)
	}
	tw.Flush()
}

func runHelp(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	args, asJSON := takeJSONFlag(args)
	if asJSON {
		prefix := strings.Join(args, " ")
		if !slices.ContainsFunc(commands, func(c command) bool { return strings.HasPrefix(c.words+" ", prefix) }) {
			printError(stderr, true, usageError{fmt.Sprintf("no command %q. See pluxy help --json", prefix)})
			return exitUsage
		}
		helpJSON(stdout, prefix)
		return exitOK
	}
	if len(args) == 0 {
		help(stdout, "")
		extensionHelp(ctx, stdout, getenv)
		return exitOK
	}
	if len(args) == 1 && args[0] == "serve" {
		fmt.Fprintln(stdout, "usage: pluxy serve [-config file] [flags]   run core (pluxy with no subcommand does too)")
		fmt.Fprintln(stdout, "  run pluxy serve -h for flags")
		return exitOK
	}
	if len(args) == 1 && args[0] == "init" {
		fmt.Fprintln(stdout, "usage: pluxy init [-config file] [-port n] [-json]  write a first config (pluxy serve does when there is none)")
		fmt.Fprintln(stdout, "  run pluxy init -h for flags")
		return exitOK
	}
	prefix := strings.Join(args, " ")
	matched := false
	for i := range commands {
		if strings.HasPrefix(commands[i].words+" ", prefix) {
			matched = true
			break
		}
	}
	if !matched {
		var why string
		if len(args) == 1 {
			var found bool
			if found, why = extensionCommandHelp(ctx, args[0], stdout, getenv); found {
				return exitOK
			}
		}
		if why != "" {
			fmt.Fprintf(stderr, "pluxy: no command %q. See pluxy help. (Extension commands could not be listed: %s.)\n", prefix, stderrShows(stderr)(why))
		} else {
			fmt.Fprintf(stderr, "pluxy: no command %q. See pluxy help.\n", prefix)
		}
		return exitUsage
	}
	help(stdout, prefix)
	printExamples(stdout, prefix)
	return exitOK
}

func wantsJSON(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			return true
		}
	}
	return false
}

func runCLI(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	return runCLIWithInput(args, os.Stdin, stdout, stderr, getenv, isInteractive(os.Stdin))
}

func runCLIWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, tty bool) int {
	if args[0] == "help" {
		return runHelp(args[1:], stdout, stderr, getenv)
	}
	cmd, rest := find(args)
	if cmd == nil {
		if prefix := groupPrefix(args[0]); prefix != "" {
			if len(args) > 1 && isHelpFlag(args[1]) {
				groupHelp(stdout, prefix)
				return exitOK
			}
			if len(args) > 1 && strings.HasPrefix(args[1], "-") {
				fmt.Fprintf(stderr, "pluxy: %s needs a command before flags, such as pluxy %s\n", args[0], groupExample(prefix))
			} else if len(args) > 1 {
				fmt.Fprintf(stderr, "pluxy: unknown %s command %q\n", args[0], args[1])
			} else {
				fmt.Fprintf(stderr, "pluxy: %s needs a command\n", args[0])
			}
			groupHelp(stderr, prefix)
		} else if slices.ContainsFunc(commands, func(c command) bool { return c.words == args[0] }) {
			fmt.Fprintf(stderr, "pluxy: %s takes no subcommand %q\n", args[0], args[1])
			help(stderr, "")
		} else {
			return runExtensionName(args, stdout, stderr, getenv)
		}
		return exitUsage
	}
	var o opts
	fs, jsonOut, verbose, configPath, addr, key := flagSetFor(cmd, &o)
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintf(out, "usage: pluxy %s%s [flags]\n", cmd.words, argsUsage(cmd))
		if cmd.summary != "" {
			fmt.Fprintf(out, "  %s\n", cmd.summary)
		}
		printExamples(out, cmd.words)
		fmt.Fprintln(out, "\nflags:")
		fs.PrintDefaults()
	}
	if cmd.words == "usage events" {
		rest = normalizeOptionalFlagValue(rest, "before", "0")
	}
	origRest := rest
	var pos []string
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fs.SetOutput(stdout)
				fs.Usage()
				return exitOK
			}
			if *jsonOut || wantsJSON(origRest) {
				printError(stderr, true, usageError{err.Error()})
				return exitUsage
			}
			fmt.Fprintf(stderr, "pluxy: %v. See pluxy help %s.\n", err, cmd.words)
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
		if len(pos) == cmd.verbatimAfter {
			pos = append(pos, rest...)
			*jsonOut = *jsonOut || wantsJSON(rest)
			break
		}
	}
	if len(pos) != len(cmd.args) && !(cmd.more && len(pos) > len(cmd.args)) && !(cmd.optional && len(pos) == len(cmd.args)-1) {
		if *jsonOut {
			printError(stderr, true, usageError{fmt.Sprintf("usage: pluxy %s%s [flags]", cmd.words, argsUsage(cmd))})
			return exitUsage
		}
		fmt.Fprintf(stderr, "pluxy: usage: pluxy %s%s [flags]\n", cmd.words, argsUsage(cmd))
		if cmd.words == "client show" && len(pos) == 0 {
			fmt.Fprintln(stderr, "tools:")
			for _, id := range core.ClientSnippetTools {
				snip, _ := core.ClientSnippetFor(id, "", "", "")
				fmt.Fprintf(stderr, "  %-12s %s\n", id, snip.Name)
			}
		}
		return exitUsage
	}
	if o.input.bad != nil {
		printError(stderr, *jsonOut, usageError{"--input: " + o.input.bad.Error()})
		return exitUsage
	}
	var t target
	var err, notRunning error
	urlGiven := *addr != "" || getenv("PLUXY_URL") != ""
	if !cmd.noCore && !cmd.alone {
		t, err = findCore(where{configFlag: *configPath, urlFlag: *addr, keyFlag: *key, getenv: getenv, local: cmd.local})
		if err == nil {
			err = t.missingKey()
		}
		if err != nil && cmd.startsCore && !urlGiven && (errors.As(err, new(noConfigError)) || t.notStarted) {
			notRunning, err = err, nil
		}
	}
	if *verbose && err == nil && notRunning == nil && !cmd.local {
		printError(stderr, false, errors.New(t.describe()))
	}
	if err != nil {
		printError(stderr, *jsonOut, err)
		return exitCode(err, true)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	x := &invocation{ctx: ctx, client: &management.Client{URL: t.url, Key: t.key, HTTP: t.http}, args: pos, opts: o, json: *jsonOut, stdin: stdin, stdout: stdout, stderr: stderr, tty: tty, target: t,
		configFlag: *configPath, getenv: getenv, urlGiven: urlGiven, notRunning: notRunning}
	err = cmd.run(x)
	if err == nil {
		return exitOK
	}
	var status exitStatus
	if errors.As(err, &status) {
		return int(status)
	}
	err = nameMissingAccount(cmd, pos, err)
	printCLIError(stderr, *jsonOut, cmd, pos, t, err)
	return exitCode(err, cmd.changesNothing())
}

func flagSetFor(cmd *command, o *opts) (fs *flag.FlagSet, jsonOut, verbose *bool, configPath, addr, key *string) {
	fs = flag.NewFlagSet("pluxy "+cmd.words, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch {
	case cmd.alone:
		jsonOut = fs.Bool("json", false, "print the package's ID, kind, folder and next steps as one JSON object on standard output; errors go to standard error as {\"error\":{\"code\",\"message\"}}")
		verbose, configPath, addr, key = new(bool), new(string), new(string), new(string)
	case cmd.noCore:
		jsonOut = fs.Bool("json", false, "print the service's state as JSON")
		configPath = fs.String("config", "", "the config file of the pluxy the service runs (default: config.json in this folder, else in pluxy's home)")
		verbose, addr, key = new(bool), new(string), new(string)
	default:
		jsonOut = fs.Bool("json", false, "print the API's reply body unchanged on standard output; errors go to standard error as {\"error\":{\"code\",\"message\"}}")
		configPath = fs.String("config", "", "the config file to read core's address from, and the management key for a core on this computer: the config's while it is in clear, else core's local key beside it (default: config.json in this folder, else in pluxy's home)")
		verbose = fs.Bool("verbose", false, "say on standard error which core is called and where its address and key came from")
		addr = fs.String("url", "", "core's address, such as http://127.0.0.1:8317 (default: $PLUXY_URL, else from the config)")
		key = fs.String("key", "", "the management key (default: $PLUXY_MANAGEMENT_KEY, else, for a core on this computer, the config's while it is in clear, else core's local key)")
	}
	if cmd.flags != nil {
		cmd.flags(fs, o)
	}
	return fs, jsonOut, verbose, configPath, addr, key
}

func nameMissingAccount(cmd *command, pos []string, err error) error {
	var ae *management.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound || ae.Code != "not_found" ||
		!strings.HasPrefix(cmd.words, "account ") || len(cmd.args) == 0 || cmd.args[0] != "id" || len(pos) == 0 {
		return err
	}
	if ae.Message != "no such account" && ae.Message != fmt.Sprintf("no account %q", pos[0]) {
		return err
	}
	named := *ae
	named.Message = fmt.Sprintf("no such account %q", pos[0])
	return &named
}

type notFoundError struct{ msg string }

func (e notFoundError) Error() string { return e.msg }

func printCLIError(stderr io.Writer, asJSON bool, cmd *command, pos []string, t target, err error) {
	if asJSON {
		printError(stderr, true, err)
		return
	}
	msg := fmt.Sprintf("pluxy: %s\n", formatHumanError(cmd, pos, t, err))
	if stderrIsTerminal(stderr) {
		_ = writeEscaped(stderr, []byte(msg))
		return
	}
	io.WriteString(stderr, msg)
}

func formatHumanError(cmd *command, pos []string, t target, err error) string {
	var own interface{ humanText() string }
	if errors.As(err, &own) {
		return own.humanText()
	}
	targetURL, configPath := t.url, t.config
	inConfig := t.urlFrom == fromConfig || t.keyFrom == fromConfig
	var unreach *management.UnreachableError
	if errors.As(err, &unreach) {
		switch {
		case t.urlFrom == fromConfig && t.configFrom == fromHome:
			return fmt.Sprintf("no core is listening at %s, the address in %s. Start it with: pluxy serve, or check --url", unreach.URL, t.configName())
		case t.urlFrom == fromConfig:
			return fmt.Sprintf("no core is listening at %s. Start one with: pluxy serve -config %s, or check --url", unreach.URL, quoteArg(configPath))
		}
		return fmt.Sprintf("no core is listening at %s (from %s). Start one with: pluxy serve, or check --url", unreach.URL, t.urlFrom)
	}
	var ae *management.APIError
	if errors.As(err, &ae) {
		switch {
		case ae.Status == http.StatusUnauthorized && ae.Code == "unauthorized" && ae.Message == "missing management key":
			return fmt.Sprintf("no management key for %s. Pass --key, set PLUXY_MANAGEMENT_KEY, or use --config <file>", targetURL)
		case ae.Status == http.StatusUnauthorized && ae.Code == "unauthorized" && ae.Message == "invalid management key":
			if t.keyFrom == fromLocal {
				return fmt.Sprintf("%s refused core's local key, %s: it is not the core of %s, or it does not take the local key from this address. Pass --key or set PLUXY_MANAGEMENT_KEY", targetURL, core.LocalKeyPath(configPath), configPath)
			}
			return fmt.Sprintf("wrong management key for %s. Check --key, PLUXY_MANAGEMENT_KEY, or --config <file>", targetURL)
		case ae.Status == http.StatusConflict && ae.Code == "conflict" && strings.Contains(ae.Message, "is set in core's config"):
			acct := ""
			if cmd != nil && strings.HasPrefix(cmd.words, "account ") && len(pos) > 0 {
				acct = pos[0]
			}
			if acct != "" {
				if inConfig {
					return fmt.Sprintf("account %q is defined in %s. Edit its entry there, then run pluxy reload", acct, configPath)
				}
				return fmt.Sprintf("account %q is defined in core's config file. Edit its entry there, then run pluxy reload", acct)
			}
			if inConfig {
				return fmt.Sprintf("%s. Edit %s, then run pluxy reload", ae.Message, configPath)
			}
			return fmt.Sprintf("%s. Edit core's config file, then run pluxy reload", ae.Message)
		case ae.Status == http.StatusConflict && ae.Code == "logging_off":
			return "core is not writing its log to a file. Turn it on with: pluxy settings set observability.logs.logging-to-file=true"
		case ae.Status == http.StatusNotFound && ae.Code == "not_found" && cmd != nil && cmd.words == "key remove" && len(pos) > 0 && ae.Message == "no client key in the config file has this ID":
			return fmt.Sprintf("no client key has ID %q. Run pluxy key list to see the configured keys", pos[0])
		}
		if next := nextStep(cmd, ae); next != "" {
			return err.Error() + "; " + next
		}
	}
	var refused extensionRefusal
	if errors.As(err, &refused) && refused.code == "not_found" && cmd != nil && cmd.words == "ext run" {
		return err.Error() + "; pluxy ext commands shows the commands"
	}
	return err.Error()
}

type withNextStep struct {
	err  error
	next string
}

func (e withNextStep) Error() string { return e.err.Error() + "; " + e.next }

func (e withNextStep) Unwrap() error { return e.err }

func missingFile(err error, path, wants string) error {
	if errors.Is(err, os.ErrNotExist) {
		return usageError{fmt.Sprintf("%s does not exist: give %s", path, wants)}
	}
	return err
}

type listingStep struct {
	status int
	next   string
}

const installSourceNext = "pluxy ext available shows what the registries offer, or give a source such as github:owner/repo or a folder"

var listingSteps = map[string]listingStep{
	"key show":        {status: http.StatusNotFound, next: "pluxy key list shows the client keys"},
	"request cancel":  {status: http.StatusNotFound, next: "pluxy requests shows the requests being served"},
	"logs errors":     {status: http.StatusBadRequest, next: "pluxy logs errors shows the error logs"},
	"ext keys remove": {status: http.StatusNotFound, next: "pluxy ext keys shows the trusted keys"},
	"ext settings":    {status: http.StatusNotFound, next: "pluxy ext list shows the packages"},
	"ext install":     {status: http.StatusNotFound, next: installSourceNext},
	"ext try":         {status: http.StatusNotFound, next: installSourceNext},
	"theme show":      {status: http.StatusNotFound, next: "pluxy theme list shows the stored themes"},
	"theme remove":    {status: http.StatusNotFound, next: "pluxy theme list shows the stored themes"},
	"chain remove":    {status: http.StatusNotFound, next: "pluxy chain list shows the chains"},
}

func init() {
	for _, verb := range []string{"keep", "enable", "disable", "remove", "rollback", "pin", "unpin", "update"} {
		listingSteps["ext "+verb] = listingStep{status: http.StatusNotFound, next: "pluxy ext list shows the packages"}
	}
}

func nextStep(cmd *command, ae *management.APIError) string {
	if cmd == nil {
		return ""
	}
	if strings.HasPrefix(cmd.words, "account ") && len(cmd.args) > 0 && cmd.args[0] == "id" && ae.Status == http.StatusNotFound {
		return "pluxy account list shows the accounts"
	}
	step, ok := listingSteps[cmd.words]
	if !ok || ae.Status != step.status {
		return ""
	}
	return step.next
}

func printError(stderr io.Writer, asJSON bool, err error) {
	if !asJSON {
		msg := fmt.Sprintf("pluxy: %v\n", err)
		if stderrIsTerminal(stderr) {
			_ = writeEscaped(stderr, []byte(msg))
			return
		}
		io.WriteString(stderr, msg)
		return
	}
	var ae *management.APIError
	var ce consentError
	if errors.As(err, &ce) {
		b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": ce.code(), "message": err.Error()}, "gate": ce.gate})
		fmt.Fprintf(stderr, "%s\n", b)
		return
	}
	if errors.As(err, &ae) && json.Valid(ae.Body) {
		stderr.Write(ae.Body)
		if !bytes.HasSuffix(ae.Body, []byte("\n")) {
			fmt.Fprintln(stderr)
		}
		return
	}
	code, msg := "failed", err.Error()
	var ue usageError
	var nfe notFoundError
	var we waitingError
	var cf commandFailed
	var refused extensionRefusal
	switch {
	case errors.As(err, &cf):
		code, msg = cf.detail.Code, cf.detail.Message
	case errors.As(err, &refused):
		code = refused.code
	case errors.As(err, &ae):
		code, msg = ae.Code, ae.Message
	case errors.As(err, &ue):
		code = "invalid_request"
	case errors.As(err, &nfe), errors.As(err, new(noConfigError)):
		code = "not_found"
	case errors.As(err, &we):
		code = "waiting"
	case management.IsUnreachable(err):
		code = "unreachable"
	}
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": msg}})
	fmt.Fprintf(stderr, "%s\n", b)
}

func (c command) changesNothing() bool {
	if c.readOnly {
		return true
	}
	for _, r := range c.routes {
		if !strings.HasPrefix(r, "GET ") {
			return false
		}
	}
	return len(c.routes) > 0
}

func exitCode(err error, readOnly bool) int {
	var ue usageError
	var nfe notFoundError
	var we waitingError
	var sde serviceDownError
	var oce *service.OtherConfigError
	var refused extensionRefusal
	var ae *management.APIError
	switch {
	case errors.As(err, &ue), errors.As(err, &refused):
		return exitUsage
	case errors.As(err, &nfe):
		return exitNotFound
	case errors.As(err, &we):
		return exitWaiting
	case management.IsUnreachable(err), errors.As(err, &sde):
		return exitUnreachable
	case errors.As(err, new(noLookup)):
		return exitUsage
	case errors.As(err, new(noConfigError)):
		return exitNotFound
	case errors.As(err, &oce), errors.As(err, new(consentError)):
		return exitChange
	case errors.As(err, &ae):
		switch ae.Status {
		case http.StatusBadRequest:
			return exitUsage
		case http.StatusUnauthorized, http.StatusForbidden:
			return exitRefused
		case http.StatusNotFound:
			return exitNotFound
		case http.StatusConflict, http.StatusUnprocessableEntity:
			if readOnly {
				return exitFailed
			}
			return exitChange
		}
	}
	return exitFailed
}
