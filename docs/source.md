# Source layout

The repository root holds pluxy: core (the proxy, a Go program), the provider extensions core starts, the
extension protocol and SDK, the UI kit with the web panel, and the desktop app. The Go code is one
module, `github.com/stdotwork/pluxy`. See the [documentation index](README.md).

## Layout

| Path | What it is |
| --- | --- |
| `cmd/pluxy` | Core and the `pluxy` command that manages it ([CLI](cli.md)). |
| `cmd/pluxy-pack` | Builds extension release archives and the bundled registry index; `-core` also builds core stamped with that index and the coding-tool add-ons (`-core-archive` packs it as a release archive), `-sign-file` signs a file, `-clients` packs the coding-tool add-ons into `bundled/`, and `-app-tools` packs the desktop app's native tools. |
| `cmd/pluxy-bench` | Measures the time and memory pluxy adds between a client and a mock upstream. |
| `cmd/pluxy-commentcheck` | Fails a change that adds a comment `AGENTS.md` does not allow (`make comment-check`; CI runs it as `comment-check.yml`). |
| `sdk/protocol/` | Extension protocol wire types and framing ([spec](protocol.md)). |
| `sdk/llm/`, `sdk/format/` | The shared request and streamed-reply model, and the client and upstream formats built on it. |
| `sdk/`, `sdk/conformance/` | Go SDK for extensions, and the conformance kit their tests run. |
| `extensions/` | The extensions that come with pluxy: one folder per provider, each with a `*test` package faking its upstream, and the other packages beside them ([architecture](architecture.md#folders) lists them). |
| `examples/` | Example extensions. |
| `management/` | Management API types and client ([API](management-api.md)). |
| `sdk/quotereader/` | What the quota-reader extensions share, and their test kit (`quotereadertest`). |
| `sdk/wirecase/` | Case-insensitive checks of media types, auth schemes, URL schemes, hosts and header names. |
| `sdk/bounded/` | `bounded.ReadAll`, which reads a body up to a limit and reports a larger one. |
| `errclass/` | `errclass.Class`, an error's class carried as data rather than in its message. |
| `internal/openaiapi/` | The forwarding code shared by Codex API-key accounts and OpenAI-compatible providers. |
| `internal/geminiembed/` | The checks on Gemini embedContent shapes and the reply writer that the `gemini` and `openai-compatible` extensions share. |
| `internal/span/` | `span.FromMillis`, which checks a millisecond setting against `span.Max` (30 days) so a huge or negative value is refused, not wrapped. |
| `secret/` | `secret.Value`, a key or token that never prints, logs or encodes as itself. |
| `internal/` | Core's packages ([architecture](architecture.md#core) describes each). |
| `ui/` | The UI kit and the web panel's browser build ([README](../ui/README.md)). |
| `desktop/` | The desktop app, in a Tauri 2 window ([README](../desktop/README.md)). |
| `coding-tools/` | Native programs for coding tools, in a Cargo workspace shared by core and the desktop app ([README](../coding-tools/README.md)). |
| `tests/e2e/` | Black-box tests that drive the built core over HTTP. |
| `tests/corpus/` | Differential test corpus ([README](../tests/corpus/README.md)). |

## Build and test

[AGENTS.md](../AGENTS.md#build-and-test) has the commands CI runs. `make` at the repository root lists
the targets that run them. From the repository root:

```bash
go generate ./internal/panel     # builds the web panel core embeds; needs Bun
go build ./...
go vet ./...
CGO_ENABLED=1 go test -race -count=1 -timeout 20m ./...
```
