package main

import (
	"flag"
	"io"
	"strings"
	"time"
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
	aliases       []string
	ifMatch       bool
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
	offline       bool
	flags         func(fs *flag.FlagSet, o *opts)
	verbatimAfter int
	run           func(x *invocation) error
}

type opts struct {
	allowPause                                     bool
	model, version, registry                       string
	since, until, by, account, provider, clientKey string
	device                                         string
	after, before, failed                          string
	limit                                          int
	last                                           optionalInt
	yes, keepData, all, keep, undo                 bool
	watch, details, follow, trouble                bool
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
	updateExisting                                 bool
	showKey                                        bool
	replace                                        bool
	unverified                                     bool
	sha256                                         digestFlag
	eventTypes                                     eventTypesFlag
	eventReady                                     bool
	eventFields                                    *fieldFilter
	kind, sdk                                      string
	format                                         string
	check, rollback                                bool
	updateCheck                                    optionalBool
	agentTools                                     optionalBool
	start, cpa                                     string
	tools                                          stringSliceFlag
	linkFor                                        time.Duration
	linkName, linkAddress, approveGroup            string
	moveAccounts, deviceAccounts, groupKeys        string
	keyEnds, keyAccounts, forKey                   string
	computers                                      int
	requestID                                      string
	session                                        string
	ifMatch, label, errorCode, health, fields, tag string
	maxAge, bucket, pkg, location, requestTrace    string
	buckets                                        int
	quotaOnly, onlyHere, cancel                    bool
	brief                                          bool
	print                                          bool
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

func init() {
	commands = append(commands, setupCommands()...)
	commands = append(commands, switchCommands()...)
	commands = append(commands, updateCommands()...)
}

var commands = []command{
	{words: "status", routes: []string{"GET /status"}, summary: "what needs you, what is left on every account and what runs now",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.watch, "watch", false, "keep it on the screen and up to date, as pluxy alone does on a terminal")
			fs.BoolVar(&o.details, "details", false, "show the versions, providers' processes, rules, hooks and routers instead")
		},
		run: runStatus},
	{words: "reload", routes: []string{"POST /reload"}, summary: "reload the config file now",
		run: runReload},
	{words: "restart", routes: []string{"POST /restart"}, summary: "restart core in place, to run a pluxy program put in its place or apply a pending address or TLS change",
		run: runRestart},
	{words: "request list", aliases: []string{"requests"}, routes: []string{"GET /requests"}, summary: "the requests core is serving now, oldest first",
		run: runRequests},
	eventsCommand,
	notificationsCommand,
	alertsCommand, alertsSetCommand, alertsTestCommand,
	spendingCommand, spendingSetCommand,
	{words: "request cancel", args: []string{"trace"}, routes: []string{"POST /requests/{trace}/cancel"}, summary: "cancel a request core is serving, by its trace ID",
		run: runRequestCancel},
	{words: "config show", routes: []string{"GET /config"}, summary: "the config file, with its secrets replaced by placeholders",
		run: runConfigShow},
	{words: "config history", routes: []string{"GET /config/history"}, summary: "the last revisions core kept of the config file, signed-in accounts' settings and the appearance, newest first, with who changed them, when and why",
		run: runConfigHistory},
	{words: "config history show", args: []string{"id"}, routes: []string{"GET /config/history/{id}"}, summary: "a kept revision, with its secrets replaced by placeholders and without its keys",
		run: runConfigHistoryShow},
	{words: "config restore", ifMatch: true, args: []string{"id"}, routes: []string{"POST /config/history/{id}/restore"}, summary: "put a kept revision back, keeping the client keys, the management key and accounts' sign-ins and secrets as they are now",
		run: runConfigRestore},
	{words: "config validate", args: []string{"file"}, routes: []string{"POST /config/validate"}, summary: "check a config file without saving it; - reads standard input",
		run: runConfigValidate},
	{words: "config apply", ifMatch: true, args: []string{"file"}, routes: []string{"PUT /config"}, summary: "replace the config file with this document and apply it; - reads standard input",
		run: runConfigApply},
	{words: "settings list", args: []string{"group"}, optional: true, readOnly: true, routes: []string{"GET /settings/schema", "GET /settings"},
		summary: "every setting by its config.json name, with its value, default, type and what it does; a group such as routing, one name or a word such as retry shows only the settings it fits",
		run:     runSettings},
	{words: "settings get", args: []string{"name"}, more: true, readOnly: true, routes: []string{"GET /settings/schema", "GET /settings"},
		summary: "the value of each setting named, such as routing.max_wait_ms",
		run:     runSettingsGet},
	{words: "settings set", ifMatch: true, args: []string{"name=value"}, more: true, routes: []string{"GET /settings/schema", "PATCH /settings"},
		summary: "change settings by the names pluxy settings list prints, such as logs.to_file=true; null puts a setting back to its default",
		run:     runSettingsSet},
	{words: "key list", routes: []string{"GET /client-keys"}, summary: "the client keys, masked",
		run: runKeyList},
	{words: "key add", ifMatch: true, routes: []string{"POST /client-keys"}, summary: "add a new client key and print it",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.label, "label", "", "a name for the key, such as the tool that uses it (one line, at most 64 characters)")
			fs.StringVar(&o.keyEnds, "ends", "", "when the key stops working: a length such as 12h, 1d or 1w, a day such as 2027-01-31 (the end of it), or a time such as 2027-01-31T18:00:00Z (default: never)")
			fs.StringVar(&o.keyAccounts, "accounts", "", "the only accounts the key may use: IDs (id,id) from pluxy account list (default: every account)")
		},
		run: runKeyAdd},
	{words: "key set", ifMatch: true, args: []string{"id", "name=value"}, more: true, routes: []string{"PATCH /client-keys/{id}"},
		summary: "change a client key: label (its name), ends (when it stops working: a length from now such as 1d or 1w, a day or a time) or accounts (the only accounts it may use: id,id); null takes any of them off",
		run:     runKeySet},
	{words: "key show", args: []string{"id"}, routes: []string{"POST /client-keys/{id}/reveal"},
		summary: "print a client key, to point a tool at core with it",
		run:     runKeyShow},
	{words: "key remove", ifMatch: true, args: []string{"id"}, routes: []string{"DELETE /client-keys/{id}"}, summary: "remove a client key",
		run: runKeyRemove},
	{words: "key quota list", routes: []string{"GET /quota-keys"}, summary: "the quota keys, masked: keys that read quota and today's usage totals",
		run: runQuotaKeyList},
	{words: "key quota add", ifMatch: true, routes: []string{"POST /quota-keys"}, summary: "add a key that can only read quota and today's usage totals, for an outside tool, and print it",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.label, "label", "", "a name for the key, such as the tool that reads with it")
		},
		run: runQuotaKeyAdd},
	{words: "key quota set", ifMatch: true, args: []string{"id", "label=name"}, routes: []string{"PATCH /quota-keys/{id}"},
		summary: "name a quota key: label=t3code, or label=null for none",
		run:     runQuotaKeySet},
	{words: "key quota show", args: []string{"id"}, routes: []string{"POST /quota-keys/{id}/reveal"},
		summary: "print a quota key, to give it to an outside tool",
		run:     runQuotaKeyShow},
	{words: "key quota remove", ifMatch: true, args: []string{"id"}, routes: []string{"DELETE /quota-keys/{id}"}, summary: "remove a quota key: the tool that reads with it stops reading",
		run: runQuotaKeyRemove},
	{words: "key agent list", routes: []string{"GET /agent-keys"}, summary: "the agent keys, masked: keys a coding agent on another computer reaches pluxy's agent tools with, over HTTP at /mcp",
		run: runAgentKeyList},
	{words: "key agent add", ifMatch: true, routes: []string{"POST /agent-keys"}, summary: "add a key for /mcp and print it (read-only unless --allow-pause is given)",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.allowPause, "allow-pause", false, "let the agent turn off accounts until a person enables them again")
			fs.StringVar(&o.label, "label", "", "a name for the key, such as the agent or computer that uses it")
		},
		run: runAgentKeyAdd},
	{words: "key agent set", ifMatch: true, args: []string{"id", "label=name"}, routes: []string{"PATCH /agent-keys/{id}"},
		summary: "name an agent key: label=laptop, or label=null for none",
		run:     runAgentKeySet},
	{words: "key agent show", args: []string{"id"}, routes: []string{"POST /agent-keys/{id}/reveal"},
		summary: "print an agent key, to give it to a coding agent",
		run:     runAgentKeyShow},
	{words: "key agent remove", ifMatch: true, args: []string{"id"}, routes: []string{"DELETE /agent-keys/{id}"}, summary: "remove an agent key: the agent that uses it stops reaching pluxy's tools",
		run: runAgentKeyRemove},
	{words: "outside-tool", aliases: []string{"quota-source"}, routes: []string{"GET /setup/quota-source"}, readOnly: true,
		summary: "the address outside tools such as T3 Code read pluxy's quota from, and whether T3 Code reads it",
		run:     runQuotaSource},
	{words: "outside-tool connect", aliases: []string{"quota-source connect"}, args: []string{"tool"}, routes: []string{"POST /setup/quota-source/{tool}/connect"},
		summary: "set up an outside tool on core's machine (t3code) to read pluxy's quota, with a quota key made for it, and give its agents pluxy's agent tools",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.Var(&o.agentTools, "agent-tools", "also add pluxy mcp as the tool's MCP server (default: on for a first connect, else as it was; --agent-tools=false leaves them out)")
		},
		run: func(x *invocation) error { return runQuotaSourceConnect(x, "connect") }},
	{words: "outside-tool agent-tools", aliases: []string{"quota-source agent-tools"}, args: []string{"tool", "on|off"}, routes: []string{"POST /setup/quota-source/{tool}/agent-tools"},
		summary: "add pluxy mcp to an outside tool (t3code) as its MCP server (on), or take it out again (off); its quota source stays",
		run:     runQuotaSourceAgentTools},
	{words: "outside-tool disconnect", aliases: []string{"quota-source disconnect"}, args: []string{"tool"}, routes: []string{"POST /setup/quota-source/{tool}/disconnect"},
		summary: "take pluxy out of an outside tool's quota sources and MCP servers, and remove the quota key made for it",
		run:     func(x *invocation) error { return runQuotaSourceConnect(x, "disconnect") }},
	{words: "key management", local: true, summary: "where the management key the pluxy commands use comes from; --show-key prints it when they hold it",
		flags: showKeyFlag, run: runKeyManagement},
	{words: "key rotate-management", routes: []string{"POST /management-key/rotate/stage", "POST /management-key/rotate/commit", "GET /status"},
		summary: "replace the management key with a new one, of which pluxy keeps only a hash; --show-key prints it once",
		flags: func(fs *flag.FlagSet, o *opts) {
			showKeyFlag(fs, o)
			fs.BoolVar(&o.yes, "yes", false, "rotate without asking")
		},
		run: runKeyRotate},
	{words: "log show", aliases: []string{"logs"}, routes: []string{"GET /logs"}, summary: "the last lines of core's log; while pluxy is not running, they are read from its file",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.after, "after", "", "only lines after this time, in `unix-seconds` as a reply's latest-timestamp gives it")
			fs.IntVar(&o.limit, "limit", 0, "at most this many lines (default: 50 on a terminal, else core's, 1000)")
			fs.BoolVar(&o.follow, "follow", false, "keep printing new lines until Ctrl-C")
			fs.BoolVar(&o.follow, "f", false, "the same as --follow")
			fs.BoolVar(&o.trouble, "problems", false, "only errors and warnings")
		},
		offline: true,
		run:     runLogLines},
	logsErrorsCommand, logsRequestCommand, logsClearCommand,
	{words: "ext list", routes: []string{"GET /packages", "GET /packages/updates"}, summary: "installed extension packages and their state",
		run: runExtList},
	{words: "ext available", routes: []string{"GET /registries"}, summary: "what each registry offers",
		run: runExtAvailable},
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
		summary: "write a new package into an empty folder, ready for ext dev: a provider, a hook, a router, a card or a command (Go programs on pluxy's SDK), a theme or rules",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.kind, "kind", "", "what the package adds: "+strings.Join(newKindNames(), ", "))
			fs.StringVar(&o.id, "id", "", "the package's ID, publisher/name (default: local/ and the folder's name)")
			fs.StringVar(&o.sdk, "sdk", "", "pluxy's checkout root, for a provider, hook, router, card or command to build against instead of this build's Go module version")
		},
		run: runExtNew},
	extCommandsCommand,
	extRunCommand,
	{words: "ext dev", args: []string{"folder"}, routes: []string{"POST /packages", "GET /events", "GET /packages", "DELETE /packages/{publisher}/{name}"},
		summary: "try a package folder in the core on this machine and reload it on each save: builds it first when it has a go.mod, shows its log lines, and removes it on Ctrl-C",
		run:     runExtDev},
	{words: "ext keys", routes: []string{"GET /trusted-keys"}, summary: "the keys core trusts to vouch for packages: a registry whose index one of them signed shows its packages as verified",
		run: runExtKeys},
	{words: "ext keys add", ifMatch: true, args: []string{"name", "key"}, routes: []string{"POST /trusted-keys"},
		summary: "trust a key to vouch for packages: give the public key line pluxy-pack -keygen printed, or its .pub file",
		run:     runExtKeysAdd},
	{words: "ext keys remove", ifMatch: true, args: []string{"name"}, routes: []string{"DELETE /trusted-keys/{name}"}, summary: "stop trusting a key; packages already installed keep the trust they were installed with",
		run: runExtKeysRemove},
	packageVerb("enable", "start routing to an installed package"),
	packageVerb("disable", "stop routing to an installed package"),
	{words: "ext remove", args: []string{"id"}, routes: []string{"DELETE /packages/{publisher}/{name}"}, summary: "remove a package's files and settings; its accounts stay",
		run: runExtRemove},
	extSettingsCommand,
	{words: "account methods", routes: []string{"GET /login-methods"}, summary: "how each running extension can add an account: its sign-in methods and what each asks for",
		run: runAccountMethods},
	{words: "account add", aliases: []string{"add"}, args: []string{"provider"}, routes: []string{"POST /accounts", "GET /logins/{id}", "POST /logins/{id}/input", "DELETE /logins/{id}", "POST /logins/{id}/update-account"},
		summary: "add an account by signing in, following the sign-in to its end and asking for what it needs",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.id, "id", "", "the account's ID (default: a new one, acc_ and 8 hex digits)")
			fs.StringVar(&o.label, "label", "", "a name for the account (one line, at most 64 characters)")
			signInFlags(fs, o)
			fs.BoolVar(&o.quotaOnly, "quota-only", false, "only show this account's quota and route no requests to it")
			onlyHereFlag(fs, o)
			fs.BoolVar(&o.keepProxy, "keep-proxy", false, "with --login-proxy: save that proxy as the account's proxy_url, so its requests keep using it")
			updateExistingFlag(fs, o)
		},
		run: runAccountAdd},
	{words: "account login", args: []string{"id"}, routes: []string{"POST /accounts/{id}/login"},
		summary: "sign in to an account again, following the sign-in as account add does",
		flags:   signInFlags,
		run:     runAccountLogin},
	{words: "account finish", args: []string{"sign-in"}, routes: []string{"GET /logins/{id}", "GET /accounts", "POST /logins/{id}/input", "DELETE /logins/{id}", "POST /logins/{id}/update-account"},
		summary: "finish, check on or cancel a sign-in that is still running, such as one --no-wait left, following it as account add does",
		flags: func(fs *flag.FlagSet, o *opts) {
			signInValueFlag(fs, o)
			fs.BoolVar(&o.noWait, "no-wait", false, "send the values, read the sign-in once and stop, leaving it running in core")
			fs.BoolVar(&o.cancel, "cancel", false, "cancel the running sign-in in core and exit")
			updateExistingFlag(fs, o)
		},
		run: runAccountFinish},
	{words: "account remove", args: []string{"id"}, routes: []string{"DELETE /accounts/{id}"}, summary: "remove an account and its credential",
		run: runAccountRemove},
	{words: "account refresh", args: []string{"id"}, routes: []string{"POST /accounts/{id}/refresh"}, summary: "renew an account's credential now",
		run: runAccountRefresh},
	{words: "account move-to-home", args: []string{"id"}, routes: []string{"POST /accounts/{id}/move-to-home"},
		summary: "move a sign-in or an API key this pluxy holds itself to its home: your home takes it (a sign-in with its refresh token) and lends it back to this pluxy; this pluxy's own copy goes only once your home has it, and a sign-in is then refreshed only by your home",
		run:     runAccountMoveToHome},
	{words: "account set", args: []string{"id", "name=value"}, more: true, routes: []string{"PATCH /accounts/{id}"},
		summary: "change an account: disabled (true or false), only_here (true: it stays on this computer; false: it goes to your home), label (its name), add_tag or remove_tag (send one local tag name on its own, including the literal name null), priority, weight, quota_only (true: only show its quota), spend_paid_usage (true: use paid extra usage when the plan runs out), only_for (the only tools or client keys that may use it: codex,claude-code), not_for (tools or client keys kept out of it), disable_cooling, max_concurrency, request_retry, prefix, models, excluded_models, model_alias, proxy_url, headers, timeouts, settings (null resets any of these except disabled, only_here, add_tag and remove_tag), or api_key=- (reads a new API key from standard input)",
		run:     runAccountSet},
	{words: "account import", args: []string{"file"}, routes: []string{"POST /accounts/import", "POST /vertex/import", "POST /codex/import"},
		summary: "add an account from a credential file: a Google service account key (a JSON object with a private_key and a project_id) is imported as a Vertex account, a Codex auth.json (with tokens or an auth_mode) as a Codex account, any other file as a CLIProxyAPI credential file (- reads a service account key or an auth.json from standard input); to move Codex's own sign-in into pluxy, use pluxy setup use-sign-in codex",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.location, "location", "", "Vertex region for a Google service account key, such as us-central1 (default: global)")
			onlyHereFlag(fs, o)
		},
		run: runAccountImport},
	{words: "account list", routes: []string{"GET /accounts"}, summary: "every account and its state",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.provider, "provider", "", "only accounts of this provider (extension ID, such as pluxy/claude)")
			fs.Func("tag", "only accounts with this exact tag", o.setAccountTag)
			fs.StringVar(&o.health, "health", "", "only accounts in this health state, such as healthy or needs_login")
			fs.StringVar(&o.kind, "kind", "", "only accounts of this access: subscription (oauth), key (api_key), or a kind an extension defines")
		},
		run: runAccountList},
	{words: "account show", args: []string{"id"}, routes: []string{"GET /accounts/{id}"}, summary: "one account and its state",
		run: runAccountShow},
	{words: "glance", aliases: []string{"limits", "quota"}, routes: []string{"GET /glance"}, summary: "what needs you, and the quota left in each provider's pool",
		run: runGlance},
	piecesCommand,
	routeCommand(),
	{words: "chain list", routes: []string{"GET /chains"}, summary: "the fallback chains",
		run: runChainList},
	{words: "chain set", ifMatch: true, args: []string{"name", "step"}, more: true, routes: []string{"PUT /chains/{name}"},
		summary: "set a model name's fallback chain; a step is model[@provider][+kind][:account,account], where kind is the kind of access of an account: oauth (a subscription sign-in), api_key, or one an extension defines such as service_account, in lowercase letters, digits and underscores (a model with a colon, or a + and such a word at its end, ends with @: llama3:8b@; what follows the last @ is a provider only when it is an extension ID, so claude-opus-4-7@20260416 is a model)",
		run:     runChainSet},
	{words: "chain remove", ifMatch: true, args: []string{"name"}, routes: []string{"DELETE /chains/{name}"}, summary: "remove a fallback chain: the name goes back to one provider's accounts",
		run: runChainRemove},
	{words: "outage list", routes: []string{"GET /outages"}, summary: "the providers that are failing now, since when, how many requests failed, and what can answer instead",
		run: runOutageList},
	{words: "outage stand-in", args: []string{"provider", "model"}, routes: []string{"PUT /outages/{publisher}/{name}/stand-in"},
		summary: "send a failing provider's requests to another provider's model until it recovers",
		run:     runOutageStandIn},
	{words: "outage end", args: []string{"provider"}, routes: []string{"DELETE /outages/{publisher}/{name}/stand-in"}, summary: "send a failing provider's requests to it again now, without waiting until it recovers",
		run: runOutageEnd},
	{words: "session pins", routes: []string{"GET /session-pins"}, summary: "the sessions pinned to an account, and until when each pin lasts if its session sends no request",
		run: runSessionPins},
	{words: "session pin", args: []string{"session", "account"}, routes: []string{"PUT /session-pins/{session}"},
		summary: "send every request of a session to one account (its ID or public ID), for each model the account serves, until the session is unpinned or quiet for routing.session_affinity.ttl_ms; the session is the ID a coding tool sends pluxy, such as Claude Code's $CLAUDE_CODE_SESSION_ID",
		run:     runSessionPin},
	{words: "session unpin", args: []string{"session"}, routes: []string{"DELETE /session-pins/{session}"}, summary: "route a pinned session's requests as usual again",
		run: runSessionUnpin},
	accountSwitch("enable", false, "turn an account on"),
	accountSwitch("disable", true, "turn an account off"),
	{words: "account clear", args: []string{"id"}, routes: []string{"POST /accounts/{id}/cooldown/reset"}, summary: "forget what routing holds against an account",
		run: runAccountClear},
	{words: "account test", args: []string{"id"}, routes: []string{"POST /accounts/{id}/test"}, summary: "check Claude subscription quota or send one small request", readOnly: true,
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.model, "model", "", "send a request to this model even for a Claude subscription")
		},
		run: runAccountTest},
	{words: "account quota", args: []string{"id"}, routes: []string{"GET /accounts/{id}/quota"}, summary: "an account's usage windows, as its provider reports them",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.maxAge, "max-age", "", "return core's kept reading when it is at most this old, such as 2m or 120s, without asking the provider")
		},
		run: runAccountQuota},
	{words: "account use-reset", args: []string{"id", "reset"}, routes: []string{"GET /accounts/{id}/quota", "POST /accounts/{id}/resets/use"},
		summary: "spend one of an account's banked resets, which resets its usage limits and cannot be undone; account quota lists them",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.yes, "yes", false, "use the reset without asking")
			fs.StringVar(&o.requestID, "request-id", "", "the `id` a failed attempt printed, to retry it: the same id never spends a second reset")
		},
		run: runAccountUseReset},
	{words: "account quota-history", args: []string{"id"}, routes: []string{"GET /accounts/{id}/quota/history"},
		summary: "the quota readings pluxy kept of an account, oldest first, without asking its provider",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.since, "since", "", "from this time (RFC 3339) or this long ago (such as 24h or 7d)")
			fs.StringVar(&o.until, "until", "", "up to this time (RFC 3339)")
		},
		run: runAccountQuotaHistory},
	{words: "account models", args: []string{"id"}, routes: []string{"GET /accounts/{id}/models"}, summary: "the models an account serves",
		run: runAccountModels},
	{words: "model list", routes: []string{"GET /models", "GET /accounts", "GET /link"}, summary: "every model clients can ask for, and the accounts that serve it",
		run: runModelList},
	{words: "strategy list", routes: []string{"GET /routing/strategies"}, summary: "the routing strategies: core's own and those installed packages add",
		run: runStrategyList},
	{words: "model refresh", routes: []string{"POST /models/refresh"}, summary: "ask providers for their model lists again now",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.account, "account", "", "refresh only this account (default: every account)")
		},
		run: runModelRefresh},
	{words: "usage", routes: []string{"GET /usage"}, summary: "request and token totals, broken down by model, account, key, provider or device",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.since, "since", "", "from this time (RFC 3339) or this long ago (such as 24h or 7d)")
			fs.StringVar(&o.until, "until", "", "up to this time (RFC 3339)")
			fs.StringVar(&o.by, "by", "", "breakdown to show: model, account, key, provider or device (default: model)")
			fs.StringVar(&o.model, "model", "", "only this model")
			fs.StringVar(&o.account, "account", "", "only this account")
			fs.StringVar(&o.provider, "provider", "", "only this provider (extension)")
			fs.StringVar(&o.clientKey, "client-key", "", "only this client key ID")
			fs.StringVar(&o.device, "device", "", deviceFlagHelp)
			fs.StringVar(&o.failed, "failed", "", "which requests to keep, `true|false`: only failed ones (true) or only successful ones (false)")
			fs.StringVar(&o.bucket, "bucket", "", "time-series bucket size, from 1s to 24h (such as 5m or 1h)")
			fs.IntVar(&o.buckets, "buckets", 0, "number of time-series buckets, from 1 to 1440 (0 uses core's default)")
		},
		run: runUsage},
	{words: "usage events", aliases: []string{"history"}, routes: []string{"GET /usage/events"}, summary: "recorded requests, oldest first, or newest first with --before, --last or --trace",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.Func("trace", "find requests with this full trace `ID` in the history pluxy keeps", o.setTrace)
			fs.StringVar(&o.after, "after", "", "oldest first: only events with `seq` above this")
			fs.StringVar(&o.before, "before", "", "newest first: only events with `seq` below this (0 or no value for the latest page)")
			fs.IntVar(&o.limit, "limit", 0, "at most this many events (default: core's, 100)")
			fs.Var(&o.last, "last", "the newest `n` events, newest first (not with --after, --before or --limit)")
			usageFilterFlags(fs, o)
		},
		run: runUsageEvents},
	usageExportCommand,
	usageImportCommand,
	{words: "appearance", routes: []string{"GET /appearance"}, summary: "the look every panel and app window of this core follows: theme, light or dark, plan badges, density and layout",
		run: runAppearance},
	{words: "appearance set", args: []string{"name=value"}, more: true, routes: []string{"PATCH /appearance"},
		summary: "change the look, such as mode=dark, plans=metal or layout.list=cards; null puts a name back to the theme's own",
		run:     runAppearanceSet},
	{words: "theme list", routes: []string{"GET /themes"}, summary: "the selected theme, stored themes and the themes of enabled packages",
		run: runThemeList},
	{words: "theme show", args: []string{"id"}, routes: []string{"GET /themes/{publisher}/{name}", "GET /themes/{publisher}/{name}/{theme}"}, summary: "a stored or package theme's JSON",
		run: runThemeShow},
	{words: "theme add", args: []string{"file"}, routes: []string{"PUT /themes/{publisher}/{name}", "GET /themes"}, summary: "store a theme JSON file",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.id, "id", "", "theme ID (publisher/name)")
		},
		run: runThemeAdd},
	{words: "theme remove", args: []string{"id"}, routes: []string{"DELETE /themes/{publisher}/{name}", "DELETE /themes/{publisher}/{name}/{theme}"}, summary: "remove a stored theme",
		run: runThemeRemove},
	{words: "theme set", args: []string{"id"}, routes: []string{"PUT /theme"}, summary: "select a theme ID",
		run: runThemeSet},
	{words: "theme clear", routes: []string{"PUT /theme"}, summary: "clear the selected theme",
		run: runThemeClear},
}

