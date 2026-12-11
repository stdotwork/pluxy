# next

`next/` holds pluxy: core (the proxy, a Go program), the provider extensions core starts, the
extension protocol and SDK, the UI kit with the web panel, and the desktop app. The Go code is one
module, `github.com/stdotwork/pluxy/next`. [docs/README.md](../docs/README.md) lists the docs.

## Layout

| Path | What it is |
| --- | --- |
| `cmd/pluxy` | Core and the `pluxy` command that manages it ([CLI](../docs/cli.md)). |
| `cmd/pluxy-pack` | Builds extension release archives and the bundled registry index; `-app-tools` packs the desktop app's native tools. |
| `cmd/pluxy-bench` | Measures the time and memory pluxy adds between a client and a mock upstream. |
| `cmd/pluxy-commentcheck` | Fails a change that adds a comment `AGENTS.md` does not allow (`make comment-check`; CI runs it as `comment-check.yml`). |
| `protocol/` | Extension protocol wire types and framing ([spec](../docs/protocol.md)). |
| `llm/`, `format/` | The internal request and streamed-reply model, and the client and upstream formats built on it. |
| `sdk/`, `conformance/` | Go SDK for extensions, and the conformance kit their tests run. |
| `extensions/` | Provider extensions: `openai-compatible`, `codex`, `claude`, `gemini`, `xai`, `antigravity`, `kimi`, `meta`, `devin`, each with a `*test` package faking its upstream; and the packages that come with pluxy beside them: `secret-guard`, `quota-alerts`, `ollama-quota`, `zai-quota`, `quota-history` and `cache-keeper`. |
| `examples/` | `scripted`, `oauth`, `pieces`, `auto`, `weekly-pacing` and `count`: example extensions. |
| `management/` | Management API types and client ([API](../docs/management-api.md)). |
| `wirecase/` | Case-insensitive checks of media types, auth schemes, URL schemes, hosts and header names. |
| `bounded/` | `bounded.ReadAll`, which reads a body up to a limit and reports a larger one. |
| `errclass/` | `errclass.Class`, an error's class carried as data rather than in its message. |
| `geminiembed/` | The checks on Gemini embedContent shapes and the reply writer that the `gemini` and `openai-compatible` extensions share. |
| `span/` | `span.FromMillis`, which checks a millisecond setting against `span.Max` (30 days) so a huge or negative value is refused, not wrapped. |
| `secret/` | `secret.Value`, a key or token that never prints, logs or encodes as itself. |
| `internal/` | Core's packages: `core`, `route`, `host`, `server`, `legacy`, `catalogue`, `cred`, `private`, `packages`, `panel`, `pages`, `logfile`, `usage`, `extconfig`. |
| `ui/` | The UI kit and the web panel's browser build ([README](ui/README.md)). |
| `app/` | The desktop app, in a Tauri 2 window ([README](app/README.md)). |
| `app-tools/` | Native programs the desktop app runs, in a cargo workspace of its own ([README](app-tools/README.md)). |
| `e2e/` | Black-box tests that drive the built core over HTTP. |
| `corpus/` | Differential test corpus ([README](corpus/README.md)). |

## Build and test

[AGENTS.md](../AGENTS.md#build-and-test) has the commands CI runs. `make` in this folder lists
targets that run them (`make check`, `make test`, `make ui`, `make app`, `make app-check`). From here:

```bash
go generate ./internal/panel     # builds the web panel core embeds; needs Bun
go build ./...
go vet ./...
CGO_ENABLED=1 go test -race -count=1 -timeout 20m ./...
```
