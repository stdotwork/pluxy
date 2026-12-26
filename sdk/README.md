# sdk

The Go SDK for pluxy extensions: `github.com/stdotwork/pluxy/sdk`. It implements the extension side
of the [extension protocol](../docs/reference/protocol.md), so a program only writes handlers.
[extensions.md](../docs/develop/extensions.md) is the guide to writing a package with it.

```go
func main() {
	err := sdk.ServePackage(sdk.Extension{
		Generate: generate,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

`sdk.ServePackage` reads the ID and version from the manifest before calling `sdk.Serve`.
Use `sdk.Serve` directly to supply those fields yourself. It does the handshake, framing, cancellation and shutdown, and lists in `describe` the
operations whose handlers `sdk.Extension` sets. `pluxy ext new <folder> --kind <kind>` writes a
working package to start from.

| Package | What it is |
| --- | --- |
| `sdk` | `Serve` and `Extension`; streams, logins, hooks, routers, host calls, pieces and commands; `NewClient`, the HTTP client that applies an account's proxy, headers and payload rules, captures upstream traffic, sends alive frames and follows redirects only to the same origin. |
| `sdk/protocol` | The wire types and framing ([README](protocol/README.md)). |
| `sdk/llm` | pluxy's model of a request and its streamed reply: items, events, usage and errors. |
| `sdk/format` | Parsers and encoders for the client formats (`openaichat`, `openairesponses`, `anthropicmessages`, `geminigenerate`) and server-sent events (`sse`). `format.ParserVersion` is what `describe`'s `native_parser` names. |
| `sdk/payload` | The payload rules engine. |
| `sdk/conformance` | The conformance kit: starts a program as core does and checks it against the protocol. |
| `sdk/quotereader` | A ready provider for services whose accounts only show their quota. |
| `sdk/bounded` | Reads a whole body up to a size limit. |
| `sdk/wirecase` | Compares HTTP values whose letter case carries no meaning. |
| `sdk/limitkind` | Tells from an upstream's error text whether a 429 is a rate limit or a used-up quota. |
| `sdk/sdktest` | Helpers for extensions' own tests. |

## Testing a program

A program's test builds it and runs the conformance kit:

```go
func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	conformance.Run(t, conformance.Target{Manifest: manifest, Prepare: prepare})
}
```

`Target` says how to make the upstream act out each check; what it needs for each kind of package is
in [extensions.md](../docs/develop/extensions.md). `examples/` holds whole packages with their
tests, and `extensions/` the providers and packages that come with pluxy.

From the repository root: `go test ./sdk/...`
