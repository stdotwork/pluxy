# Writing a pluxy package

This guide is for people who make packages for pluxy. It explains what a package is and walks you
through making one: a package of themes. The full contract is in [protocol.md](protocol.md), which
this guide links to where it matters.

## What a package is

pluxy core does little on its own. What it can do grows as you install packages, and shrinks again
when you disable or remove them, while core keeps running.

A package is a folder with a manifest, `pluxy-extension.json`, at its top. The manifest names the
package and says what it adds. A package can add:

- a provider: a program core starts, which takes model requests and calls one kind of upstream
  service ([protocol.md](protocol.md) describes the program's side);
- themes: theme files, listed beside the themes you store yourself with `pluxy theme add`;
- rules: edits core makes itself on requests, replies and upstream headers, such as removing API
  keys from what you send ([Make a rules package](#make-a-rules-package));
- hooks: a program core calls at points in a request, to refuse it, change it or watch it
  ([Make a hooks package](#make-a-hooks-package));
- a listener: a program that gets the events core publishes and calls core back, such as one that
  warns when a limit runs low ([Make a listener package](#make-a-listener-package));
- routing: a program that chooses which account takes a request (a strategy), or a model name such
  as `auto` whose program chooses the real model for each request (a virtual model)
  ([Make a routing package](#make-a-routing-package));
- pieces: cards, meters, lists and charts on the panel's and the app's pages, with data from core
  or from the package's program ([Add a piece](#add-a-piece));
- commands: a program that runs named commands for people and for agents, on core's machine, such
  as one that counts, reports or tidies something ([Make a commands package](#make-a-commands-package)).

One package can add several of these. A package that only adds themes or rules has no program, so
installing it starts no process.

Core installs packages from a registry: an index file that lists each package's releases, each
pinned to its archive's size and SHA-256 digest. `pluxy-pack` builds archives and an index from
package folders. Core also installs straight from a folder, a package file, a git repository or a
GitHub release ([Ways to install a package](#ways-to-install-a-package)).

## Packages that come with pluxy

Besides the providers, pluxy's bundled registry carries packages of its own, in
`extensions/`. With `-clients <programs>` (or `-clients build` on the host platform, which
`-core` enables by default), `pluxy-pack` also packs the coding-tool add-ons
(`"kind": "client"`) from `coding-tools/` into the bundled registry beside them; core installs
those packages through the same pipeline, checks their app program for its platform, and does not
start them as extension programs. Core installs none of them until you ask; setup offers the ones marked so.

The Claude and Codex providers run as `pluxy-claude` and `pluxy-codex` (`.exe` on Windows), not as
`claude` and `codex`. An exact process-name match, such as `pkill -x codex`, matches only the
program named `codex`, so it leaves the `pluxy-codex` helper running. Ordinary `pkill` and `pgrep`
patterns are regular expressions matched against process names, so they can match the helpers too.

A package installed from the bundled registry follows the pluxy it runs in. When core starts as a
build whose bundled packages differ from the ones it last started with, it reads its bundled
registry once, in the background, and gives each package installed from it the files this build
comes with, through the same steps as an update: the package keeps its accounts, its settings and
whether it is on, and when it is on, the new files must start before core switches to them. A
package that cannot take them keeps the files it has, and core tries again at its next start. Once
each such package that the build still offers a release for has that release's files, and the
revocations its index lists are recorded, core records the build in `state/bundled.json` and reads
nothing on later starts of the same build. It
does this only when the bundled registry is the one the build was made with (it is then "Comes with
pluxy"), never in safe mode, and never for a pinned package, a package on trial, a revoked one, or
one installed from anywhere else, even a package with the same ID. A pinned package keeps its files
and core logs how to take the new ones.

| Package | What it adds | Setup offers it |
| --- | --- | --- |
| Secret guard (`pluxy/secret-guard`) | Rules that remove API keys and access tokens from requests before they leave the computer | yes |
| Quota alerts (`pluxy/quota-alerts`) | A listener and a Home card that tell you when an account's limit is running low, when it is used up and when it is back ([Make a listener package](#make-a-listener-package) walks through it) | no |
| Keep the prompt cache warm (`pluxy/cache-keeper`) | A hook, a listener and a Home card that keep Claude chats' prompt cache from running out while you are away, and a program that, once turned on in its settings, starts accounts' 5-hour usage windows early, with a list on each account's page | yes |
| Ollama Cloud (`pluxy/ollama-quota`) | Accounts that only show an Ollama Cloud account's quota, which pluxy does not route to | no |
| Z.ai (`pluxy/zai-quota`) | Accounts that only show a Z.ai GLM Coding Plan account's quota, which pluxy does not route to | no |
| Quota history (`pluxy/quota-history`) | A chart on each account's page of how its limits filled and reset over the last 30 days, from the quota readings core keeps; it has no program | no |

Keep the prompt cache warm watches Claude requests (`anthropic.messages`) that mark their prompt
cache with the 1-hour lifetime (`"cache_control": {"type": "ephemeral", "ttl": "1h"}`) and have
`max_tokens`. Its attempt hook reads each one's `native` body and headers, leaving out Claude
Code's subagent and background requests, and chats that set a thinking budget
(`thinking.budget_tokens`): Anthropic requires `max_tokens` above that budget, so a warm-up with
`max_tokens` 1 would be refused, and raising `max_tokens` instead would pay for output. When
`request.finished` says the request worked, it keeps that request as its chat's latest. While a
chat's last message is less than `keep_hours` old, every `interval_minutes` the program sends that request again to the same account through the
`generate` host call, with `max_tokens` 1 and `stream` false and nothing else changed, so the
cached prompt is read and its hour starts again. A warm-up that writes more to the cache than it
reads, twice in a row, or two failed warm-ups in a row, pause the chat until its next message. Chats
are kept in the program's memory only (`max_chats` of them at most), so a restart starts with none;
`keep_chats_warm` off keeps nothing. Its Home card, Chats kept warm, lists each chat by model with
its account (by its label when it has one), last message and next warm-up, and never its prompt.

With `start_windows` on, the same package starts usage windows early. Once an account's 5-hour usage window resets, the
program sends one small request (the prompt `Hi`, at most 16 output tokens) through `generate`,
pinned to that account, so the next window starts then instead of at the account's next real
request. It reads the account's usage with `quota.refresh` and its state with `accounts.list`,
and, when no model is set, picks a small model the account lists (`accounts.models`). A model set
in `window_choices` as the provider's own ID, which the account serves under another name (a
`model_alias` or a forced prefix), is sent under the name core serves it as. It leaves out accounts that are turned off, need a
new sign-in, cannot be used or only show their quota, as core does when routing. It starts
windows only between `start_hour` and `end_hour`, plus `end_grace_minutes`, in the local time
of the computer pluxy runs on, or of the time zone in core's `TZ` when it is set; it waits while an account cannot serve or another full window of the
account covers the same requests; after a failure it waits `retry_minutes`, longer after each
further failure, unless core then reports a different time until which the account cannot serve
(a cooldown begins, ends or moves by more than 10 seconds): the program then reads the account
again and tries as soon as it can serve, keeping the count of failures; after `max_failures` in a row it pauses that window until the
next `start_hour`. When core refuses a usage reading for its call limits, the program reads that
account again after the `retry_after_ms` core names (a minute when it names none) and goes on
with the other accounts. The requests show in Requests and usage with `package` `pluxy/cache-keeper`. On
each account's page, the list Usage window starts shows each window's state (Running, Waiting,
Starting or Paused), its next start and why it waits, its last start and model, and its last error,
or why the account has none.

| Setting | Default | What it does |
| --- | --- | --- |
| `keep_chats_warm` | `true` | Keeps chats' prompt cache warm. |
| `max_chats` | `4` | Chats kept at once, 1 to 32. |
| `keep_hours` | `2` | Hours after a chat's last message that it is kept warm, 0.25 to 24. |
| `interval_minutes` | `50` | Minutes between warm-ups, 1 to 59, so each lands before the hour's cache runs out. |
| `start_windows` | `false` | Turns starting usage windows early on. It is off so that installing the package for its chats sends no other requests. |
| `start_hour`, `end_hour` | `7`, `22` | The hours, 0 to 23, between which windows are started. |
| `end_grace_minutes` | `30` | Minutes after `end_hour` a window may still start, 0 to 1440. |
| `grace_seconds` | `3` | Wait after a window resets before reading it and starting the next, 0 to 86400. |
| `retry_minutes` | `5` | Wait after a failed start, 0.016 to 1440, multiplied by `backoff_multiplier` (1 to 10, default `3`) for each further failure in a row. |
| `max_failures` | `3` | Failures in a row, 1 to 10, that pause a window until the next `start_hour`. A failure that will not pass by itself, such as a refused key or a model the account does not serve, pauses it at once. |
| `hold_seconds` | `60` | Wait after a start, 15 to 86400, before a reading checks that the window started; one that has not counts as a failure. |
| `window_choices` | empty | Which providers and accounts, as JSON text. Empty: every account whose usage shows a 5-hour window. Otherwise only those it names: `{"extensions": {"pluxy/claude": {"model": "...", "windows": {"<window ID>": "<model>"}}}, "accounts": {"<account ID>": {"enabled": false, "model": "..."}}}`. `"enabled": false` leaves a provider or an account out, an account's entry wins over its provider's, and a provider's `windows` limits it to those windows. Text that is not such JSON is refused by the program, which then does not run until the setting is changed. |

A config's old `routing.ignition` becomes these settings ([config.md](config.md)).

Ollama Cloud and Z.ai are quota readers ([protocol.md](protocol.md)): provider programs with
login and quota and no generation, so every account of them only shows its quota and takes no
requests. Each reads one service pluxy does not route to, and the two share their login and quota
flow (`sdk/quotereader`). Each has one login method (`api_key`) that asks for one API key, and the
login checks the key with the service's own quota call, keeps the key as the account's credential
and the service's name as the account's label.

| Service (login method) | What it reads | Limits it shows |
| --- | --- | --- |
| Ollama Cloud API key (`ollama`) | `GET https://ollama.com/api/balance` with the key as a bearer token, as Ollama's [Balance](https://docs.ollama.com/api/balance) page documents it. A 401 is a refused key, a 403 a suspended account, a 503 an unavailable service, and a 429 waits as long as its `Retry-After` says | Included credit: what remains, the period's allowance and what is used, in US dollars, resetting when the period ends. Purchased credit: what remains. A legacy plan, whose `included` holds `session` and `weekly`, shows Session limit and Weekly limit by the share used (100 less `remaining_percent`) |
| Z.ai GLM Coding Plan API key (`zai`) | `GET https://api.z.ai/api/monitor/usage/quota/limit` with the key alone in `Authorization`, as Z.ai's own usage script sends it. Z.ai's documentation has no such call, so this follows the script, [`query-usage.mjs`](https://github.com/zai-org/zai-coding-plugins/blob/main/plugins/glm-plan-usage/skills/usage-query-skill/scripts/query-usage.mjs) in `zai-org/zai-coding-plugins`, and reads only what it reads: `data.limits[]`, each with `type`, `percentage`, `currentValue` and `usage` | 5-hour token limit (`TOKENS_LIMIT`, by the share used) and Monthly MCP usage limit (`TIME_LIMIT`, by the share used, with what is used and its limit) |

Ollama allows 10 balance reads a minute for each user. The script reads the China hosts too, so the
Z.ai account's `base_url` setting may be `https://open.bigmodel.cn` or `https://dev.bigmodel.cn`
(`https://api.z.ai` by default); any other host is refused. Neither service names a plan in these
replies, so no plan is shown. Their test fake is `sdk/quotereader/quotereadertest`.

## The manifest

A theme package's manifest looks like this:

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

- `manifest_version` is 2, the manifest format that has `contributes`.
- `id` is `publisher/name`, in lower-case letters, digits, `-` and `.`. Pick a publisher name of
  your own.
- `version` is yours to choose. Core installs a release by its exact version.
- `title` and `summary` are what people see in `pluxy ext available` and `pluxy ext list`: a few
  words, and one sentence.
- `contributes` lists what the package adds. `themes` is a list of file patterns inside the folder.

Core checks the manifest before it installs anything, and refuses a key under `contributes` it does
not know, so a misspelled kind is an error, not a package that silently adds nothing. The fields a
manifest may hold, including `requires` (the oldest core the package runs on) and the fields of a
provider, are in [protocol.md](protocol.md#manifest-version-2).

## Settings your program receives

A package with a program can declare settings in its manifest's `config`: a schema of plain fields
(text, whole numbers, numbers, true or false) that the panel shows as a form and that
`PATCH /extensions/{id}/config` changes ([management-api.md](management-api.md)). A program built
with the Go SDK gets their values when it sets `Configure`:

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

Core calls `Configure` when it starts the program, before any request, and again with all of the
settings each time someone changes them, while the program keeps running. The object holds each
setting's stored value, or its `default` when none is stored. Values the schema marks `writeOnly`,
such as a key, are in it too: keep them out of what the program prints. Core also treats a text
setting as `writeOnly` when its name says it is a secret, such as `api_key`, `client_secret`,
`password` or `access_token`, unless it has an `enum`; `max_tokens` and `key_id` stay visible. A
`writeOnly` value must be at least 8 bytes, so that core can always remove it from the program's
output; `null` clears it. When `Configure` returns
an error at the start, core does not use the program; when it returns one later, core restarts the
program. Like any program, it is stopped when it has had no requests for a while
(`idle_stop_ms`); a change made while it is stopped reaches it when it next starts. The protocol side
is in [protocol.md](protocol.md#the-attach-connection).

## Make a theme package

You need a pluxy core you can manage with the `pluxy` command, and a checkout of pluxy's source to
run `pluxy-pack` from.

### 1. Write the package

Make a folder for your packages, with one folder for this package:

```
my-packages/
  acme-themes/
    pluxy-extension.json
    themes/
      dusk.json
```

Put the manifest above in `pluxy-extension.json`. Then write the theme, `themes/dusk.json`:

```json
{
  "theme_version": 0,
  "id": "acme/dusk",
  "name": "Dusk",
  "appearance": "dark",
  "tokens": {"color.accent": "#e0a050", "color.bg": "#1b1712"}
}
```

Core needs each theme file to be one JSON object of at most 256 KiB, named with 1 to 64 characters
from `a-z`, `0-9` and `-`, followed by `.json`. A package holds at most 32 themes. Of the fields
inside, core reads only `name`, which it shows as the theme's name in `pluxy theme list`; the UI
reads the rest, and `ui/kit/theme/contract.ts` lists the tokens a theme can set.

The theme's ID in pluxy is the package's ID and the file's name: `acme/themes/dusk`.

### 2. Pack it into a registry

From the repository root of the pluxy checkout:

```bash
go run ./cmd/pluxy-pack -keygen ~/my-key
go run ./cmd/pluxy-pack -dir ~/my-packages -out ~/my-registry -sign-key ~/my-key.key
```

`-keygen` makes your key pair once: `~/my-key.key`, the secret key (keep it private), and
`~/my-key.pub`, the public key. `-dir` packs every package folder in `~/my-packages`. A package with
no program gets one archive for every platform, `acme-themes-1.0.0.tar.gz`, and the index,
`~/my-registry/bundled/index.json`, lists it with the kind `theme`. `-sign-key` signs the index,
writing `index.json.sig` beside it. If a pattern matches no file, or a theme file is not a JSON
object, `pluxy-pack` stops and says which.

### 3. Add the registry to core

Add the index to `packages.registries` in core's config file, with its absolute path:

```json
{
  "packages": {
    "registries": [{"name": "mine", "url": "/home/you/my-registry/bundled/index.json"}]
  }
}
```

Core reloads its config when the file changes ([config.md](config.md#reloading)). Then tell core to
trust your key, and check that it sees the package:

```bash
pluxy ext keys add mine ~/my-key.pub
pluxy ext available
```

The list has `acme/themes` from the registry `mine`, with the title `Acme themes`, the kind
`theme` and the trust `Verified by mine`. Without the key, or without `-sign-key`, it is
`Unverified`, and `pluxy ext install` asks before installing it.

### 4. Install it and use a theme

```bash
pluxy ext install acme/themes
pluxy theme list
pluxy theme set acme/themes/dusk
```

`pluxy ext install` replies `acme/themes 1.0.0 installed from registry mine: active, Verified by mine`. `pluxy theme list` shows
`acme/themes/dusk` with the source `package`, and `pluxy ext list` shows the package with the kinds
`theme (1)`. A package's themes are read only: `pluxy theme remove acme/themes/dusk` is refused.

### 5. Change it

Edit the theme, raise `version` in the manifest to `1.0.1`, and pack again. Core refuses an archive
that changed under a version it already installed, so every change gets a new version. Then
install it again:

```bash
pluxy ext install acme/themes
```

Core switches to the new release while it keeps running.

### 6. Take it away

```bash
pluxy ext disable acme/themes
pluxy ext remove acme/themes
```

Disabling the package takes its themes out of `pluxy theme list`, and `pluxy ext enable` brings
them back. Removing it deletes its files. Either way, when the selected theme was one of the
package's, core clears the selection and the default theme is used.

## Make a rules package

Rules are patterns core looks for in requests and replies, with what to do about a match. pluxy's
own Secret guard (`extensions/secret-guard/pluxy-extension.json`) is a rules package that
removes API keys and access tokens from requests before they leave the computer. Here is a smaller
one that stops any request holding a private key, and tells the upstream which client sent it:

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

Put it in a folder of its own and install it straight from there:

```bash
pluxy ext install ./key-stop
pluxy status
```

A package from a folder is unverified, so `pluxy ext install` shows what core read from the folder, with its digest, and asks `Install it? [y/N]` first; answer
`y`, and core installs what was shown. Without a terminal, run it once to read the digest, then again with `--sha256 <digest>` ([cli.md](cli.md#installing-an-unverified-package-without-a-terminal)). From then on, a request whose text holds a PEM private key is refused with status 400 and the
message `Private key stop refused this request: the request holds a private key; remove it and send
again`, in every client format, before it reaches any account, and the reply names the package in
its `X-Pluxy-Refused-By` header. Every upstream request carries `X-Acme-Client: pluxy`.
`pluxy status` lists each rule with how often it ran and matched.

What a rule must be is in [protocol.md](protocol.md#rules). In short: it starts with at least 3
fixed characters, so core can find candidates fast; every repeat has an upper bound, so a match is
at most 256 bytes; and it says with `on_error` what happens to a request when the package's rules
cannot finish within their time budget (`rules_budget_ms`, 50 milliseconds unless the manifest
says otherwise): `pass` lets it through with the edits made so far, `refuse` refuses it. Core
refuses a package whose rule breaks these limits, at install, with the reason.

## Make a hooks package

A rule can only match a pattern. When deciding needs code, the package brings a program, and core
calls it at the points the manifest names: a hook. Here is a package that refuses any request whose
last message names a production database host:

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

The program is a Go module that requires `github.com/stdotwork/pluxy`, with a handler for each
hook:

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

In the package folder, build the program next to the manifest, install the folder, and look at it:

```bash
go build -o prod-stop .
pluxy ext install .
pluxy status
```

A package from a folder is unverified, so `pluxy ext install` shows what core read from the folder, with its digest, and asks `Install it? [y/N]` first; answer
`y`, and core installs what was shown. Without a terminal, run it once to read the digest, then again with `--sha256 <digest>` ([cli.md](cli.md#installing-an-unverified-package-without-a-terminal)). From then on, a request whose last message holds `db.prod.acme.internal` is refused with status 403
and the message `Production stop refused this request: this request names the production database;
use staging`, in every client format, before it reaches any account; the reply names the package in
its `X-Pluxy-Refused-By` header. Core keeps the program running while the package is
enabled, and `pluxy status` lists the hook with its calls, refusals, timeouts and p50 and p99 time.

The manifest says what the hook gets and what happens when it fails:

- `phase` and `mode` say when core calls it and what it may answer: a `request` gate runs after core
  has read the request and may refuse it; a `request` transform gets the client's body before core
  reads it and may replace it; an `attempt` hook runs before each try on an account and may skip the
  account or set upstream headers; a `reply` hook sees the reply's events without holding them up;
  an `observe` hook is never waited on.
- `fields` names the parts of the request it is sent (here only the last message); a hook gets
  nothing it does not ask for.
- `budget_ms` is how long core waits (200 milliseconds unless the manifest says otherwise), and
  `on_error` what happens to the request when the hook does not answer in time, fails, or the
  program is not running: `pass` lets it through unchecked, `refuse` refuses it. When the hook fails
  5 times within a minute, core stops calling it for 30 seconds and applies `on_error` straight away.

The phases, modes, fields and frames are in [protocol.md](protocol.md#hooks).

## Make a listener package

A hook runs when core asks for an answer. A listener runs when something happens: core sends the
program the events it publishes (a request ended, core read an account's quota, a setting changed),
and the program can call core back to read accounts and quota, keep state of its own, and raise
notifications. [`extensions/quota-alerts`](../extensions/quota-alerts), Quota alerts,
which comes with pluxy, is a listener that warns when an account's limit is running low, when it is
used up and when it is back, and shows the accounts running low on Home. This section walks through
its listener part.

### The manifest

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

The package's own manifest also has a `notify_back` setting and a `home.card` piece, which
[Add a piece](#add-a-piece) explains; they are left out here.

- `contributes.events` lists the event types the program wants. `quota.updated` is sent each time
  core reads an account's quota. The types and the data of each are in
  [protocol.md](protocol.md#listening-to-events).
- `permissions` lists what the program may do. Each event type and each host call needs a
  permission or none: `quota.updated` and `quota.get` need `quota.read`, and `notify` needs
  `notify`. Core refuses a package that listens to an event without the permission, and answers a
  host call the manifest does not allow with `permission_denied`. List only what the program uses.
- `config` declares `low_percent`, which people change in the panel; it reaches the program as
  described in [Settings your program receives](#settings-your-program-receives).
- Core keeps the program running while the package is enabled, since a listener is not called, and
  refuses to load the package when the program's describe does not list `attach` or reports a
  protocol minor version below 42. The Go SDK does both when `Events` or `Attached` is set.

### The program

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

- The SDK calls `Events` on a goroutine of its own, so a handler that waits for a host call does
  not stop the connection from reading core's answers. Core never waits for a listener: the SDK keeps
  up to 1024 events for a handler that is slow, drops the rest, and adds how many it dropped to the
  `Lost` of the next event. Keep a handler quick, and read what you need again with a host call
  when `Lost` is above 0.
- `ctx` ends when the connection closes. `sdk.HostFrom(ctx)` returns the `*sdk.Host` that makes
  host calls. The example also gets it as the argument of `Attached`.
- A panic in the handler is logged, and the next event is delivered.

Core sends no event while the program is not running, so a listener that must not miss a reading
reads the current state when it starts. `Attached` runs once, right after the SDK has told core the
program is ready, and its `ctx` ends when the connection does, so it suits startup reads and
background loops:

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

`h.Quota` is the host call `quota.get`: the last reading core holds of each account, with nothing
new read for the call. A reading is the same whether it came from an event or from `Quota`, so
both go through `apply`.

### Host calls

`*sdk.Host` has one method for each host call (`StateGet`, `StatePut`, `StateDelete`,
`StateList`, `Accounts`, `AccountModels`, `Quota`, `RefreshQuota`, `Usage`, `Notify`, `Generate`,
`ResetRouting`, `Emit`) and `Call` for any other method by name. The methods, their permissions, limits and errors are in
[protocol.md](protocol.md#host-calls).

- A call fails with an `*llm.Error`. Its `Code` is `permission_denied` when the manifest does not
  allow the method, `rate_limit` when the program calls too often, and `unavailable` when core
  cannot answer, when the connection has closed, or when the call is made before core has been told
  the program is ready (in the first call of `Configure`).
- A call stops waiting when its `ctx` ends; core's late answer is dropped. A program may have 16
  calls waiting, and core answers a 17th with `rate_limit`.

The alert is raised with `Notify`; the example sets the title, tone and a body that names the
account and the limit:

```go
_, err := h.Notify(ctx, protocol.Notify{
	Title: "Running low",
	Tone:  protocol.ToneWarn,
	Body:  "alpha-1: 15% of the 5-hour limit left, resets 14:05 UTC.",
})
```

### Keep what must survive a restart

A program that starts again does not remember what it said, and a new alert on every start would be
noise. The example stores, under a key for each account and limit, the level it alerted at and the
limit's `resets_at`, with `StatePut`. Core keeps this state while the package is turned off and
across upgrades. On each reading it reads the key with `StateGet` and:

- alerts again only for a higher level in the same window (running low, then used up), or for
  the same level in a new window (a different `resets_at`);
- deletes the key with `StateDelete` when the part left is above `low_percent`, so the next drop
  alerts again;
- calls `Notify` before `StatePut`, so an alert that failed is tried again on the next reading
  instead of being lost.

### Check it

The conformance kit starts the program with core's own code, and stands in for core's event bus and
host methods with `conformance.Core`: it sends the events you give it and records the calls the
program makes. `Target.Events` holds one event of each listed type, and `Target.Calls` the
methods the program calls on every one of them (or give `Target.Handled` to read which events it
handled, from a file, say):

```go
func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	conformance.Run(t, conformance.Target{
		Manifest: manifest,
		Settings: []json.RawMessage{json.RawMessage(`{"low_percent":20}`)},
		Events:   []protocol.Event{{Type: protocol.EventQuotaUpdated, Data: data}},
		Calls:    []string{protocol.HostStateGet},
	})
}
```

Its `events` check sends the events and checks the program handles each; that it makes the calls
in `Calls`; that it keeps running through a burst of more events than the SDK queues, an event of a
type it did not list, and a `permission_denied` answer to every host call, and still handles the
next event after each. The package's own tests use `conformance.Core` to start the real program,
feed it readings and check the notifications it raises, across a restart.

## Make a routing package

Core already routes: it keeps a conversation on its account, spends the limit that resets soonest
first, cools down an account that fails and moves on to the next. A routing package changes one
decision in that, and nothing else. It can add two kinds of router.

**A strategy** chooses which account takes a request. Here is one that paces each account's week, so
that the account furthest ahead of its plan is used first (`examples/weekly-pacing` in pluxy's
repository is the whole package):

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

`Valid` lets core reuse the order for a second without asking again, while the same accounts are
free. Install the package, then pick the strategy, as a person would in Settings › Routing:

```sh
pluxy ext install ./weekly-pacing
pluxy strategy list
pluxy settings set routing.strategy=acme/weekly-pacing/weekly
```

Core asks the strategy only when there is a choice to make: two or more free accounts of the highest
priority, for a request whose conversation is not already kept on one account. When the program
fails or answers too late (its `budget_ms`, 200 ms by default), core routes that request its own way
and counts it; `pluxy status` shows how often.

**A virtual model** is a model name that clients see in their model lists, such as `auto`. For each
request to it, your program names the real models to try, in order:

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

Core tries the targets as that request's fallback chain. `call.Reason` is `continuation` when the
same conversation asks again and `retry` when its last request failed, so a router can stay on one
model for a conversation (its prompt cache belongs to that model) and switch after a failure.
`State` in the result comes back in the conversation's next call. `needs: ["prompt"]` sends the
program the text of the last user message; without it the program sees nothing of what is asked.
When the program fails, the request fails with `router_failed` and your package's name, unless the
model declares a `fallback` model. `examples/auto` is a whole package.

`pluxy ext new --kind router` writes a package with one of each to start from, and
`conformance.Run` checks both routers' answers.

## Add a piece

A piece is a small part of a page, such as a card on Home, that the panel and the app draw for your
package with their own components and theme. You declare it in the manifest and say where its data
comes from: core, for numbers core already has (your rules' and hooks' counts, quota), or your
program. [`examples/pieces`](../examples/pieces) is a program with one card on Home:

```json
"contributes": {
  "pieces_version": 0,
  "pieces": [
    {"slot": "home.card", "id": "draws", "title": "Card draws",
     "summary": "How many times pluxy asked this program for the card's data.", "shape": "stat"}
  ]
}
```

- `slot` is where it goes (`home.card`, `account.detail`, `usage.chart`, `request.detail`,
  `extension.detail`, `tools.connection` or `tray`, a line in the desktop app's tray menu:
  `<title>: <value> <unit>`; `stat` only), and `shape` how it is drawn (`stat`,
  `meters`, `list`, `chart` or `annotations`).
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
`refresh_seconds` (60 unless set, at least 5). Data that does not fit the shape is never drawn: the
page shows "This piece sent bad data" with the reason, and the rest of the page works. A page of your
package reads its own pieces' data through the page channel with `data.get` (`{"piece": "<id>"}`). `conformance.Run` checks each piece the program gives:
`conformance.Run(t, conformance.Target{Manifest: conformance.BuildExtension(t, "pluxy-extension.json", ".")})`.
The slots, sources, shapes and their limits are in [protocol.md](protocol.md#ui-pieces).

## Make a commands package

A commands package adds named commands that run on the computer core runs on. Each has a name, a
one-line summary and a usage line, and your program does the work, so the same package serves a
person and an agent: output goes to the caller as you write it, and a command never waits for an
answer. Here is the manifest of `examples/count` in pluxy's repository, a package with one
command that counts:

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

A command's `name` is 1 to 64 characters from `a-z`, `0-9` and `-`, starting with a letter; the
`summary` is one line, and `usage` is the arguments after the name, which lists show beside it.
`timeout_seconds` (1 to 3600, 600 when left out) is how long a run may take once core has sent it to
your program: core ends a run that passes it and tells the caller. Core starts your program on the first run and stops it when it has
been idle, so a package with commands costs nothing while nobody runs one.

The program gets the arguments exactly as the caller wrote them, flags included, so it reads
`--json` and `--help` itself, here with Go's `flag` package:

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

- Write to `cmd.Stdout` and `cmd.Stderr`; core passes each write on as it comes and removes the
  secrets it gave your program (its accounts' credentials and your write-only settings) from the
  text. `cmd.TTY` says the output reaches a person's terminal, which may show colour and progress.
  It is false for `--json` runs and for output that goes to a file or a pipe.
- Return nil to exit 0, `sdk.Exit(code)` to exit with a code and no message, and any other error to
  exit 1 with `<name>: <error>` on standard error. Agents read the exit code, so give a failure a
  code other than 0, and use 2 for a bad argument.
- There is no input. Do not ask a question: take the answer from a flag (`--yes`) and refuse
  without it.
- `ctx` ends when the caller cancels the run or the run passes its limit. Stop at once; the
  example prints `example-count: cancelled after 1 of 30` on its own standard error, which core
  writes to its log with the package's ID in front.
- Print what a program would parse with `--json`, one JSON object a line, and keep progress and
  hints to standard error.

A caller runs a command, and lists the commands of the packages that are turned on, through the
management API ([management-api.md](management-api.md#commands)). `conformance.Run` checks that
describe lists the commands the manifest declares, that the program refuses a name it does not run,
and that it still answers after runs cancelled by closing the connection; it does not run your
commands, which may have effects, so test them yourself, as `examples/count/main_test.go` does.

## Develop a package

`pluxy ext new` writes a package to start from, and `pluxy ext dev` runs it in your core while you
work on it, reloading it each time you save. You need a core running on this computer, and Go for a
provider or a hook.

```bash
pluxy ext new ./my-provider --kind provider
cd my-provider
pluxy ext dev .
```

`--kind provider` writes a Go module: a provider on pluxy's SDK (`main.go`) that answers one model,
`my-provider-model`, with a fixed reply, its manifest, and a test that runs pluxy's conformance kit
(`go test`). The package's ID is `local/my-provider`; `--id acme/my-provider` gives it another.
`--kind theme` writes a theme package instead. `--kind rules` writes a rules package: only its
manifest, with a rule that refuses a request holding a private key. Edit the rules, and `pluxy ext
dev` reinstalls the package on each save. `--kind hook` writes a Go module like the provider's, with a
`request` gate hook (`main.go`) that refuses a request whose last message holds the word `stopword`;
`pluxy ext dev .` rebuilds it on each save, and `pluxy status` lists the hook's calls.

`pluxy ext dev .` builds the program, installs the folder as a trial and prints the program's log
lines as it writes them. Give the provider an account to send it requests, in core's config:

```json
{"extensions": {"local/my-provider": {"accounts": [{"id": "my-provider"}]}}}
```

Then change the reply in `main.go` and save: `pluxy ext dev` rebuilds it and reloads only that
package, and the next request for `my-provider-model` gets the new reply. Other packages keep
running. When the build fails, it prints the compiler's errors and the last good build keeps
running. Ctrl-C removes the package from core.

Two more ways to try a package without installing it for good, the way `pi -e` loads an extension
for one run:

- `pluxy ext try <source>` installs a package from any source `pluxy ext install` takes for as long
  as core runs. `pluxy ext keep <id>` keeps it.
- `pluxy serve -ext <source>` starts core with the package on trial; repeat the flag for more.

A trial is never written to the packages record, so a restart of core forgets it.

## Update Go extension imports

If your extension uses `github.com/stdotwork/pluxy/next`, change the module you require in
`go.mod` to `github.com/stdotwork/pluxy`. Update the imports in your code and tests using the
table below. Keep any subpackage name, so `github.com/stdotwork/pluxy/next/format/openaichat`
becomes `github.com/stdotwork/pluxy/sdk/format/openaichat`.

| Old import path | New path |
| --- | --- |
| `github.com/stdotwork/pluxy/next/sdk` | `github.com/stdotwork/pluxy/sdk` |
| `github.com/stdotwork/pluxy/next/bounded` | `github.com/stdotwork/pluxy/sdk/bounded` |
| `github.com/stdotwork/pluxy/next/conformance` | `github.com/stdotwork/pluxy/sdk/conformance` |
| `github.com/stdotwork/pluxy/next/format` | `github.com/stdotwork/pluxy/sdk/format` |
| `github.com/stdotwork/pluxy/next/llm` | `github.com/stdotwork/pluxy/sdk/llm` |
| `github.com/stdotwork/pluxy/next/protocol` | `github.com/stdotwork/pluxy/sdk/protocol` |
| `github.com/stdotwork/pluxy/next/quotereader` | `github.com/stdotwork/pluxy/sdk/quotereader` |
| `github.com/stdotwork/pluxy/next/wirecase` | `github.com/stdotwork/pluxy/sdk/wirecase` |
| `github.com/stdotwork/pluxy/next/management` | `github.com/stdotwork/pluxy/management` |
| `github.com/stdotwork/pluxy/next/corpus` | `github.com/stdotwork/pluxy/tests/corpus` |
| `github.com/stdotwork/pluxy/next/geminiembed` | `github.com/stdotwork/pluxy/internal/geminiembed` |
| `github.com/stdotwork/pluxy/next/openaiapi` | `github.com/stdotwork/pluxy/internal/openaiapi` |
| `github.com/stdotwork/pluxy/next/span` | `github.com/stdotwork/pluxy/internal/span` |

Go prevents outside extensions from importing `geminiembed`, `openaiapi` and `span` now that
they live under `internal/`. Replace any calls to them in your extension. The Go packages
`errclass` and `secret` were removed with no replacement aliases.

## Ways to install a package

`pluxy ext install` takes the package's source as its first argument. Every source goes through the
same checks as a registry install, and `pluxy ext list` shows where each package came from.

```bash
pluxy ext install acme/themes                                   # a configured registry
pluxy ext install acme/themes@1.0.0                             # one release of it
pluxy ext install https://example.com/pluxy/index.json acme/themes   # a registry, once
pluxy ext install github:acme/pluxy-themes@v1.0.0               # a GitHub release
pluxy ext install git+https://git.example.com/acme/themes.git#v1.0.0  # a git repository
pluxy ext install ./acme-themes                                 # a folder
pluxy ext install ./acme-themes-1.0.0.tar.gz                    # a package file
```

- **A registry URL** reads that index once; it is not added to `packages.registries`. Give the
  package's ID after the URL.
- **A GitHub release** works when the release's assets are what `pluxy-pack` writes into its
  `bundled` folder: `index.json` and the archives it lists. Core reads
  `https://github.com/<owner>/<repo>/releases/download/<tag>/index.json` (the latest release when
  no tag is given) and needs no GitHub API or token. Give the package's ID after the source when the
  index lists more than one package.
- **A git repository** is cloned with the `git` program on core's machine (`--depth 1`, with no hooks,
  no prompts, and none of the machine's own git settings, such as credential helpers or filters),
  from an `https://` URL only, at the branch or tag after `#`, and the clone's top folder is
  installed as a folder. Before you agree to install it, core clones it once to show what it is, its
  digest and its commit, and the install then takes only a clone with that digest. A clone larger than 1 GiB on disk is stopped. Without `git`, the install is refused with a message that says
  so.
- **A folder** is copied into core's packages folder, so later edits to it change nothing until
  you install it again. Its `.git` folder is left out. A link that leaves the folder is refused.
- **A package file** is uploaded to core, so it works with a core on another machine. It is at most
  512 MiB.

A folder and a git repository are read on core's machine, so core takes them only from a `pluxy`
(or another management client) on that machine. From another machine, pack the folder with
`pluxy-pack -dir` and install the file.

## Trust

Every package has a trust tier ([protocol.md](protocol.md#trust-tiers)): **verified** when a key core
trusts signed its registry's index, **comes with pluxy** when it is from the registry this build of
pluxy shipped with, and **unverified** otherwise, which includes every git repository, folder and
package file. An unverified package's program runs on your computer as you: it can read your files,
including every account's sign-in and pluxy's local key, which lets it manage pluxy as you do (core
keeps only a hash of the management key, but a program running as you can also write a new key into
the config). So core installs one only when the
install says a person agreed: `pluxy ext install` shows what the package is and asks, or takes
`--unverified` on a terminal or `--sha256 <digest>` with the digest it showed; the management API needs `allow_unverified` and the gate's `expect_sha256`. Sign your own registries with your
own key and trust it with `pluxy ext keys add` to have your packages show as verified.

A registry can revoke a release by listing it under `revoked` in its index and signing it again
(`pluxy-pack -sign <index.json> -sign-key <key>`). Core disables an installed copy of a revoked
release the next time it reads that index, and `pluxy ext list` says why. Once core has read a
registry's index signed by a key it trusts, it refuses a copy of that index signed earlier, unsigned, or
signed by another key, so an old copy served in its place cannot hide a revocation
([protocol.md](protocol.md#signed-indexes)). If a registry really goes back to an older index, stops signing
or moves to another key, `pluxy ext keys remove <name>` forgets what core recorded under its key
(removing a key stops trusting every registry it signs until you add it again). When core
cannot record a revocation it read, the install, update check, rollback or registry listing that
read it reports the error and does not use that index.

A package installed from one source stays tied to it: installing the same ID from another source is
refused until you remove the package or add `--replace`. Installing the same version again with
changed files (an edited folder, say) is also refused without `--replace`; raising `version` in the
manifest is the usual way.

## Updates

To ship an update, add the new release at the top of the package's `releases` in the registry's index, keep the older releases listed below it, and sign the index again (`pluxy-pack -sign <index.json> -sign-key <key>`). Core offers the first release that runs on the user's machine and is listed above the version they have installed, so a release listed below it is never offered, and an index that no longer lists the installed version offers nothing. Core never offers an older version. An update is offered only for a package installed from a registry, a registry URL or a GitHub release; one installed from a git repository, a folder or a package file is never checked, and its user installs it again from there.

A user sees and installs updates with these commands:

```bash
pluxy ext update --check     # check now and list what is offered
pluxy ext update             # check now and install every update offered
pluxy ext update acme/themes # only this package
```

`pluxy ext list` shows `(update: <version>)` beside a package with an update offered. An update goes through the same steps and the same consent as an install: when the new release is unverified, `pluxy ext update` asks, and exits 6 without a terminal unless the digest it shows is given with `--sha256`. Core never starts a package whose files changed after install, and an update does not change that.

When an install replaces a version, core keeps the old version's files as the package's previous version, one per package. `pluxy ext rollback acme/themes` switches back to it, and the package then has no previous version. When an enabled package's program is quarantined after repeated crashes within 10 minutes of its install and it has a previous version that no revocation core knows of covers, core rolls back on its own; `pluxy ext list` then shows `rolled back from <version>` with the reason. Core does not roll back to a previous version whose files are missing or changed since it was installed, or that a revocation core knows of covers. `pluxy ext rollback` first reads the previous version's index for revocations; the automatic rollback reads none and goes by those core already knows of. The version a package was rolled back from is not offered as an update again; the next newer release is.

`pluxy ext pin acme/themes` keeps a package at its version: it is never offered or given an update. `pluxy ext pin acme/themes@1.0.0` first installs that version from the package's own source, which a package installed from git, a folder or a package file cannot do. `pluxy ext unpin` ends it.

Core checks for updates only when asked, unless `packages.update_check` is on ([config.md](config.md#packages)), which makes it check once a day for updates and for revoked packages. `packages.auto_update` goes one step further: after the daily check, core installs an update by itself only when the installed package is verified, the new release is verified by the same signer, and the package is not pinned. An unverified package, a release from another signer, and a pinned package always wait for a person, so an update to an unverified release is never installed without the consent an install needs. Core installs only the archive the daily check offered, and only while its index is still verified by the same signer; when the registry changes either in between, the update waits for a person.
