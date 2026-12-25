# protocol

Go package `github.com/stdotwork/pluxy/sdk/protocol`: the wire types and framing of pluxy's
extension protocol. The specification is [protocol.md](../../docs/reference/protocol.md); change the
protocol only together with it, and raise `Minor` for every addition.

| File | What it holds |
| --- | --- |
| `protocol.go` | Manifests, the handshake, calls, events, errors, and the minor version constants. |
| `hook.go`, `route.go`, `command.go`, `ui.go` | The frames and checks of hooks, routing strategies and virtual models, commands, and UI pieces. |
| `host.go` | Host calls, the permissions events and host calls need, and package IDs. |
| `frame.go`, `finish.go`, `rawpart.go` | Length-prefixed framing, decoding a streamed reply, and joining `raw.part` events. |
| `redact.go`, `redact_longest.go`, `pieces.go`, `secretname.go` | Removing secrets from replies and captures, and the names that mark a secret. |
| `lease.go` | The check of a credential lease. |
| `nativeonly/` | Parsing native-only `generate` calls. |
| `testdata/app-manifests/` | Manifest cases shared with the desktop app ([README](testdata/app-manifests/README.md)). |

From the repository root: `go test ./sdk/protocol/...`
