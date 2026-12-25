# Writing a package

A package adds something to pluxy: a provider, themes, rules, hooks, a listener, a routing strategy
or virtual model, UI pieces or commands. This guide shows how to build, test and ship each kind. The
wire contract and every limit are in [protocol.md](../reference/protocol.md).

## What a package is

A package is a folder with a manifest, `pluxy-extension.json`, at its top. The manifest names the
package and says what it adds. Core installs, enables, disables and removes packages while it keeps
running.

| Kind | What it adds | Runs a program |
| --- | --- | --- |
| [Provider](#providers) | Model requests to one kind of upstream service, and signing in to its accounts | yes |
| [Theme](#themes) | Theme files for the panel and the desktop app | no |
| [Rules](#rules) | Edits core makes itself on requests, replies and upstream headers, such as removing API keys | no |
| [Hook](#hooks) | Code core calls at points in a request, to refuse it, change it or watch it | yes, kept running |
| [Listener](#listeners) | Code that gets the events core publishes and calls core back | yes, kept running |
| [Routing](#routing) | A strategy that picks the account for a request, or a virtual model such as `auto` that picks the real model | yes, kept running |
| [UI pieces](#ui-pieces) | Cards, meters, lists and charts on the panel's and the app's pages | only for data the program gives |
| [Commands](#commands) | Named commands that run on core's machine, for people and agents | yes, started per run |

One package can add several of these. A package that only adds themes, rules or core-sourced pieces
has no program, so installing it starts no process.

Programs are usually written in Go with pluxy's SDK, `github.com/stdotwork/pluxy/sdk`, but any
language that can listen on a Unix socket and write length-prefixed JSON works
([protocol.md](../reference/protocol.md)).

## Quick start

You need a pluxy core running on this computer, and Go for a package with a program.

```bash
pluxy ext new ./my-provider --kind provider
cd my-provider
pluxy ext dev .
```

`pluxy ext new` writes a Go module: a provider (`main.go`) that answers one model,
`my-provider-model`, with a fixed reply; its manifest; and a test that runs pluxy's conformance kit.
The package's ID is `local/my-provider`; `--id acme/my-provider` gives it another.

`pluxy ext dev .` builds the program, installs the folder as a trial and prints the program's log
lines as it writes them. Give the provider an account in core's config:

```json
{"extensions": {"local/my-provider": {"accounts": [{"id": "my-provider"}]}}}
```

Ask for `my-provider-model` from any client and you get the fixed reply. Change the reply in
`main.go` and save: `pluxy ext dev` rebuilds the program and reloads only that package, and the next
request gets the new reply. When the build fails, it prints the compiler's errors and the last good
build keeps running. Ctrl-C removes the package from core.

`--kind` also takes `theme`, `rules`, `hook`, `router` and `command`. Each writes a working package of
that kind, and prints what to try next.

## The manifest

```json
{
  "manifest_version": 2,
  "id": "acme/themes",
  "version": "1.0.0",
  "title": "Acme themes",
  "summary": "A dark theme called Dusk.",
  "contributes": {"themes": ["themes/*.json"]}
}
```

- `manifest_version` is 2, the format that has `contributes`.
- `id` is `publisher/name`, in lower-case letters, digits, `-` and `.`. Pick a publisher name of your
  own.
- `version` is yours to choose. Core installs a release by its exact version, so every change needs a
  new one.
- `title` and `summary` are what people see in `pluxy ext available` and `pluxy ext list`: a few
  words, and one sentence.
- `contributes` lists what the package adds, by kind.
- A package with a program adds `protocol` (`[0]`) and `programs`, the program's path for each
  platform, keyed `GOOS/GOARCH`.
- `requires.core` is the oldest core the package runs on. `permissions` lists what a program may read
  and do through core ([Listeners](#listeners)).

Core checks the manifest before it installs anything, and refuses a key under `contributes` it does
not know, so a misspelled kind is an error rather than a package that silently adds nothing. Every
field is in [protocol.md](../reference/protocol.md).

## Settings

A package with a program can declare settings in its manifest's `config`: a schema of plain fields
(text, whole numbers, numbers, true or false) that the panel shows as a form, that
`pluxy ext settings` and `PATCH /extensions/{id}/config` change
([management-api.md](../reference/management-api.md)). A Go program gets their values with
`Configure`:

```go
err := sdk.Serve(sdk.Extension{
	ID:       os.Getenv(protocol.EnvExtensionID),
	Version:  "0.3.0",
	Generate: generate,
	Configure: func(ctx context.Context, settings json.RawMessage) error {
		var s struct {
			Threshold int `json:"threshold"`
		}
		if err := json.Unmarshal(settings, &s); err != nil {
			return err
		}
		threshold.Store(int64(s.Threshold))
		return nil
	},
})
```

- Core calls `Configure` when it starts the program, before any request, and again with all of the
  settings each time someone changes them. The object holds each setting's stored value, or its
  `default`.
- Values the schema marks `writeOnly`, such as a key, are included: keep them out of what the program
  prints. Core treats a text setting as `writeOnly` when its name says it is a secret (`api_key`,
  `client_secret`, `password`, `access_token`), unless it has an `enum`. A `writeOnly` value must be
  at least 8 bytes, so core can always remove it from the program's output.
- When `Configure` returns an error at the start, core does not use the program; when it returns one
  later, core restarts the program.
- A program that has had no requests for `idle_stop_ms` is stopped; a change made meanwhile reaches it
  when it next starts.

## Themes

The smallest package is a theme, with no program:

```
acme-themes/
  pluxy-extension.json
  themes/
    dusk.json
```

Use the manifest above, and write `themes/dusk.json`:

```json
{
  "theme_version": 0,
  "id": "acme/dusk",
  "name": "Dusk",
  "appearance": "dark",
  "tokens": {"color.accent": "#e0a050", "color.bg": "#1b1712"}
}
```

Each theme file is one JSON object of at most 256 KiB, named with 1 to 64 characters from `a-z`,
`0-9` and `-`, then `.json`. A package holds at most 32 themes. Core reads only `name`, which
`pluxy theme list` shows; the UI reads the rest, and `ui/kit/theme/contract.ts` lists the tokens a
theme can set. The theme's ID is the package's ID and the file's name: `acme/themes/dusk`.

```bash
pluxy ext install ./acme-themes
pluxy theme list
pluxy theme set acme/themes/dusk
```

`pluxy theme list` shows `acme/themes/dusk` with the source `package`. A package's themes are read
only: `pluxy theme remove acme/themes/dusk` is refused. Disabling the package takes its themes out of
the list, and `pluxy ext enable` brings them back. When the selected theme was one of the package's,
disabling or removing it clears the selection, and the default theme is used.

## Rules

Rules are patterns core looks for in requests and replies, with what to do about a match. pluxy's
Secret guard (`extensions/secret-guard/pluxy-extension.json`) is a rules package that removes API
keys and access tokens from requests before they leave the computer. Here is a smaller one that
stops any request holding a private key, and tells the upstream which client sent it:

```json
{
  "manifest_version": 2,
  "id": "acme/key-stop",
  "version": "1.0.0",
  "title": "Private key stop",
  "summary": "Refuses requests that hold a private key.",
  "contributes": {
    "rules": [
      {"id": "pem", "phase": "request", "match": "-----BEGIN [A-Z ]{0,20}PRIVATE KEY-----",
       "refuse": "the request holds a private key; remove it and send again", "on_error": "refuse"},
      {"id": "tag", "phase": "attempt", "set_headers": {"X-Acme-Client": "pluxy"}}
    ]
  }
}
```

```bash
pluxy ext install ./key-stop
pluxy status
```

A request whose text holds a PEM private key is now refused with status 400 and the message
`Private key stop refused this request: the request holds a private key; remove it and send again`,
in every client format, before it reaches any account; the reply names the package in its
`X-Pluxy-Refused-By` header. Every upstream request carries `X-Acme-Client: pluxy`. `pluxy status`
lists each rule with how often it ran and matched.

A rule's pattern must:

- start with at least 3 fixed characters, so core can find candidates fast;
- give every repeat an upper bound, so a match is at most 256 bytes (`{20,250}`, not `+` or `*`);
- say with `on_error` what happens to a request when the package's rules cannot finish within their
  time budget (`rules_budget_ms`, 50 milliseconds by default): `pass` lets it through with the edits
  made so far, `refuse` refuses it.

Core refuses a package whose rule breaks a limit, at install, with the reason. Phases, limits and
matching are in [protocol.md](../reference/protocol.md#rules).

## Hooks

When deciding needs code, the package brings a program, and core calls it at the points the manifest
names. This package refuses any request whose last message names a production database host:

```json
{
  "manifest_version": 2,
  "id": "acme/prod-stop",
  "version": "1.0.0",
  "title": "Production stop",
  "summary": "Refuses requests that name the production database.",
  "protocol": [0],
  "programs": {"linux/amd64": "prod-stop", "darwin/arm64": "prod-stop"},
  "contributes": {
    "hooks": [
      {"id": "no-prod", "phase": "request", "mode": "gate", "fields": ["messages.last"],
       "budget_ms": 100, "on_error": "pass"}
    ]
  }
}
```

The program is a Go module that requires `github.com/stdotwork/pluxy`, with a handler for each hook:

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func noProd(ctx context.Context, call *sdk.HookCall) (*sdk.HookResult, error) {
	var last struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(call.Fields["messages.last"], &last); err != nil {
		return nil, err
	}
	for _, part := range last.Content {
		if strings.Contains(part.Text, "db.prod.acme.internal") {
			return sdk.Refuse(403, "prod_host", "this request names the production database; use staging"), nil
		}
	}
	return sdk.Continue(), nil
}

func main() {
	err := sdk.Serve(sdk.Extension{
		ID:      os.Getenv(protocol.EnvExtensionID),
		Version: "1.0.0",
		Hooks:   map[string]sdk.HookHandler{"no-prod": noProd},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

```bash
go build -o prod-stop .
pluxy ext install .
pluxy status
```

A request whose last message holds `db.prod.acme.internal` is now refused with status 403 and the
message `Production stop refused this request: this request names the production database; use
staging`, before it reaches any account. Core keeps the program running while the package is
enabled, and `pluxy status` lists the hook with its calls, refusals, timeouts and p50 and p99 time.

- `phase` and `mode` say when core calls the hook and what it may answer. A `request` gate runs after
  core has read the request and may refuse it. A `request` transform gets the client's body before
  core reads it and may replace it. An `attempt` hook runs before each try on an account and may skip
  the account or set upstream headers. A `reply` hook sees the reply's events without holding them
  up. An `observe` hook is never waited on.
- `fields` names the parts of the request the hook is sent; a hook gets nothing it does not ask for.
- `budget_ms` is how long core waits (200 by default), and `on_error` what happens to the request
  when the hook fails, is too slow or its program is not running: `pass` lets it through unchecked,
  `refuse` refuses it. When a hook fails 5 times within a minute, core stops calling it for 30
  seconds and applies `on_error` straight away.

The phases, fields and frames are in [protocol.md](../reference/protocol.md#hooks).

## Listeners

A listener runs when something happens: core sends the program the events it publishes (a request
ended, core read an account's quota, a setting changed), and the program can call core back to read
accounts and quota, keep state of its own, and raise notifications. Quota alerts
([`extensions/quota-alerts`](../../extensions/quota-alerts)), which comes with pluxy, warns when an
account's limit is running low, when it is used up and when it is back.

```json
{
  "manifest_version": 2,
  "id": "pluxy/quota-alerts",
  "version": "0.1.0",
  "title": "Quota alerts",
  "summary": "Tells you when an account's limit is running low, when it is used up, and when it is back.",
  "protocol": [0],
  "programs": {"linux/amd64": "quota-alerts", "darwin/arm64": "quota-alerts"},
  "permissions": ["quota.read", "notify"],
  "config": {
    "version": 0,
    "schema": {
      "type": "object",
      "properties": {
        "low_percent": {"type": "integer", "title": "Warn when this percent or less of a limit is left",
                        "minimum": 1, "maximum": 99, "default": 20}
      }
    }
  },
  "contributes": {"events": ["quota.updated"]}
}
```

- `contributes.events` lists the event types the program wants. `quota.updated` comes each time core
  reads an account's quota. The types and their data are in
  [protocol.md](../reference/protocol.md#listening-to-events).
- `permissions` lists what the program may do. `quota.updated` and the `quota.get` host call need
  `quota.read`; `notify` needs `notify`. Core refuses a package that listens to an event without its
  permission, and answers a host call the manifest does not allow with `permission_denied`. List only
  what the program uses.
- Core keeps a listener's program running while the package is enabled.

```go
err := sdk.Serve(sdk.Extension{
	ID:        "pluxy/quota-alerts",
	Version:   "0.1.0",
	Configure: a.configure,
	Events:    a.event,
	Attached:  a.attached,
})
```

`Events` gets each event of the listed types, one at a time and in the order core published them:

```go
func (a *alerts) event(ctx context.Context, ev protocol.Event) {
	var r protocol.QuotaReading
	if err := json.Unmarshal(ev.Data, &r); err != nil {
		return
	}
	a.apply(ctx, sdk.HostFrom(ctx), r)
}
```

- The SDK calls `Events` on a goroutine of its own, so a handler that waits for a host call does not
  stop the connection from reading core's answers.
- Core never waits for a listener. The SDK keeps up to 1024 events for a slow handler, drops the
  rest, and adds how many it dropped to the next event's `Lost`. Keep a handler quick, and read what
  you need again with a host call when `Lost` is above 0.
- `ctx` ends when the connection closes. `sdk.HostFrom(ctx)` returns the `*sdk.Host` that makes host
  calls. A panic in the handler is logged, and the next event is delivered.

Core sends no event while the program is not running, so a listener that must not miss a reading
reads the current state when it starts. `Attached` runs once the program is ready, and its `ctx` ends
with the connection, so it suits startup reads and background loops:

```go
func (a *alerts) attached(ctx context.Context, h *sdk.Host) {
	readings, err := h.Quota(ctx, "")
	if err != nil {
		return
	}
	for _, r := range readings {
		a.apply(ctx, h, r)
	}
}
```

`*sdk.Host` has one method for each host call (`StateGet`, `StatePut`, `StateDelete`, `StateList`,
`Accounts`, `AccountModels`, `Quota`, `RefreshQuota`, `Usage`, `Notify`, `Generate`, `ResetRouting`,
`Emit`) and `Call` for any other method by name. Their permissions, limits and errors are in
[protocol.md](../reference/protocol.md#host-calls).

- A call fails with an `*llm.Error`. Its `Code` is `permission_denied` when the manifest does not
  allow the method, `rate_limit` when the program calls too often, and `unavailable` when core cannot
  answer, the connection has closed, or the call is made before core was told the program is ready
  (in the first call of `Configure`).
- A call stops waiting when its `ctx` ends; core's late answer is dropped. A program may have 16 calls
  waiting; core answers a 17th with `rate_limit`.

```go
_, err := h.Notify(ctx, protocol.Notify{
	Title: "Running low",
	Tone:  protocol.ToneWarn,
	Body:  "alpha-1: 15% of the 5-hour limit left, resets 14:05 UTC.",
})
```

**State that survives a restart.** A program that starts again does not remember what it said. Quota
alerts stores, under a key for each account and limit, the level it alerted at and the limit's
`resets_at`, with `StatePut`; core keeps this state while the package is off and across upgrades. On
each reading it reads the key with `StateGet` and:

- alerts again only for a higher level in the same window, or the same level in a new window (a
  different `resets_at`);
- deletes the key with `StateDelete` when the part left is above `low_percent`, so the next drop
  alerts again;
- calls `Notify` before `StatePut`, so an alert that failed is tried again on the next reading.

## Routing

Core already routes: it keeps a conversation on its account, spends the limit that resets soonest
first, cools down an account that fails and moves on. A routing package changes one decision and
nothing else.

**A strategy** chooses which account takes a request. This one uses first the account furthest ahead
of its weekly plan ([`examples/weekly-pacing`](../../examples/weekly-pacing) is the whole package):

```json
{
  "manifest_version": 2,
  "id": "acme/weekly-pacing",
  "version": "1.0.0",
  "title": "Weekly pacing",
  "summary": "Spends each account's weekly limit on schedule.",
  "protocol": [0],
  "programs": {"linux/amd64": "weekly-pacing", "darwin/arm64": "weekly-pacing"},
  "contributes": {
    "routing": {
      "strategies": [{"id": "weekly", "title": "Weekly pacing", "summary": "Uses first the account furthest ahead of its weekly plan."}]
    }
  }
}
```

The program gets the accounts core would choose between, each with its last quota reading, and
answers their IDs, best first:

```go
err := sdk.Serve(sdk.Extension{
	ID:      os.Getenv(protocol.EnvExtensionID),
	Version: "1.0.0",
	Strategies: map[string]sdk.StrategyHandler{
		"weekly": func(ctx context.Context, call *sdk.StrategyCall) (*sdk.StrategyResult, error) {
			order := make([]string, 0, len(call.Candidates))
			for _, c := range byHeadroom(call.Candidates) {
				order = append(order, c.ID)
			}
			return &sdk.StrategyResult{Order: order, Valid: time.Second}, nil
		},
	},
})
```

`Valid` lets core reuse the order for a second while the same accounts are free. Install the
package, then pick the strategy, as a person would in Settings › Routing:

```bash
pluxy ext install ./weekly-pacing
pluxy strategy list
pluxy settings set routing.strategy=acme/weekly-pacing/weekly
```

Core asks the strategy only when there is a choice: two or more free accounts of the highest
priority, for a request whose conversation is not already kept on one account. When the program
fails or answers too late (`budget_ms`, 200 by default), core routes that request its own way and
counts it; `pluxy status` shows how often.

**A virtual model** is a model name that clients see in their model lists, such as `auto`. For each
request to it, the program names the real models to try, in order:

```json
"contributes": {
  "routing": {
    "models": [{"id": "auto", "title": "Auto", "summary": "Picks a strong or a fast model.", "needs": ["prompt"]}]
  }
}
```

```go
VirtualModels: map[string]sdk.VirtualModelHandler{
	"auto": func(ctx context.Context, call *sdk.VirtualModelCall) (*sdk.VirtualModelResult, error) {
		pick := "claude-sonnet-5-5"
		if call.Reason == protocol.RouteUser && strings.Contains(strings.ToLower(call.Prompt), "refactor") {
			pick = "claude-opus-5-5"
		}
		if call.Reason != protocol.RouteUser && call.Previous != "" {
			pick = call.Previous
		}
		return &sdk.VirtualModelResult{Targets: []string{pick, "claude-sonnet-5-5"}}, nil
	},
},
```

- Core tries the targets as that request's fallback chain.
- `call.Reason` is `continuation` when the same conversation asks again and `retry` when its last
  request failed, so a router can stay on one model for a conversation (its prompt cache belongs to
  that model) and switch after a failure. `State` in the result comes back in the conversation's next
  call.
- `needs: ["prompt"]` sends the program the text of the last user message; without it, the program
  sees nothing of what is asked.
- When the program fails, the request fails with `router_failed` and the package's name, unless the
  model declares a `fallback` model.

[`examples/auto`](../../examples/auto) is a whole package. `pluxy ext new --kind router` writes one
with a strategy and a virtual model to start from.

## UI pieces

A piece is a small part of a page, such as a card on Home, that the panel and the app draw for your
package with their own components and theme. You declare it in the manifest and say where its data
comes from: core, for numbers core already has (your rules' and hooks' counts, quota), or your
program. [`examples/pieces`](../../examples/pieces) is a program with one card on Home:

```json
"contributes": {
  "pieces_version": 0,
  "pieces": [
    {"slot": "home.card", "id": "draws", "title": "Card draws",
     "summary": "How many times pluxy asked this program for the card's data.", "shape": "stat"}
  ]
}
```

- `slot` is where it goes: `home.card`, `account.detail`, `usage.chart`, `request.detail`,
  `extension.detail`, `tools.connection`, or `tray` (a line in the desktop app's tray menu,
  `stat` only).
- `shape` is how it is drawn: `stat`, `meters`, `list`, `chart` or `annotations`.
- With no `source`, the data comes from the program. A rules package with no program can show its
  own counts instead, with `"source": "counter"` and a `counter` such as `rule_matches`.

The program gives the data with `Pieces`, by the piece's `id`, in the declared shape:

```go
err := sdk.Serve(sdk.Extension{
	ID:      os.Getenv(protocol.EnvExtensionID),
	Version: "0.1.0",
	Pieces: map[string]sdk.PieceHandler{
		"draws": func(context.Context, *sdk.PieceCall) (protocol.PieceData, error) {
			return draw(draws.Add(1)), nil
		},
	},
})
```

Core asks when a page shows the piece, waits up to 10 seconds, and keeps the answer for the piece's
`refresh_seconds` (60 by default, at least 5). Data that does not fit the shape is never drawn: the
page shows "This piece sent bad data" with the reason, and the rest of the page works. A page of your
package reads its own pieces' data through the page channel with `data.get` (`{"piece": "<id>"}`).
Slots, sources, shapes and their limits are in [protocol.md](../reference/protocol.md#ui-pieces).

## Commands

A commands package adds named commands that run on the computer core runs on. Each has a name, a
one-line summary and a usage line, and your program does the work, so the same package serves a
person and an agent. This is the manifest of [`examples/count`](../../examples/count):

```json
{
  "manifest_version": 2,
  "id": "pluxy/example-count",
  "version": "0.1.0",
  "title": "Example count",
  "summary": "A command that counts to a number, one line at a time.",
  "protocol": [0],
  "programs": {"linux/amd64": "count", "darwin/arm64": "count"},
  "contributes": {
    "commands": [
      {"name": "example-count", "summary": "Counts to a number, one line at a time.", "usage": "[--slow] [--json] [n]"}
    ]
  }
}
```

A command's `name` is 1 to 64 characters from `a-z`, `0-9` and `-`, starting with a letter; `usage`
is the arguments after the name. `timeout_seconds` (1 to 3600, 600 by default) is how long a run may
take; core ends a run that passes it and tells the caller. Core starts the program on the first run
and stops it when idle, so a package with commands costs nothing while nobody runs one.

The program gets the arguments exactly as the caller wrote them, flags included, so it reads `--json`
and `--help` itself:

```go
err := sdk.Serve(sdk.Extension{
	ID:      os.Getenv(protocol.EnvExtensionID),
	Version: "0.1.0",
	Commands: map[string]sdk.CommandHandler{
		"example-count": func(ctx context.Context, cmd *sdk.Command) error {
			flags := flag.NewFlagSet(cmd.Name, flag.ContinueOnError)
			flags.SetOutput(cmd.Stderr)
			asJSON := flags.Bool("json", false, "print each count as a JSON object")
			if err := flags.Parse(cmd.Args); err != nil {
				return sdk.Exit(2)
			}
			for i := 1; i <= 5; i++ {
				if *asJSON {
					fmt.Fprintf(cmd.Stdout, "{\"count\":%d}\n", i)
				} else {
					fmt.Fprintln(cmd.Stdout, i)
				}
			}
			return nil
		},
	},
})
```

- Write to `cmd.Stdout` and `cmd.Stderr`. Core passes each write on as it comes, and removes the
  secrets it gave your program (its accounts' credentials and your write-only settings).
- `cmd.TTY` says the output reaches a person's terminal, which may show colour and progress. It is
  false for `--json` runs and for output that goes to a file or a pipe.
- Return nil to exit 0, `sdk.Exit(code)` to exit with a code and no message, and any other error to
  exit 1 with `<name>: <error>` on standard error. Agents read the exit code, so give a failure a
  non-zero code, and use 2 for a bad argument.
- There is no input. Do not ask a question: take the answer from a flag (`--yes`) and refuse without
  it.
- `ctx` ends when the caller cancels the run or it passes its limit. Stop at once.
- With `--json`, print one JSON object a line, and keep progress and hints on standard error.

People run commands as `pluxy <name>`, or `pluxy ext run <package> <command>` when the name is one of
pluxy's own; `pluxy ext commands` lists them. Clients run them through the management API
([management-api.md](../reference/management-api.md)).

## Providers

A provider takes model requests from core, calls one kind of upstream, and streams the reply back as
events. `pluxy ext new --kind provider` writes one to start from. Its core is a `Generate` handler:

```go
func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	if err := out.Start(llm.ResponseInfo{ID: "reply-1", Model: call.Request.Model}); err != nil {
		return err
	}
	item, err := out.StartItem(llm.ItemStart{Kind: llm.ItemMessage})
	if err != nil {
		return err
	}
	if err := out.Text(item, "Hello."); err != nil {
		return err
	}
	if err := out.EndItem(item); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop, RawReason: "stop"}, nil)
}
```

- `call.Request` is core's model of the request: items, tools and options, plus the client's original
  body in `call.Request.Native`. When the body is already in your upstream's format, send it as it is
  ([protocol.md](../reference/protocol.md#native-passthrough)).
- `call.Account` holds the account's settings and credential. Send upstream requests through a
  transport wrapped in `sdk.Upstream` (`&http.Client{Transport: sdk.Upstream(base)}`), with the
  handler's context: it applies the account's proxy, headers and payload rules, records upstream
  capture and sends alive frames. Calls that carry a proxy, headers or payload rules are refused when
  the program has no `sdk.Upstream` transport.
- Report failures as an `*llm.Error` with a code, scope and `Retryable`; never retry on your own.
  Retryable means the upstream certainly did not run the request
  ([protocol.md](../reference/protocol.md#errors)).
- Set `Models` to list each account's models, `Check` to check an account, `Quota` to read its plan
  and usage, and `CountTokens`, `Endpoint` or `Session` for the matching operations.
- To sign in to accounts, set `LoginMethods`, `Login` and `Refresh`.
  [`examples/oauth`](../../examples/oauth) is a provider with a browser and device login;
  `sdk.APIKeyLogin` and `sdk.PollDevice` cover the common flows.
- A provider that sets `Quota` and not `Generate` is a quota reader: its accounts only show their
  quota. `sdk/quotereader` holds a shared login and quota flow for such packages.

What each operation must do is in [protocol.md](../reference/protocol.md#provider-operations).

## Develop and test

`pluxy ext dev <folder>` runs a package in your core while you work on it, reloading it each time you
save: it builds the program first when the folder has a `go.mod`, installs the folder as a trial,
shows its log lines, and removes it on Ctrl-C. Two more ways to try a package without installing it
for good:

- `pluxy ext try <source>` installs a package from any source `pluxy ext install` takes, for as long as
  core runs. `pluxy ext keep <id>` keeps it.
- `pluxy serve -ext <source>` starts core with the package on trial; repeat the flag for more.

A trial is never written to the packages record, so a restart of core forgets it.

### The conformance kit

`github.com/stdotwork/pluxy/sdk/conformance` starts your program the way core does and checks it
against the protocol. Every package `pluxy ext new` writes has a test that runs it:

```go
func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	conformance.Run(t, conformance.Target{
		Manifest: manifest,
		Prepare: func(t *testing.T, s conformance.Scenario) conformance.Setup {
			return conformance.Setup{Account: protocol.Account{ID: "conformance", Settings: scriptFor(t, s)}}
		},
	})
}
```

`BuildExtension` builds the program into a temporary folder beside a copy of the manifest. `Run` runs
every check that applies to what the manifest declares and `describe` lists:

| Package | What `Target` needs | What is checked |
| --- | --- | --- |
| Provider | `Prepare`: for each `Scenario` (`text`, `hang`, `rate_limited`, `auth_failed`), an account that makes your upstream, usually a fake, act it out | Handshake, streamed and unstreamed replies, cancellation, a crash, shutdown, structured errors, model lists, checks |
| Provider that signs in | `PrepareLogin`, and `PrepareLease` when it lists `lease` | Login, refresh and leases |
| Program with settings | `Settings`, optionally `Configured` and `Closed` | The attach connection and `configure` frames |
| Listener | `Events`, and `Calls` or `Handled`; `Answer` for host call results | Each event is handled, the program survives a burst, an unknown type and `permission_denied` answers |
| Hooks, routers, pieces | Nothing more | A representative call to each, answered within its budget in an allowed shape |
| Commands | Nothing more | `describe` lists them, an unknown name is refused, cancelled runs leave the program working |

The kit does not run your commands or spend banked resets, which have effects: test those yourself,
as `examples/count/main_test.go` does. `conformance.Core` stands in for core's event bus and host
calls in your own tests, as Quota alerts' tests use it to feed readings and check notifications
across a restart.

## Publish

### Pack and sign a registry

A registry is an index file that lists each package's releases, each pinned to its archive's size
and SHA-256 digest. `pluxy-pack` builds archives and an index from package folders. From the root of
a pluxy checkout:

```bash
go run ./cmd/pluxy-pack -keygen ~/my-key
go run ./cmd/pluxy-pack -dir ~/my-packages -out ~/my-registry -sign-key ~/my-key.key
```

- `-keygen` makes your key pair once: `~/my-key.key`, the secret key (keep it private), and
  `~/my-key.pub`, the public key.
- `-dir` packs every package folder in `~/my-packages`, each built as its own module, into
  `~/my-registry/bundled/`, with the index at `~/my-registry/bundled/index.json`. A package with no
  program gets one archive for every platform, such as `acme-themes-1.0.0.tar.gz`.
- `-sign-key` signs the index, writing `index.json.sig` beside it.

`pluxy-pack` stops and says why when a manifest is wrong, such as a theme pattern that matches no
file.

Add the index to `packages.registries` in core's config, with its absolute path or an `https://` URL,
and trust your key:

```json
{
  "packages": {
    "registries": [{"name": "mine", "url": "/home/you/my-registry/bundled/index.json"}]
  }
}
```

```bash
pluxy ext keys add mine ~/my-key.pub
pluxy ext available
```

Core reloads its config when the file changes ([config.md](../reference/config.md)). The list shows
`acme/themes` from the registry `mine` with the trust `Verified by mine`. Without the key, or without
`-sign-key`, it is `Unverified`, and `pluxy ext install` asks before installing it.

```bash
pluxy ext install acme/themes
```

replies `acme/themes 1.0.0 installed from registry mine: active, Verified by mine`. `pluxy ext list`
shows the package with its kinds, such as `theme (1)`.

To publish on GitHub, attach what `pluxy-pack` writes into its `bundled` folder (`index.json` and the
archives it lists) to a release; people install it with `pluxy ext install github:owner/repo@tag`.

### Ship an update

Raise `version` in the manifest and pack again: core refuses an archive that changed under a version
it already installed. In the index, add the new release at the top of the package's `releases`, keep
the older releases below it, and sign the index again (`pluxy-pack -sign <index.json> -sign-key
<key>`, or pack again with `-sign-key`).

Core offers the first release that runs on the user's machine and is listed above the version they
have installed. A release listed below it is never offered, an index that no longer lists the
installed version offers nothing, and core never offers an older version. Only packages installed
from a registry, a registry URL or a GitHub release are checked for updates.

### Revoke a release

List the release under `revoked` in the index, with a reason, and sign it again. Core disables an
installed copy of a revoked release the next time it reads that index, and `pluxy ext list` says why
([protocol.md](../reference/protocol.md#revocation)).

## Installing

`pluxy ext install` takes the package's source as its first argument. Every source goes through the
same checks as a registry install, and `pluxy ext list` shows where each package came from.

```bash
pluxy ext install acme/themes                                        # a configured registry
pluxy ext install acme/themes@1.0.0                                  # one release of it
pluxy ext install https://example.com/pluxy/index.json acme/themes   # a registry, once
pluxy ext install github:acme/pluxy-themes@v1.0.0                    # a GitHub release
pluxy ext install git+https://git.example.com/acme/themes.git#v1.0.0 # a git repository
pluxy ext install ./acme-themes                                      # a folder
pluxy ext install ./acme-themes-1.0.0.tar.gz                         # a package file
```

- **A registry URL** reads that index once; it is not added to `packages.registries`. Give the
  package's ID after the URL.
- **A GitHub release** works when its assets are what `pluxy-pack` writes into its `bundled` folder.
  Core reads `https://github.com/<owner>/<repo>/releases/download/<tag>/index.json` (the latest
  release when no tag is given) and needs no GitHub API or token. Give the package's ID after the
  source when the index lists more than one package.
- **A git repository** is cloned with the `git` program on core's machine (`--depth 1`, with no
  hooks, no prompts, and none of the machine's own git settings, such as credential helpers or
  filters), from an `https://` URL only, at the branch or tag after `#`, and the clone's top folder is
  installed as a folder. Before you agree to install it, core clones it once to show what it is, its
  digest and its commit, and the install then takes only a clone with that digest. A clone larger
  than 1 GiB on disk is stopped. Without `git`, the install is refused with a message that says so.
- **A folder** is copied into core's packages folder, so later edits change nothing until you install
  it again. Its `.git` folder is left out, and a link that leaves the folder is refused.
- **A package file** is uploaded to core, so it works with a core on another machine. It is at most
  512 MiB.

A folder and a git repository are read on core's machine, so core takes them only from a `pluxy` (or
another management client) on that machine. From another machine, pack the folder with
`pluxy-pack -dir` and install the file.

A package installed from one source stays tied to it: installing the same ID from another source is
refused until you remove the package or add `--replace`. Installing the same version again with
changed files is also refused without `--replace`; raising `version` is the usual way.

## Trust

Every package has a trust tier ([protocol.md](../reference/protocol.md#trust-tiers)):

- **Verified**: a key core trusts signed its registry's index.
- **Comes with pluxy**: it is from the registry this build of pluxy shipped with.
- **Unverified**: anything else, including every git repository, folder and package file.

An unverified package's program runs on your computer as you. It can read your files, including
every account's sign-in and pluxy's local key, which lets it manage pluxy as you do (core keeps only a
hash of the management key, but a program running as you can also write a new key into the config).
So core installs one only when the install says a person agreed: `pluxy ext install` shows what the
package is, with its digest, and asks `Install it? [y/N]`. Without a terminal, run it once to read the
digest, then again with `--sha256 <digest>` ([cli.md](../reference/cli.md)); on a terminal,
`--unverified` skips the question. The management API needs `allow_unverified` and the gate's
`expect_sha256`. Sign your registries with your own key and trust it with `pluxy ext keys add` to have
your packages show as verified.

Once core has read a registry's index signed by a key it trusts, it refuses a copy of that index
signed earlier, unsigned, or signed by another key, so an old copy served in its place cannot hide a
revocation ([protocol.md](../reference/protocol.md#signed-indexes)). If a registry really goes back
to an older index, stops signing or moves to another key, `pluxy ext keys remove <name>` forgets what
core recorded under its key (and stops trusting every registry it signs until you add it again). When
core cannot record a revocation it read, the install, update check, rollback or registry listing that
read it reports the error and does not use that index.

Core never starts a package whose files changed after install.

## Updates

```bash
pluxy ext update --check     # check now and list what is offered
pluxy ext update             # check now and install every update offered
pluxy ext update acme/themes # only this package
```

`pluxy ext list` shows `(update: <version>)` beside a package with an update offered. An update goes
through the same checks and the same consent as an install: when the new release is unverified,
`pluxy ext update` asks, and exits 6 without a terminal unless the digest it shows is given with
`--sha256`.

- **Rollback.** When an install replaces a version, core keeps the old version's files as the
  package's previous version, one per package. `pluxy ext rollback <id>` switches back to it, and the
  package then has no previous version. It first reads the previous version's index for revocations.
- **Automatic rollback.** When an enabled package's program is quarantined after repeated crashes
  within 10 minutes of its install, and it has a previous version that no revocation core knows of
  covers, core rolls back on its own; `pluxy ext list` then shows `rolled back from <version>` with the
  reason. Core does not roll back to a previous version whose files are missing or changed since it
  was installed. The version a package was rolled back from is not offered as an update again; the
  next newer release is.
- **Pinning.** `pluxy ext pin <id>` keeps a package at its version: it is never offered or given an
  update. `pluxy ext pin <id>@<version>` first installs that version from the package's own source,
  which a package installed from git, a folder or a package file cannot do. `pluxy ext unpin` ends it.
- **Daily checks.** Core checks for updates only when asked, unless `packages.update_check` is on
  ([config.md](../reference/config.md)), which makes it check once a day for updates and for
  revoked packages. `packages.auto_update` then installs an update by itself only when the installed
  package is verified, the new release is verified by the same signer, and the package is not pinned.
  Core installs only the archive the daily check offered, and only while its index is still verified
  by the same signer; when the registry changes either in between, the update waits for a person.

## Packages that come with pluxy

Besides the providers, pluxy's bundled registry carries packages of its own, from `extensions/`. Core
installs none of them until asked; setup offers the ones marked so. With `-clients <programs>` (or
`-clients build` on the host platform, which `-core` enables by default), `pluxy-pack` also packs the
coding-tool add-ons (`"kind": "client"`) from `coding-tools/` into the bundled registry; core installs
those through the same steps, checks their app program for its platform, and does not start them as
extension programs.

| Package | What it adds | Setup offers it |
| --- | --- | --- |
| Secret guard (`pluxy/secret-guard`) | Rules that remove API keys and access tokens from requests before they leave the computer | yes |
| Quota alerts (`pluxy/quota-alerts`) | A listener and a Home card that tell you when an account's limit is running low, used up and back ([Listeners](#listeners)) | no |
| Keep the prompt cache warm (`pluxy/cache-keeper`) | A hook, a listener and a Home card that keep Claude chats' prompt cache from running out while you are away, and, once turned on in its settings, starting accounts' 5-hour usage windows early | yes |
| Ollama Cloud (`pluxy/ollama-quota`) | Accounts that only show an Ollama Cloud account's quota | no |
| Z.ai (`pluxy/zai-quota`) | Accounts that only show a Z.ai GLM Coding Plan account's quota | no |
| Quota history (`pluxy/quota-history`) | A chart on each account's page of how its limits filled and reset over the last 30 days, from the readings core keeps; no program | no |

The Claude and Codex providers run as `pluxy-claude` and `pluxy-codex` (`.exe` on Windows), not as
`claude` and `codex`, so stopping Claude Code or Codex by process name leaves them running.

**Bundled packages follow pluxy.** When core starts as a build whose bundled packages differ from the
ones it last started with, it reads its bundled registry once, in the background, and gives each
package installed from it the files this build comes with, through the same steps as an update: the
package keeps its accounts, settings and whether it is on, and when it is on, the new files must
start before core switches to them. A package that cannot take them keeps the files it has, and core
tries again at its next start. Once each such package that the build still offers a release for has
that release's files, and the revocations its index lists are recorded, core records the build in
`state/bundled.json` and reads nothing on later starts of the same build. It does this only when the
bundled registry is the one the build was made with ("Comes with pluxy"), never in safe mode, and
never for a pinned package, a package on trial, a revoked one, or one installed from anywhere else,
even with the same ID. A pinned package keeps its files, and core logs how to take the new ones.

### Keep the prompt cache warm

The package watches Claude requests (`anthropic.messages`) that mark their prompt cache with the
1-hour lifetime (`"cache_control": {"type": "ephemeral", "ttl": "1h"}`) and have `max_tokens`. Its
attempt hook reads each one's `native` body and headers, leaving out Claude Code's subagent and
background requests, and chats that set a thinking budget (`thinking.budget_tokens`): Anthropic
requires `max_tokens` above that budget, so a warm-up with `max_tokens` 1 would be refused, and
raising `max_tokens` would pay for output. When `request.finished` says the request worked, it keeps
that request as its chat's latest.

- **Warm-ups.** While a chat's last message is less than `keep_hours` old, every `interval_minutes`
  the program sends that request again to the same account through the `generate` host call, with
  `max_tokens` 1 and `stream` false and nothing else changed, so the cached prompt is read and its
  hour starts again. A warm-up that writes more to the cache than it reads, twice in a row, or two
  failed warm-ups in a row, pause the chat until its next message. Chats are kept in the program's
  memory only (`max_chats` at most), so a restart starts with none; `keep_chats_warm` off keeps
  nothing. Its Home card, Chats kept warm, lists each chat by model with its account (by its label
  when it has one), last message and next warm-up, and never its prompt.
- **Usage windows.** With `start_windows` on, once an account's 5-hour usage window resets, the
  program sends one small request (the prompt `Hi`, at most 16 output tokens) through `generate`,
  pinned to that account, so the next window starts then instead of at the account's next real
  request. It reads the account's usage with `quota.refresh` and its state with `accounts.list`, and,
  when no model is set, picks a small model the account lists (`accounts.models`). A model set in
  `window_choices` as the provider's own ID, which the account serves under another name (a
  `model_alias` or a forced prefix), is sent under the name core serves it as. It leaves out accounts
  that are turned off, need a new sign-in, cannot be used or only show their quota.
- **When.** It starts windows only between `start_hour` and `end_hour`, plus `end_grace_minutes`, in
  the local time of the computer pluxy runs on, or of the time zone in core's `TZ` when set. It waits
  while an account cannot serve, or another full window of the account covers the same requests.
  After a failure it waits `retry_minutes`, longer after each further failure, unless core then
  reports a different time until which the account cannot serve (a cooldown begins, ends or moves by
  more than 10 seconds): the program then reads the account again and tries as soon as it can serve,
  keeping the count of failures. After `max_failures` in a row it pauses that window until the next
  `start_hour`. When core refuses a usage reading for its call limits, the program reads that account
  again after the `retry_after_ms` core names (a minute when it names none) and goes on with the
  others.
- The requests show in Requests and Usage with `package` `pluxy/cache-keeper`. On each account's page,
  the list Usage window starts shows each window's state (Running, Waiting, Starting or Paused), its
  next start and why it waits, its last start and model, and its last error, or why the account has
  none.

| Setting | Default | What it does |
| --- | --- | --- |
| `keep_chats_warm` | `true` | Keeps chats' prompt cache warm. |
| `max_chats` | `4` | Chats kept at once, 1 to 32. |
| `keep_hours` | `2` | Hours after a chat's last message that it is kept warm, 0.25 to 24. |
| `interval_minutes` | `50` | Minutes between warm-ups, 1 to 59, so each lands before the hour's cache runs out. |
| `start_windows` | `false` | Turns starting usage windows early on. Off, installing the package for its chats sends no other requests. |
| `start_hour`, `end_hour` | `7`, `22` | The hours, 0 to 23, between which windows are started. |
| `end_grace_minutes` | `30` | Minutes after `end_hour` a window may still start, 0 to 1440. |
| `grace_seconds` | `3` | Wait after a window resets before reading it and starting the next, 0 to 86400. |
| `retry_minutes` | `5` | Wait after a failed start, 0.016 to 1440, multiplied by `backoff_multiplier` (1 to 10, default `3`) for each further failure in a row. |
| `max_failures` | `3` | Failures in a row, 1 to 10, that pause a window until the next `start_hour`. A failure that will not pass by itself, such as a refused key or a model the account does not serve, pauses it at once. |
| `hold_seconds` | `60` | Wait after a start, 15 to 86400, before a reading checks that the window started; one that has not counts as a failure. |
| `window_choices` | empty | Which providers and accounts, as JSON text. Empty: every account whose usage shows a 5-hour window. Otherwise only those it names: `{"extensions": {"pluxy/claude": {"model": "...", "windows": {"<window ID>": "<model>"}}}, "accounts": {"<account ID>": {"enabled": false, "model": "..."}}}`. `"enabled": false` leaves a provider or an account out, an account's entry wins over its provider's, and a provider's `windows` limits it to those windows. Text that is not such JSON is refused by the program, which then does not run until the setting is changed. |

A config's `routing.ignition` becomes these settings ([config.md](../reference/config.md)).

### Quota readers

Ollama Cloud and Z.ai are quota readers: provider programs with login and quota and no generation, so
every account of them only shows its quota and takes no requests. They share their login and quota
flow (`sdk/quotereader`, with the test fake `sdk/quotereader/quotereadertest`). Each has one login
method (`api_key`) that asks for one API key, checks it with the service's own quota call, and keeps
the key as the account's credential and the service's name as the account's label. Neither service
names a plan in these replies, so no plan is shown.

| Service (login method) | What it reads | Limits it shows |
| --- | --- | --- |
| Ollama Cloud API key (`ollama`) | `GET https://ollama.com/api/balance` with the key as a bearer token, as Ollama's [Balance](https://docs.ollama.com/api/balance) page documents it. A 401 is a refused key, a 403 a suspended account, a 503 an unavailable service, and a 429 waits as long as its `Retry-After` says. Ollama allows 10 balance reads a minute for each user. | Included credit: what remains, the period's allowance and what is used, in US dollars, resetting when the period ends. Purchased credit: what remains. A legacy plan, whose `included` holds `session` and `weekly`, shows Session limit and Weekly limit by the share used (100 less `remaining_percent`). |
| Z.ai GLM Coding Plan API key (`zai`) | `GET https://api.z.ai/api/monitor/usage/quota/limit` with the key alone in `Authorization`, as Z.ai's own usage script sends it. Z.ai's documentation has no such call, so this follows the script, [`query-usage.mjs`](https://github.com/zai-org/zai-coding-plugins/blob/main/plugins/glm-plan-usage/skills/usage-query-skill/scripts/query-usage.mjs) in `zai-org/zai-coding-plugins`, and reads only what it reads: `data.limits[]`, each with `type`, `percentage`, `currentValue` and `usage`. The account's `base_url` may be `https://open.bigmodel.cn` or `https://dev.bigmodel.cn` (`https://api.z.ai` by default); any other host is refused. | 5-hour token limit (`TOKENS_LIMIT`, by the share used) and Monthly MCP usage limit (`TIME_LIMIT`, by the share used, with what is used and its limit). |
