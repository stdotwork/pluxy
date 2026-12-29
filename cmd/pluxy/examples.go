package main

import (
	"fmt"
	"io"
)

type example struct{ line, what string }

func printExamples(w io.Writer, words string) {
	ex := commandExamples[words]
	if len(ex) == 0 {
		return
	}
	fmt.Fprintln(w, "\nexamples:")
	for _, e := range ex {
		fmt.Fprintf(w, "  %s\n", e.line)
		if e.what != "" {
			fmt.Fprintf(w, "      %s\n", e.what)
		}
	}
}

var commandExamples = map[string][]example{
	"mcp": {
		{"claude mcp add pluxy -- pluxy mcp", "let Claude Code's agent use pluxy's tools, for a core on this computer"},
		{"codex mcp add pluxy -- pluxy mcp", "the same for Codex"},
		{"pluxy mcp --url https://home.example:7589", "serve the tools of a core on another computer; the key comes from $PLUXY_MANAGEMENT_KEY"},
	},
	"doctor": {
		{"pluxy doctor", "find what is wrong and offer to fix it"},
		{"pluxy doctor --yes", "run the safe fixes without asking"},
		{"pluxy doctor --json", "what it found, for a script; exit 1 while something is broken"},
	},
	"undo": {
		{"pluxy undo", "say what the newest change was, and take it back once you agree"},
		{"pluxy undo --yes", "the same, without asking"},
	},
	"ask": {
		{`pluxy ask "Say hello"`, "see that pluxy works, and which account answers"},
		{`pluxy ask --model claude-sonnet-5-5 "Name three rivers"`, "ask one model"},
		{"pluxy ask < question.txt", "send what a file holds"},
	},
	"why": {
		{"pluxy why", "the last request that failed, and what to do about it"},
		{"pluxy why 414", "one request, by the number pluxy history shows"},
		{"pluxy why claude-sonnet-5-5", "the last request for a model, and why that account answered it"},
	},
	"init": {
		{"pluxy init", "write a first config with a new client key and management key, without starting core"},
		{"pluxy init -config ./config.json -port 9000", "write the config to this file, with core listening on port 9000"},
	},
	"serve": {
		{"pluxy serve", "run core with the config in pluxy's home; Ctrl-C stops it"},
		{"pluxy serve -config ./config.json -safe-mode", "run core with no extensions, to fix a config or an extension that breaks it"},
		{"pluxy serve -ext ./my-package", "run core and try a package folder for this run only"},
	},
	"status": {
		{"pluxy status", "what needs you, what is left on every account and what runs now"},
		{"pluxy status --details", "versions, the providers' processes, rules, hooks and routers"},
		{"pluxy status --json", "core's state as JSON, for a script"},
	},
	"on": {
		{"pluxy on work", "requests can use the account named Work again"},
	},
	"off": {
		{"pluxy off work", "no request uses the account named Work until pluxy on work"},
		{"pluxy off work --until reset", "leave it alone until its limit starts again"},
	},
	"use": {
		{"pluxy use work", "Work goes first; its provider's other accounts take over when it is used up"},
		{"pluxy use", "the order the accounts are used in"},
	},
	"refresh": {
		{"pluxy refresh", "read what is left on every account from the providers now"},
		{"pluxy refresh work", "only on the account named Work"},
	},
	"start": {
		{"pluxy start", "run pluxy in the background, and again after a restart of the computer where that works"},
		{"pluxy start --as process", "run it only until the computer restarts"},
	},
	"reload": {
		{"pluxy reload", "read the config file again after you edited it"},
	},
	"restart": {
		{"pluxy restart", "restart core in place to apply a new address or TLS change that waits for a restart"},
	},
	"request list": {
		{"pluxy request list", "the requests core is serving now, with the trace ID that pluxy request cancel takes"},
	},
	"events": {
		{"pluxy events --json --ready --limit 1 --type request.finished --fields type,data.id,data.model,lost", "signal readiness, then print the next finished request and stop"},
		{"pluxy events", "follow what core does, one line per event, until Ctrl-C"},
		{"pluxy events --type request.finished --json", "only finished requests, one JSON object per line, for a script"},
	},
	"notifications": {
		{"pluxy notifications", "the last notifications that packages raised, newest first"},
	},
	"request cancel": {
		{"pluxy request cancel <trace>", "stop a request that is running; <trace> is from pluxy request list"},
	},
	"config show": {
		{"pluxy config show", "the config file as core reads it, with its secrets hidden"},
	},
	"config history": {
		{"pluxy config history", "the last revisions of the config, newest first, with who changed each and when"},
	},
	"config history show": {
		{"pluxy config history show 7", "what revision 7 held, with its secrets hidden"},
	},
	"config restore": {
		{"pluxy config restore 7", "put revision 7 back; the client keys and management key stay as they are now"},
	},
	"config validate": {
		{"pluxy config validate ./config.json", "check a config file without saving it"},
		{"pluxy config show | pluxy config validate -", "check what core shows now, read from standard input"},
	},
	"config apply": {
		{"pluxy config apply ./config.json", "replace core's config file with this one and reload"},
		{"pluxy config apply ./config.json --if-match sha256:<hash>", "save only while the config still has the hash pluxy config show --json printed"},
	},
	"appearance": {
		{"pluxy appearance", "the theme, light or dark, plan badges, density and layout every window follows"},
	},
	"appearance set": {
		{"pluxy appearance set mode=dark layout.list=cards", "dark, and cards for the lists that have them, in the panel and the app"},
		{"pluxy appearance set theme=pluxy/paper plans=null", "pick a theme, and let it draw the plan badges again"},
	},
	"settings list": {
		{"pluxy settings list", "every setting with its name, value, default and what it does"},
		{"pluxy settings list routing", "only the routing settings"},
		{"pluxy settings list retry", "the settings about retries"},
	},
	"settings get": {
		{"pluxy settings get routing.max_wait_ms", "one setting's value, ready for a script"},
	},
	"settings set": {
		{"pluxy settings set routing.strategy=round-robin", "change one setting, by the name pluxy settings list prints"},
		{"pluxy settings set logs.to_file=true routing.request_retry=3", "change several settings in one go; all change or none"},
		{"pluxy settings set routing.max_wait_ms=30s logs.to_file=on", "a time and a switch in plain words"},
		{"pluxy settings set routing.max_wait_ms=null", "put a setting back to its default"},
	},
	"key list": {
		{"pluxy key list", "the client keys that tools use to call pluxy, masked, with their IDs"},
	},
	"key add": {
		{"pluxy key add", "make a new client key and print it"},
		{"pluxy key add --label sam --ends 1d --accounts work", "a key for a friend: it stops working in a day and may use only that account"},
		{"pluxy key add --label ci --if-match sha256:<hash>", "name it, and save only while the config still has the hash pluxy config show --json printed"},
	},
	"key show": {
		{"pluxy key show <id>", "print a client key in full; <id> is from pluxy key list"},
	},
	"key set": {
		{"pluxy key set <id> label=ci", "name a client key, so pluxy usage --by key shows the name"},
		{"pluxy key set <id> label=null", "take the name off"},
		{"pluxy key set <id> ends=1w", "it works for another week from now; ends=null: it no longer ends"},
		{"pluxy key set <id> accounts=work,play", "it may use only those accounts; accounts=null: every account"},
	},
	"key remove": {
		{"pluxy key remove <id>", "delete a client key so tools that use it stop working; <id> is from pluxy key list"},
	},
	"key quota list": {
		{"pluxy key quota list", "the keys that only read quota and today's usage totals, masked, with their IDs"},
	},
	"key quota add": {
		{"pluxy key quota add --label \"T3 Code on my laptop\"", "make a key an outside tool reads pluxy's quota with, and print it"},
	},
	"key quota show": {
		{"pluxy key quota show <id>", "print a quota key in full; <id> is from pluxy key quota list"},
	},
	"key quota set": {
		{"pluxy key quota set <id> label=\"T3 Code on my laptop\"", "name a quota key"},
		{"pluxy key quota set <id> label=null", "take the name off"},
	},
	"key quota remove": {
		{"pluxy key quota remove <id>", "delete a quota key so the tool that reads with it stops; <id> is from pluxy key quota list"},
	},
	"outside-tool": {
		{"pluxy outside-tool", "the address outside tools read pluxy's quota from, and whether T3 Code on this computer reads it"},
	},
	"outside-tool connect": {
		{"pluxy outside-tool connect t3code", "have T3 Code on core's computer show pluxy's quota, with a key made for it, and give its agents pluxy mcp"},
		{"pluxy outside-tool connect t3code --agent-tools=false", "the same without pluxy mcp"},
	},
	"outside-tool agent-tools": {
		{"pluxy outside-tool agent-tools t3code off", "take pluxy mcp out of T3 Code's MCP servers; it keeps reading pluxy's quota"},
		{"pluxy outside-tool agent-tools t3code on", "give T3 Code's agents pluxy mcp again"},
	},
	"outside-tool disconnect": {
		{"pluxy outside-tool disconnect t3code", "take pluxy out of T3 Code's quota sources and MCP servers, and remove its key"},
	},
	"key agent list": {
		{"pluxy key agent list", "the keys that reach pluxy's agent tools over HTTP, masked, with their IDs"},
	},
	"key agent add": {
		{"pluxy key agent add --label \"Claude Code on my laptop\"", "make a key a coding agent on another computer reaches pluxy's tools with, and print it"},
	},
	"key agent set": {
		{"pluxy key agent set <id> label=laptop", "name an agent key; <id> is from pluxy key agent list"},
	},
	"key agent show": {
		{"pluxy key agent show <id>", "print an agent key in full; <id> is from pluxy key agent list"},
	},
	"key agent remove": {
		{"pluxy key agent remove <id>", "delete an agent key so the agent that uses it stops; <id> is from pluxy key agent list"},
	},
	"key management": {
		{"pluxy key management", "say where the management key these commands use comes from"},
		{"pluxy key management --show-key", "print that key, when this computer holds it"},
	},
	"key rotate-management": {
		{"pluxy key rotate-management --show-key", "replace the management key and print the new one, once; on a terminal it asks first"},
		{"pluxy key rotate-management --yes --show-key", "the same with no question, for a script"},
	},
	"log show": {
		{"pluxy log show --limit 200", "up to 200 lines of core's log"},
		{"pluxy log show --after 1796640000", "only lines after this time, given in Unix seconds"},
	},
	"log errors": {
		{"pluxy log errors", "list the error logs core kept"},
		{"pluxy log errors <name>", "print one error log; <name> is from the list"},
	},
	"log request": {
		{"pluxy log request <trace>", "the log of one request; <trace> is from pluxy request list or pluxy usage events"},
	},
	"log clear": {
		{"pluxy log clear", "empty the main log and delete its rotated files"},
	},
	"ext list": {
		{"pluxy ext list", "installed packages with their version, state and where they came from"},
	},
	"ext available": {
		{"pluxy ext available", "every package the configured registries offer, with its trust and versions"},
	},
	"ext install": {
		{"pluxy ext install pluxy/quota-alerts", "install a package from the registries and turn it on"},
		{"pluxy ext install ./my-package", "install a folder; it shows what the package is and the digest to agree to"},
		{"pluxy ext install --sha256 <digest> ./my-package", "agree to that package with no terminal; <digest> is from the run before"},
	},
	"ext try": {
		{"pluxy ext try ./my-package", "run a package folder until core stops; pluxy ext keep keeps it"},
		{"pluxy ext try github:acme/pluxy-alerts@v0.3.0", "try the package in a GitHub release"},
	},
	"ext keep": {
		{"pluxy ext keep local/my-package", "keep a package you tried so it stays after core stops"},
	},
	"ext search": {
		{"pluxy ext search quota", "find packages whose name, publisher, title or summary has this word"},
		{"pluxy ext search --kind provider openai", "only packages that add a provider"},
	},
	"ext new": {
		{"pluxy ext new ./my-package --kind provider", "write a new package folder to start from; it needs no core"},
		{"pluxy ext new ./recent-failures --kind card", "a Home card with a test that needs no account"},
		{"pluxy ext new ./sunset --kind theme --id acme/sunset", "a theme package, with its own ID"},
	},
	"ext commands": {
		{"pluxy ext commands", "the commands installed packages add, which you run as pluxy <name>"},
	},
	"ext run": {
		{"pluxy ext run acme/alerts report", "run a package's command by naming its package"},
		{"pluxy ext run --json acme/alerts report --days 7", "pluxy's own flags go before the package; the rest goes to the command"},
	},
	"ext dev": {
		{"pluxy ext dev ./my-package", "build and try a package folder, and reload it each time a file changes"},
	},
	"ext keys": {
		{"pluxy ext keys", "the keys core trusts to vouch for packages"},
	},
	"ext keys add": {
		{"pluxy ext keys add acme ./acme.pub", "trust a key from its .pub file; packages it signed show as Verified by acme"},
	},
	"ext keys remove": {
		{"pluxy ext keys remove acme", "stop trusting a key; installed packages keep the trust they came with"},
	},
	"ext enable": {
		{"pluxy ext enable pluxy/quota-alerts", "turn an installed package on"},
	},
	"ext disable": {
		{"pluxy ext disable pluxy/quota-alerts", "turn a package off without removing it"},
	},
	"ext remove": {
		{"pluxy ext remove acme/themes", "delete a package's files; its accounts stay"},
	},
	"ext settings": {
		{"pluxy ext settings pluxy/quota-alerts", "show the settings a package declares, with their values"},
		{"pluxy ext settings pluxy/quota-alerts low_percent=15 notify_back=false", "change settings by name; all change or none"},
		{"printf '%s\\n' \"$TOKEN\" | pluxy ext settings acme/alerts webhook_token=-", "name=- reads a secret value from standard input, not the command line"},
	},
	"account methods": {
		{"pluxy account methods", "how each provider can sign in, and what each method asks for"},
	},
	"account add": {
		{"pluxy account add pluxy/claude --method subscription", "sign in to a Claude account; it prints an address to open in a browser"},
		{"printf '%s\\n' \"$ANTHROPIC_API_KEY\" | pluxy account add pluxy/claude --method api_key", "add an API key account; the key comes in on standard input"},
		{"printf '%s\\n' \"$OPENROUTER_API_KEY\" | pluxy account add pluxy/openai-compatible --input base_url=https://openrouter.ai/api/v1", "add a service that speaks the OpenAI API; --input gives a value that is not a secret"},
	},
	"account login": {
		{"pluxy account login work", "sign in again to an account whose sign-in ran out"},
		{"pluxy account login work --no-wait", "print the address to open and stop; the sign-in finishes in core (exit 7)"},
	},
	"account finish": {
		{"pluxy account finish login-3 --input redirect_url=\"http://localhost:1455/auth/callback?code=...&state=...\"", "finish a browser sign-in that --no-wait left running, with the address the browser ended on"},
		{"pluxy account finish login-3 --no-wait", "read a sign-in once: exit 0 when it is done, 7 while it still waits"},
	},
	"account remove": {
		{"pluxy account remove work", "delete an account and its credential"},
	},
	"account refresh": {
		{"pluxy account refresh work", "renew an account's credential now"},
	},
	"account move-to-home": {
		{"pluxy account move-to-home work", "move this pluxy's own sign-in to its home, which lends it back here"},
	},
	"account set": {
		{"pluxy account set work label=\"Work laptop\" priority=10", "give an account a name and routing priority"},
		{"pluxy account set work add_tag=Work", "tag an account on this computer (remove_tag=Work takes the tag off)"},
		{"pluxy account set work priority=null", "null puts a setting back to its default"},
		{"pluxy account set work only_for=codex", "only Codex may use the account; only_for=null: every tool again"},
	},
	"account import": {
		{"pluxy account import ./vertex-key.json", "add an account from a Google service account key or a CLIProxyAPI credential file"},
		{"cat ./vertex-key.json | pluxy account import -", "read a service account key from standard input"},
		{"pluxy account import ./auth.json", "add a copy of a Codex sign-in (Codex keeps renewing its own)"},
	},
	"account show": {
		{"pluxy account show work", "one account's name, access, health, quota and what to do about it"},
		{"pluxy account show work --json --fields account.health.state", "just its health state, for a script"},
	},
	"glance": {
		{"pluxy glance", "how many accounts need you, and the quota left in each provider's pool"},
	},
	"pieces": {
		{"pluxy pieces home.card", "pieces extensions contribute to your home cards, and suggested packages"},
		{"pluxy pieces account.detail --account acc_3f2a9c1b --json", "pieces for one account as JSON"},
	},
	"account list": {
		{"pluxy account list --health needs_login --json --fields accounts.id", "the IDs of the accounts that need a sign-in, for a script"},
		{"pluxy account list --tag Work", "accounts tagged Work across all providers"},
		{"pluxy account list --provider pluxy/claude --kind subscription", "only one provider's subscription accounts"},
		{"pluxy account list", "every account with its state, why it is out of service and how to fix it"},
	},
	"route": {
		{"pluxy route claude-sonnet-5-5", "the accounts a request for this model would try now, in order"},
		{"pluxy route gpt-5.2-codex --for codex", "the same for the requests Codex sends, with the accounts kept for other tools left out"},
	},
	"outage list": {
		{"pluxy outage list", "the providers that are failing now"},
	},
	"outage stand-in": {
		{"pluxy outage stand-in pluxy/claude gpt-6.1", "let a Codex model answer until Claude recovers"},
	},
	"outage end": {
		{"pluxy outage end pluxy/claude", "send Claude's requests to Claude again"},
	},
	"chain list": {
		{"pluxy chain list", "the fallback chains"},
	},
	"chain set": {
		{"pluxy chain set claude-sonnet-5-5 claude-sonnet-5-5@pluxy/claude gpt-6.1@pluxy/codex", "when Claude cannot answer, fall back to Codex"},
		{"pluxy chain set claude-sonnet-5-5 claude-sonnet-5-5+oauth claude-sonnet-5-5+api_key", "use subscriptions first, then any API key account for that model"},
		{"pluxy chain set claude-sonnet-5-5 claude-sonnet-5-5:acc_3f2a9c1b,acc_a81d5c20", "a step can name the accounts to use"},
	},
	"chain remove": {
		{"pluxy chain remove claude-sonnet-5-5", "remove a fallback chain"},
	},
	"session pins": {
		{"pluxy session pins", "the pinned sessions and their accounts"},
	},
	"session pin": {
		{"pluxy session pin \"$CLAUDE_CODE_SESSION_ID\" acc_3f2a9c1b", "keep this Claude Code session on one account"},
	},
	"session unpin": {
		{"pluxy session unpin \"$CLAUDE_CODE_SESSION_ID\"", "let routing choose this session's account again"},
	},
	"account enable": {
		{"pluxy account enable work", "turn an account on"},
	},
	"account disable": {
		{"pluxy account disable work", "turn an account off so requests skip it"},
		{"pluxy account disable work --until tomorrow", "turn it off for today; it is on again by itself tomorrow"},
	},
	"account clear": {
		{"pluxy account clear work", "forget a cooldown or refusal routing holds against an account"},
	},
	"account test": {
		{"pluxy account test work", "send one small request through an account to see if it works"},
		{"pluxy account test work --model gpt-6.1", "ask a particular model"},
	},
	"account quota": {
		{"pluxy account quota work", "how much of its limits an account has used, as its provider reports"},
	},
	"account use-reset": {
		{"pluxy account use-reset work 3f6c1a9e", "spend a banked reset after being asked; the id is the one account quota lists"},
		{"pluxy account use-reset work 3f6c1a9e --yes --request-id 0b1c2d3e4f5a", "retry an attempt whose outcome was unknown, without asking"},
	},
	"account quota-history": {
		{"pluxy account quota-history work", "the quota readings pluxy kept of an account, oldest first"},
		{"pluxy account quota-history work --since 24h", "only the last day's readings"},
	},
	"account models": {
		{"pluxy account models work", "the models an account serves"},
	},
	"model list": {
		{"pluxy model list", "every model clients can ask for, and the accounts that serve it"},
	},
	"strategy list": {
		{"pluxy strategy list", "the routing strategies, which one is selected and what each does"},
	},
	"model refresh": {
		{"pluxy model refresh", "ask every provider for its model list again now"},
		{"pluxy model refresh --account work", "ask for one account's list only"},
	},
	"usage": {
		{"pluxy usage", "request and token totals per model"},
		{"pluxy usage --since 7d --by account", "totals per account over the last 7 days"},
	},
	"usage events": {
		{"pluxy usage events --limit 20", "20 recorded requests, oldest first"},
		{"pluxy usage events --trace 20261109061500-3f9a0c2e5b7d4e18", "the requests with this trace ID, newest first"},
		{"pluxy usage events --failed true --since 24h", "only requests that failed in the last 24 hours"},
		{"pluxy usage events --error-code rate_limit --since 24h", "only requests that failed with that error code"},
	},
	"usage export": {
		{"pluxy usage export --since 7d", "the last 7 days of requests as CSV on standard output; redirect it to a file"},
		{"pluxy usage export --format jsonl", "every kept record as JSON lines, which pluxy usage import reads"},
	},
	"usage import": {
		{"pluxy usage import usage.jsonl", "add the records of a pluxy usage export --format jsonl file"},
		{"pluxy usage import --url http://10.0.0.5:7589 usage.jsonl", "send them to a core on another computer; its key is in PLUXY_MANAGEMENT_KEY"},
	},
	"theme list": {
		{"pluxy theme list", "the selected theme, stored themes and those of enabled packages"},
	},
	"theme show": {
		{"pluxy theme show acme/sunset", "print a theme's JSON"},
	},
	"theme add": {
		{"pluxy theme add ./sunset.json --id acme/sunset", "store a theme file under this ID"},
	},
	"theme remove": {
		{"pluxy theme remove acme/sunset", "remove a stored theme"},
	},
	"theme set": {
		{"pluxy theme set acme/sunset", "select a theme for the panel and the desktop app"},
	},
	"theme clear": {
		{"pluxy theme clear", "go back to the default theme"},
	},
	"setup": {
		{"pluxy setup", "on a terminal: start pluxy, sign in and connect your coding tools, asking at each step"},
		{"pluxy setup --yes --json", "for scripts and agents: do the same with no questions; it lists what needs a person"},
		{"pluxy setup --yes --pick pluxy/openai-compatible", "set up for a service you reach with a base URL and an API key; it then names the pluxy account add command that takes the key"},
		{"pluxy setup --yes --cpa switch --tool claude-code", "also move from the CLIProxyAPI found here, and connect only Claude Code"},
	},
	"setup skip": {
		{"pluxy setup skip tools", "stop asking about a setup step: switch, install, accounts or tools"},
	},
	"setup use-sign-in": {
		{"pluxy setup use-sign-in codex", "move Codex's sign-in on core's computer into pluxy and point Codex at pluxy"},
	},
	"setup scan": {
		{"pluxy setup scan", "look again for coding tools, sign-ins and an existing CLIProxyAPI setup"},
	},
	"setup apply": {
		{"pluxy setup apply --yes", "install and turn on the suggested packages without asking"},
		{"pluxy setup apply --pick pluxy/claude --pick pluxy/codex", "install only these packages"},
		{"pluxy setup apply --yes --sha256 <digest>", "also agree to an unverified pick; <digest> is from the run that refused it"},
	},
	"setup done": {
		{"pluxy setup done", "mark first-run setup finished"},
	},
	"import cpa": {
		{"pluxy import cpa ~/cliproxyapi/config.yaml --dry-run", "see what bringing a CLIProxyAPI setup across would do, and change nothing"},
		{"pluxy import cpa ~/cliproxyapi/config.yaml", "bring its accounts and settings across"},
	},
	"tool list": {
		{"pluxy tool list", "list the coding tools pluxy knows, whether each is on this computer and connected, and the model it starts with"},
		{"pluxy tool list --json", "the same as JSON, for a script"},
	},
	"tool show": {
		{"pluxy tool show claude-code", "print what to paste into Claude Code's config to point it at pluxy"},
		{"pluxy tool show codex --model gpt-6.1", "the same for Codex, starting with this model"},
	},
	"tool connect": {
		{"pluxy tool connect claude-code", "point Claude Code on this computer at pluxy; the old settings are kept"},
		{"pluxy tool connect codex --model gpt-6.1", "connect Codex, starting with this model"},
		{"pluxy tool connect --all", "point every connected tool that still has pluxy's old address at the current one"},
		{"pluxy tool connect codex --agent-tools=false", "connect Codex without adding pluxy mcp as its MCP server"},
	},
	"tool update": {
		{"pluxy tool update claude-code", "show what the update pluxy offers would change in Claude Code's settings"},
		{"pluxy tool update claude-code --yes", "make those changes"},
		{"pluxy tool update claude-code --undo", "put the settings back as they were before the last update"},
	},
	"tool agent-tools": {
		{"pluxy tool agent-tools claude-code off", "take pluxy mcp out of Claude Code's MCP servers and permissions; it stays connected"},
		{"pluxy tool agent-tools codex on", "add pluxy mcp to Codex again, its read-only tools approved"},
	},
	"tool disconnect": {
		{"pluxy tool disconnect claude-code", "put Claude Code's settings back as they were"},
	},
	"tool test": {
		{"pluxy tool test claude-code", "check Claude Code's saved settings and send one small request inside pluxy"},
		{"pluxy tool test claude-code --model claude-sonnet-5-5", "test this model with the saved key if you use a local forwarder"},
		{"pluxy tool test codex --key-id <id>", "test a key from pluxy key list even without a saved connection"},
	},
	"switch cpa": {
		{"pluxy switch cpa --dry-run", "say what moving from CLIProxyAPI to pluxy would do, and change nothing"},
		{"pluxy switch cpa ~/cliproxyapi/config.yaml --yes", "switch with no question, using this CLIProxyAPI config"},
	},
	"switch back": {
		{"pluxy switch back --dry-run", "say what undoing the switch would do, and change nothing"},
		{"pluxy switch back --yes", "hand everything back to CLIProxyAPI with no question"},
	},
	"ext update": {
		{"pluxy ext update --check", "list the updates the registries offer; install nothing"},
		{"pluxy ext update", "install every update offered"},
		{"pluxy ext update --sha256 <digest> acme/themes", "update one package that is unverified; <digest> is from the run that refused it"},
	},
	"ext rollback": {
		{"pluxy ext rollback acme/themes", "go back to the version before the last update"},
	},
	"ext pin": {
		{"pluxy ext pin acme/themes", "keep a package at its version; it is never offered an update"},
		{"pluxy ext pin acme/themes@1.2.0", "install that version first, then keep it"},
	},
	"ext unpin": {
		{"pluxy ext unpin acme/themes", "let a pinned package be offered updates again"},
	},
	"network setup": {
		{"pluxy network setup", "set up access from a phone or another computer in the panel"},
	},
	"alerts": {
		{"pluxy alerts", "show the alert rules and whether a webhook is connected"},
	},
	"alerts set": {
		{"pluxy alerts set", "replace the alert settings with the JSON on standard input"},
	},
	"alerts test": {
		{"pluxy alerts test", "send a test to the saved alert address"},
	},
	"spending": {
		{"pluxy spending", "show the spend limits and what has been spent"},
	},
	"spending set": {
		{"pluxy spending set", "replace the spend limits with the JSON on standard input"},
	},
	"panel": {
		{"pluxy panel", "open the web panel in your browser, already signed in"},
		{"pluxy panel --print", "print the sign-in link in place of opening it; it works once, for a minute, on this computer"},
	},
	"panel sessions": {
		{"pluxy panel sessions", "see signed-in browsers and recent failed sign-ins"},
	},
	"panel sign-out": {
		{"pluxy panel sign-out ABCDEFGHIJKLMNOPQRSTUVWXYZ", "end one browser session using its ID from pluxy panel sessions"},
	},
	"repair": {
		{"pluxy repair", "put back the last settings that worked, or leave a port another program took, so pluxy can start"},
		{"pluxy repair --json", "the same, with what changed as JSON"},
	},
	"service install": {
		{"pluxy service install", "keep pluxy running in the background: it starts at boot (Linux, systemd) or when you sign in (Windows)"},
	},
	"service status": {
		{"pluxy service status", "whether the background service is installed, running and answering"},
		{"pluxy service status --json", "the same as JSON, for a script"},
		{"pluxy service status --brief", "one line to copy without paths, addresses or logs"},
	},
	"service start": {
		{"pluxy service start", "start the installed background service"},
	},
	"service stop": {
		{"pluxy service stop", "stop it until the next start or boot"},
	},
	"service restart": {
		{"pluxy service restart", "restart it, for example after pluxy was updated"},
	},
	"service run": {
		{"pluxy service run", "what the Windows sign-in task runs: core, started again whenever it stops; pluxy service install sets that up"},
	},
	"stop": {
		{"pluxy stop", "stop pluxy on this computer: its background service, else its process"},
	},
	"update": {
		{"pluxy update --check", "say whether a newer pluxy is out; install nothing"},
		{"pluxy update", "install the newest pluxy and restart core once the requests it serves have finished"},
		{"pluxy update --rollback", "go back to the version the last update replaced"},
	},
	"uninstall": {
		{"pluxy uninstall", "list what it will do and ask, then take pluxy off this computer"},
		{"pluxy uninstall --yes", "ask nothing: put back the coding tools, remove the service and the extensions, delete pluxy's config and sign-ins"},
		{"pluxy uninstall --yes --keep-data", "the same, but keep the config, sign-ins, usage and logs"},
	},
	"service remove": {
		{"pluxy service remove", "stop and take out the background service; config, accounts and logs stay"},
	},
}