func normalizeOptionalFlagValue(args []string, name, def string) []string {
	out := make([]string, len(args))
	copy(out, args)
	for i, a := range out {
		if a == "--" {
			break
		}
		if a == "--"+name || a == "-"+name {
			if i+1 == len(out) || strings.HasPrefix(out[i+1], "-") {
				out[i] = a + "=" + def
			}
		}
	}
	return out
}

func flagSetFor(cmd *command, o *opts) (fs *flag.FlagSet, jsonOut, verbose *bool, configPath, addr, key *string) {
	fs = flag.NewFlagSet("pluxy "+cmd.words, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch {
	case cmd.alone:
		jsonOut = fs.Bool("json", false, "print the package's ID, kind, folder and next steps as one JSON object on standard output; errors go to standard error as {\"error\":{\"code\",\"message\"}}")
		verbose, configPath, addr, key = new(bool), new(string), new(string), new(string)
	case cmd.noCore && cmd.words == "uninstall":
		jsonOut = fs.Bool("json", false, "print what was removed, kept and could not be removed as one JSON object on standard output; nothing is asked, so it needs --yes")
		configPath = fs.String("config", "", "the config file of the pluxy to take out (default: the config in pluxy's home)")
		verbose, addr, key = new(bool), new(string), new(string)
	case cmd.noCore && cmd.words == "repair":
		jsonOut = fs.Bool("json", false, "print what was wrong and what changed as one JSON object on standard output")
		configPath = fs.String("config", "", "the config file to put right (default: the config in pluxy's home)")
		verbose, addr, key = new(bool), new(string), new(string)
	case cmd.noCore:
		jsonOut = fs.Bool("json", false, "print the service's state as JSON")
		configPath = fs.String("config", "", "the config file of the pluxy the service runs (default: the config in pluxy's home)")
		verbose, addr, key = new(bool), new(string), new(string)
	default:
		jsonOut = fs.Bool("json", false, "print the API's reply body unchanged on standard output; errors go to standard error as {\"error\":{\"code\",\"message\"}}")
		configPath = fs.String("config", "", "the config file to read core's address from, and the management key for a core on this computer: the config's while it is in clear, else core's local key beside it (default: the config in pluxy's home, else the desktop app's core when pluxy's home has none)")
		verbose = fs.Bool("verbose", false, "say on standard error which core is called and where its address and key came from")
		addr = fs.String("url", "", "core's address, such as http://127.0.0.1:7589 (default: $PLUXY_URL, else from the config)")
		key = fs.String("key", "", "the management key (default: $PLUXY_MANAGEMENT_KEY, else, for a core on this computer, the config's while it is in clear, else core's local key)")
		fs.StringVar(&o.fields, "fields", "", "with --json: keep only these names of the reply, separated by commas and dotted into objects (id,health.state); a name in an array applies to each item")
	}
	if cmd.ifMatch {
		fs.StringVar(&o.ifMatch, "if-match", "", "change the config only while its version is this `hash` (the hash that pluxy config show --json or pluxy settings list --json prints); refused with exit 6 when the config changed since")
	}
	if cmd.flags != nil {
		cmd.flags(fs, o)
	}
	return fs, jsonOut, verbose, configPath, addr, key
}
