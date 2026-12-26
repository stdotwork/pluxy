# Write an extension

An extension is a package that adds something to pluxy: a provider, themes, rules, hooks, a listener,
a routing strategy or virtual model, UI pieces or commands. This guide shows how to build, test and
publish each kind. What a manifest may declare is in [packages.md](../reference/packages.md), and what
a program must answer in [protocol.md](../reference/protocol.md).

## Quick start

Start with a command. It needs no AI account and runs only when you ask. You need Go
(the version in [go.mod](../../go.mod)), pluxy on your PATH and a local core running
(`pluxy serve`). For this walkthrough, start in the root of a
[pluxy checkout](https://github.com/stdotwork/pluxy). Use a fresh folder for your packages.

```bash
mkdir -p ~/my-packages
pluxy ext new ~/my-packages/greet --kind command --sdk "$PWD"
cd ~/my-packages/greet
go test
pluxy ext dev .
```

Wait for “watching”. In another terminal run `pluxy ext run local/greet greet Ada`. It should print
`Hello, Ada!`. Change `Hello, ` to `Welcome, ` in both `main.go` and `main_test.go`.
Wait for “reloaded”, then run `pluxy ext run local/greet greet Ada` again. Expect `Welcome, Ada!`.
Press Ctrl-C in the first terminal to remove the trial. Test and pack from that terminal.

```bash
go test
cd -
go run ./cmd/pluxy-pack -dir ~/my-packages -out ~/my-registry
```

Share the `.tar.gz` for your operating system and processor from
`~/my-registry/bundled`. Send its SHA-256 from `index.json` separately over a trusted
channel. To try the recipient's steps, open Extensions, choose **Add** beside search, choose **File**, select the archive and click **Install**. Check the checksum
and permissions before agreeing, then run `pluxy ext run local/greet greet Ada`. Remove it from Extensions
when done. See [Publish](#publish) for signed releases and updates.

`--sdk` uses your checkout directly. With a released pluxy you can leave it out to
download the SDK. If Go cannot fetch pluxy, keep your work and point the module at a
local checkout from the extension folder with
`go mod edit -replace github.com/stdotwork/pluxy=/absolute/path/to/pluxy`, then run
`go mod tidy`. Go still needs access to any missing dependencies.

### Try a provider

```bash
pluxy ext new ./my-provider --kind provider
cd my-provider
pluxy ext dev .
```

`pluxy ext new` writes a Go module: a provider (`main.go`) that answers one model,
`my-provider-model`, with a fixed reply; its manifest; and a test that runs pluxy's conformance kit.
The package's ID is `local/my-provider`; `--id acme/my-provider` gives it another. `--kind` also takes
`theme`, `rules`, `hook`, `router`, `command` and `card`.

`pluxy ext dev .` builds the program, installs the folder as a trial and prints the program's log
lines as it writes them. Give the provider an account in core's config:

```json
{"extensions": {"local/my-provider": {"accounts": [{"id": "my-provider"}]}}}
```

Ask for `my-provider-model` from any client and you get the fixed reply. Change the reply in
`main.go` and save: `pluxy ext dev` rebuilds the program and reloads only that package. When the build
fails, it prints the compiler's errors and the last good build keeps running. Ctrl-C removes the
package from core.

## What a package is

A package is a folder with a manifest, `pluxy-extension.json`, at its top. One package can add several
of these:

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

Programs are usually written in Go with [pluxy's SDK](../../sdk/README.md), but any language that can
listen on a Unix socket and write length-prefixed JSON works.

For a Go program in a package, call `sdk.ServePackage` with just the handlers.
It reads the ID and version from the manifest in the folder where core starts it.
Use `sdk.Serve` when you supply those fields yourself.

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
not know. Every field is in [packages.md](../reference/packages.md#manifest).

## Settings

A package with a program can declare settings in its manifest's `config`: a schema of plain fields
(text, whole numbers, numbers, true or false) that the panel shows as a form and
`pluxy ext settings` changes. A Go program gets their values with `Configure`:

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
matching are in [packages.md](../reference/packages.md#rules).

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
package, then pick the strategy, as a person would in Accounts › Order & fallbacks:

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

To start with a working Overview card, run these commands from a pluxy checkout.

```bash
pluxy ext new ~/my-packages/recent-failures --kind card --sdk "$PWD"
cd ~/my-packages/recent-failures
go test
pluxy ext dev .
```

Open Overview or run `pluxy pieces home.card` in another terminal. The card counts failed
requests in the last hour. Its test starts the program with a fake core and checks
the count and warning colour. No account is needed. To change the time window,
edit the query and its label in `main.go`. Press Ctrl-C to end the trial.

For a card that sums usage, call `sdk.HostFrom(ctx).WalkUsage(ctx, query, visit)` in
the piece handler. Declare `usage.read`, set `Since` and `Until` in the
`protocol.UsageQuery` and give it a function that accepts one `protocol.UsageRecord`.
The SDK follows pages in sequence. Check the returned error before showing any totals.
Core can only return requests still in its recent usage record.

Copy [Top models today](../../extensions/daily-summary) for a ranked list or
[Reply speed](../../extensions/reply-speed) for a time chart. Both run on demand. For a
card with no process at all, [Quota by provider](../../extensions/quota-pool) needs only
a manifest with `source` set to `quota.pool`.

A piece is a small part of a page, such as a card on Overview, that the panel and the app draw for your
package with their own components and theme. You declare it in the manifest and say where its data
comes from: core, for numbers core already has (your rules' and hooks' counts, quota), or your
program. [`examples/pieces`](../../examples/pieces) is a program with one card on Overview:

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
Slots, sources, shapes and their limits are in [packages.md](../reference/packages.md#ui-pieces).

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
([management-api.md](../reference/management-api.md#packages)).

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
- `call.Account` holds the account's settings and credential. Send upstream requests with a client from
  `sdk.NewClient()`, made before `sdk.Serve` runs, and the handler's context: it applies the account's
  proxy, headers and payload rules, records upstream capture and sends alive frames. A program without
  such a client is refused the calls that carry a proxy, headers or payload rules.
- `sdk.NewClient()` follows redirects only to the same origin. For a login, token or refresh request,
  whose body is a secret, use `sdk.NewClient(sdk.NoRedirects())`. A plain `http.Client`, even one
  around `sdk.Upstream`, follows a redirect to any host and sends it `X-Api-Key`, and on a 307 or 308
  the body too.
- Report failures as an `*llm.Error` with a code, scope and `Retryable`; never retry on your own.
  Retryable means the upstream certainly did not run the request, with one exception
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

`pluxy ext dev <folder>` runs a package in your core while you work on it, as in the
[quick start](#quick-start). `pluxy ext try <source>` installs a package from any source until core
stops, and `pluxy serve -ext <source>` starts core with one on trial.

### The conformance kit

`github.com/stdotwork/pluxy/sdk/conformance` starts your program the way core does and checks it
against the protocol. A provider, hook or router that `pluxy ext new` writes has a test that runs it,
as below. A new card tests its program with a fake core and a new command tests its
handler directly. A theme or rules package has no program or test.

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

To publish, serve what `pluxy-pack` writes into its `bundled` folder side by side at a stable
`https://` address, such as GitHub Pages: `index.json`, `index.json.sig` if you signed the index, and
the archives it lists. Core looks for the others beside the index and refuses a signed index whose
`index.json.sig` is missing. People install it with
`pluxy ext install https://example.com/pluxy/index.json acme/themes`.

A GitHub release works too: attach the same files to it, and people install it with
`pluxy ext install github:owner/repo`. Core looks for the other files in the release `index.json` came
from, not at the storage address GitHub redirects each asset to.

### Ship an update

Raise `version` in the manifest, as [semver](https://semver.org), and pack again into another folder.
Core refuses an archive that changed under a version it already installed.

`pluxy-pack` always writes a new index that holds only the release it packed, without your older
releases or your `revoked` list. Publishing it in place of the index you maintain would offer nobody
the update and drop your revocations. Merge it instead:

1. Copy the new archives beside the index you maintain.
2. Copy the new release to the top of the package's `releases` there and keep the older ones below it.
   Copy the package's other fields that changed too, such as `permissions`.
3. Sign that index: `pluxy-pack -sign <index.json> -sign-key <key>`.

Core offers the first release that runs on the user's machine, is listed above the version they have
installed and is a newer semver version than it. It offers nothing when the index no longer lists the
installed version, or when the two cannot be compared, such as `build-8` and `build-9`. Only packages
installed from a registry, a registry URL or a GitHub release are checked for updates, so publish the
merged index and its signature at the same address and keep the archives of older releases there.

### Revoke a release

List the release under `revoked` in the index, with a reason, and sign it again. Core no longer
installs it. It turns off an installed copy the next time it reads the index to list registries,
install, update or roll back ([packages.md](../reference/packages.md#revocation)), and
`pluxy ext list` says why.

## What people see when they install it

`pluxy ext install` takes a registry package, a registry URL, a GitHub release, a git repository, a
folder or a package file; the [extensions guide](../user/extensions.md#install-from-elsewhere) lists
the forms.

A package is **verified** when core verified its registry's index with a key the person trusts, the
index gives the package the [tier](../reference/packages.md#trust-tiers) `verified` (as `pluxy-pack
-sign-key` does) or `pick`, and its `categories` hold neither `cloaking` nor `filter-rewrite`. Any other
package that does not come with pluxy is unverified, also when the index is signed by a key the person
does not trust. For an unverified one, pluxy shows its title, permissions and digest and asks the person
to agree, so write a `summary` that says what it does and list only the permissions the program uses.

[`extensions/`](../../extensions) holds the packages that come with pluxy, one of nearly every kind,
and [`examples/`](../../examples) smaller ones.
