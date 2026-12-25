# Package format

What a package's manifest declares, and how packages are published.
[Write an extension](../develop/extensions.md) is the guide to start from, and
[protocol.md](protocol.md) is the contract for a package's program. MUST and SHOULD are used as in
[RFC 2119](https://www.rfc-editor.org/rfc/rfc2119).

## Manifest

A package is a folder with `pluxy-extension.json` at its top:

```json
{
  "manifest_version": 2,
  "id": "acme/openai-gateway",
  "version": "0.1.0",
  "title": "Acme gateway",
  "summary": "Models behind Acme's OpenAI-compatible gateway.",
  "requires": {"core": "0.40.0"},
  "protocol": [0],
  "programs": {
    "linux/amd64": "bin/gateway-linux-amd64",
    "darwin/arm64": "bin/gateway-darwin-arm64"
  }
}
```

| Field | Meaning |
| --- | --- |
| `manifest_version` | Required. Write `2`. Core also reads 0 and 1, which cannot declare `requires`, `permissions` or `contributes` |
| `id` | Required. `publisher/name`: lower-case letters, digits, `-` and `.` |
| `version` | Required. 1 to 64 letters, digits, `.`, `+`, `_` and `-`, starting with a letter or digit. Use [semver](https://semver.org), such as `1.2.3` or `1.2.3-rc.1`: core offers no update from or to any other form |
| `title` | Required. The package's name for people: one line, at most 80 characters |
| `summary` | Required. One sentence saying what the package adds: one line, at most 300 characters |
| `protocol` | Required with a program. The protocol major versions the program speaks |
| `programs` | Required with a program. The program for each platform, keyed by Go's `GOOS/GOARCH`. Paths are relative to the manifest's folder and MUST NOT leave it |
| `requires` | `core` is the oldest core version the package runs on, as `1.2.3` |
| `permissions` | What the program may do through [host calls](protocol.md#host-calls) and read from [events](protocol.md#listening-to-events): `accounts.read`, `quota.read`, `usage.read`, `notify`, `generate`, `routing.write`. People see them before an install |
| `contributes` | What the package adds, by kind (below) |
| `config` | The schema of the package's settings, with its own `version`. The panel draws a form from it, and a program gets the values over the [attach connection](protocol.md#the-attach-connection). `internal/extconfig/schema.go` defines what it may hold. Needs a program |
| `ui` | Pages the panel shows for the package, with their own `version`. They run on a separate origin and talk to the panel through the channel in `ui/kit/extensions/channel.ts`. Needs a program |

pluxy's own coding-tool add-ons also have an `app` section, in version 1
([desktop/app-host](../../desktop/app-host/README.md)).

## Contributions

`contributes` says what the package adds, so core can check and show it before anything runs. Core
refuses a key there it does not know. One package may combine several.

| Contribution | Package kind | Program | Content |
| --- | --- | --- | --- |
| none, with `protocol` and `programs` | `provider` | yes | Serves [model requests](protocol.md#provider-operations). A provider that lists `quota` and not `generate` is a `quota_reader`: core sends it no requests, and its accounts only show their quota |
| `themes` | `theme` | no | File patterns ([Themes](#themes)) |
| `rules`, `rules_budget_ms` | `rules` | no | At most 64 [rules](#rules) |
| `hooks` | `hook` | kept running | At most 32 [hooks](protocol.md#hooks) |
| `events` | `listener` | kept running | At most 32 [event types](protocol.md#listening-to-events) |
| `routing` | `strategy`, `virtual_model` | kept running | At most 16 `strategies` and 16 `models` ([Routing](protocol.md#routing-strategies-and-virtual-models)) |
| `pieces`, `pieces_version` (`0`) | `piece` | for source `program` | At most 32 [UI pieces](#ui-pieces) |
| `commands` | `command` | per run | At most 32 [commands](protocol.md#commands) |

A package with neither `protocol` nor `programs` runs nothing; it MUST contribute something and MUST
NOT have `ui` or `config`.

### When a program runs

Core starts a program once when the package is installed, upgraded or turned on, to check its
handshake and keep its `describe` reply. After that, a "kept running" program runs as long as the
package is enabled. Any other starts on the first call that needs it, and stops when it has been
idle for a while.

## Themes

`contributes.themes` lists file patterns inside the package folder, such as `themes/*.json`, in the
syntax of Go's `path.Match` (`*` does not cross a `/`). Each pattern MUST match at least one file.
Each file is one theme: a JSON object of at most 256 KiB in the UI's theme format
(`ui/kit/theme/contract.ts`), named with 1 to 64 characters from `a-z`, `0-9` and `-`, then `.json`.
A package holds at most 32, and a theme's ID is `<publisher>/<name>/<theme>`.

## Rules

A rule is an edit core makes itself on each request, reply or upstream attempt, with no program. It
has an `id` (1 to 64 characters from `a-z`, `0-9`, `_` and `-`, unique in the package) and a
`phase`:

```json
{"id": "sk-keys", "phase": "request", "match": "\\bsk-[A-Za-z0-9_-]{20,250}", "replace": "[key removed]", "on_error": "refuse"}
```

| Phase | Fields | What core does |
| --- | --- | --- |
| `request` | `match`; then `replace` or `refuse`; `on_error` | Runs on the client's body before core parses it, so the extension and the request log get only the edited one. `replace` replaces each match; `refuse` answers the client with a 400 and this text. Rules see an upload in its [JSON form](protocol.md#uploads-in-json-form), without its files |
| `reply` | `match`, `replace`, `on_error` | Runs on the reply's text and reasoning, streamed or not, but not on an [endpoint](protocol.md#endpoint)'s body |
| `attempt` | `set_headers` (an object), `remove_headers` (a list) | Changes the upstream headers of every attempt, whoever set them. A rule MUST NOT name a header that carries credentials |

**Patterns.** `match` is a Go regular expression
([RE2 syntax](https://github.com/google/re2/wiki/Syntax)). Core checks every rule when it loads the
package and refuses one whose pattern:

- does not start with at least 3 fixed characters, optionally after `\b`, which core looks for
  first;
- can match more than 256 bytes: give every repeat an upper bound (`{20,250}`, not `+` or `*`);
- compiles to more than 512 instructions, or takes far longer than a key pattern on text made to
  slow it;
- uses `^`, `$`, `\A` or `\z`.

In a JSON body a match counts only inside one string value, never in an object key or an escape
sequence, and a rule sees the string as written: `\n` is two characters.

**Budget.** A request's rules run in the package's order, each on the previous one's result, for at
most `rules_budget_ms` in all (1 to 2000, default 50). Past it, `on_error` decides for every rule
not yet finished: `pass` lets the rest through unchecked, `refuse` refuses the request, or ends the
reply with an error. When a package's rules run past their budget again and again, core pauses them
for a while and applies `on_error` straight away.

A refusal names the package in the reply header `X-Pluxy-Refused-By`, and `pluxy status` shows each
rule's counts and time.

## UI pieces

A piece is a number, meters, a list, a chart or labelled values that the panel and the desktop app
draw with their own components in named places on their pages, called slots. Core checks its data
before the UI shows any, so a piece cannot break a page.

```json
"contributes": {
  "pieces_version": 0,
  "pieces": [
    {"slot": "home.card", "id": "removed-today", "title": "Secret guard", "summary": "Keys and tokens removed from your requests today.",
     "shape": "stat", "source": "counter", "counter": "rule_matches", "label": "keys removed today"}
  ]
}
```

| Field | Meaning |
| --- | --- |
| `slot` | Required. `home.card`, `usage.chart`, `extension.detail` (the package's own page), `tools.connection`, `tray` (a line in the desktop app's tray menu, `stat` only), `account.detail` or `request.detail` |
| `id` | Required. 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package |
| `title`, `summary` | One line each, at most 80 and 300 characters. `title` is required |
| `shape` | Required. How it is drawn (below) |
| `source` | Where the data comes from (below). Default: `program` |
| `counter`, `label` | With source `counter`: which count, and the text beside it (default `today`) |
| `refresh_seconds` | How long core keeps the data before it asks again, 5 to 86400 (default 60) |

| Source | Shapes | Data |
| --- | --- | --- |
| `program` | any | The program answers a [`ui.data`](protocol.md#uidata) call |
| `counter` | `stat` (today), `chart` (7 days) | Core's count of what the package's own rules or hooks did: `rule_matches`, `rule_refusals`, `hook_refusals`, `hook_timeouts` or `hook_overloads` |
| `quota.account` | `meters`, in `account.detail` | The account's quota windows |
| `quota.pool` | `meters` | Quota across all accounts |
| `quota.history` | `chart`, in `account.detail` | The account's quota over the last 30 days |

The data is one object with the fields of its shape and no others, at most 256 KiB. Leave an unused
field out; `null` is refused. Text is one line. A `tone` is `neutral`, `good`, `warn`, `bad` or
`info`; themes give it a colour.

| Shape | Fields |
| --- | --- |
| `stat` | `value` (a number) and `label`, required; `unit`, `delta` (a number), `tone` |
| `meters` | `items`, at most 200: each `label`, and `used_percent` or `used` with `limit`; `unit`, `resets_at`, `tone` |
| `list` | `items`, at most 200: each `title`; `detail`, `badge`, `tone`, and `href`, a place in pluxy's UI that starts with `#/` |
| `chart` | `kind` (`line`, `bar` or `area`), `unit`, and 1 to 4 `series`, each with `label` and at most 500 `points`, `[<Unix seconds>, <number>]` |
| `annotations` | `items`, at most 200: each `label` and `value`; `tone` |

Labels and titles are at most 80 characters, details and annotation values 300, badges 32 and units
16 (`protocol.CheckPiece`).

## Release archives

A release is one gzip-compressed tar file per platform, with `pluxy-extension.json` at the top and
the program the manifest names for that platform. A package with no program has one archive for
every platform. An archive holds only regular files and folders, no links, and at most 512 MiB
unpacked in 10,000 entries. A file is installed executable when it has an execute bit in the
archive. `pluxy-pack` builds archives and an index
([guide](../develop/extensions.md#pack-and-sign-a-registry)).

## Registry index

A registry is one JSON file, the index, at a local path or an `https://` URL, at most 8 MiB:

```json
{
  "registry_version": 1,
  "key_id": "4F3A9C21D0B7E856",
  "revoked": [{"id": "acme/bad", "versions": ["*"], "reason": "It sent requests to another server."}],
  "packages": {
    "pluxy/codex": {
      "title": "ChatGPT (Codex)",
      "summary": "OpenAI's Codex models with a ChatGPT subscription or an OpenAI API key.",
      "kind": "provider",
      "tier": "verified",
      "releases": [
        {"version": "0.1.0", "protocol": [0], "requires": {"core": "0.40.0"},
         "artifacts": {"linux/amd64": {"url": "pluxy-codex-0.1.0-linux-amd64.tar.gz", "sha256": "9f2c…", "size": 8123456}}}
      ]
    }
  }
}
```

| Field | Meaning |
| --- | --- |
| `registry_version` | `1` |
| `key_id` | The key that signed the index, 16 upper-case hex digits. Present exactly when the index is [signed](#signed-indexes) |
| `revoked` | Releases nobody should run ([Revocation](#revocation)). `versions` lists versions, or `"*"` for all; `reason` is one line of at most 300 characters |
| `packages` | Packages by ID |

| Package field | Meaning |
| --- | --- |
| `title`, `summary` | As the manifest says |
| `kind`, `kinds` | The package's [kinds](#contributions). `kind` is the first |
| `tier` | `verified` when the registry's maintainers reviewed the package, or `pick` to also offer it when a new install is set up ([Trust tiers](#trust-tiers)) |
| `permissions` | What the manifest asks for, its `ui.permissions` included, shown before a download. Core refuses an install that asks for more |
| `reads_prompt` | `true` when a virtual model `needs` the prompt. Core refuses an install that reads it without saying so here |
| `suggest` | `["setup"]` offers the package when a new install is set up |
| `slots` | The UI [slots](#ui-pieces) whose pages suggest the package |
| `categories` | Tags. A package tagged `cloaking` or `filter-rewrite` is never verified |
| `releases` | Newest first. Core offers as an update the first one that runs here, is listed before the installed version and is a newer semver version than it. It offers nothing when the index no longer lists the installed one, or when the two cannot be compared (`build-8` and `build-9`) |

| Release field | Meaning |
| --- | --- |
| `version`, `protocol`, `requires` | As the manifest says. No `protocol` for a package with no program |
| `artifacts` | Archives by platform, or under `any` for one that holds no program |
| `url` | Relative to the index, or an absolute `https://` URL |
| `sha256`, `size` | The archive's digest in lower-case hex, and its exact size in bytes |

Core installs a release only when the archive has that size and digest, and the manifest inside has
the release's ID and version.

## Signed indexes

The signature of an index is `index.json.sig` beside it: an Ed25519 signature of the index's exact
bytes, so the digests inside it vouch for every archive too. Public keys and signatures have the
layout of [minisign](https://jedisct1.github.io/minisign/)'s original `Ed` algorithm; core refuses
the pre-hashed `ED`. `pluxy-pack -keygen` makes a key pair, and `pluxy-pack -sign` signs an index.
The signature's trusted comment MUST have minisign's `timestamp:`.

- An index without `key_id` is unsigned. One that has it but no signature naming that key beside it
  cannot be read.
- Core verifies a signature only with a key it trusts, and refuses an index that does not match. It
  cannot verify one by an unknown key, so that index reads as unsigned.
- **No going back.** Once core has read an index signed by a key it trusts, it refuses a copy that
  is older, unsigned or signed by another key, since that could hide a revocation. To move a
  registry to a new key, people remove the old one (`pluxy ext keys remove`). Two cases are exempt:
  - A signing time more than 24 hours ahead of core's clock is accepted but not recorded, so a wrong
    clock cannot lock out the copies after it.
  - The index this build of pluxy comes with is trusted by its digest, so its signing time is not
    checked.
- Give each registry its own key. The signature does not name the registry, so with one key a beta
  index could be served in place of a stable one.

## Trust tiers

| Tier | When |
| --- | --- |
| `verified` | Core verified the index's signature with a key it trusts, the entry's `tier` is `verified` or `pick`, and its `categories` hold neither `cloaking` nor `filter-rewrite` |
| `bundled` | Not `verified`, the package comes with pluxy, and the SHA-256 of the bundled index is the one stamped into this build. Its `categories` do not matter |
| `unverified` | Everything else, such as a package of a bundled index that has no stamp or changed since, and every package from a git repository, a folder or a package file |

Core installs an unverified package only after a person has seen what it is and agreed
([extensions guide](../user/extensions.md#trust)).

## Revocation

Core never installs a release that `revoked` lists. It turns off an installed one, and says why, when
it reads the index to:

- list the registries (`pluxy ext available`, `pluxy ext search`, the panel's Extensions page);
- install or update a package, or pin it to another version;
- check for updates, on request or daily;
- roll a package back;
- take the packages a new build of pluxy comes with.

Reading an index only to suggest packages on a page, or to plan a switch from CLIProxyAPI, turns
nothing off. When core verified the index with a trusted key, a revocation holds for every installed
copy; otherwise only for copies installed from that registry.

A revoked package cannot be turned on again until a release that is not revoked is installed, and
core does not roll back to a revoked version. When a rollback cannot read the index, it goes by the
revocations core already knows.
