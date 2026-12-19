# protocol

Go package `protocol`: the wire types and framing of pluxy's extension protocol.

- `protocol.go`: wire types for manifests, handshakes, calls, events and errors; `hook.go`,
  `route.go`, `command.go` and `ui.go`: the calls and checks of hooks, routing strategies, commands
  and UI pieces; `host.go`: the permissions events and host calls need, and package IDs.
- `frame.go`, `finish.go`, `rawpart.go`: length-prefixed framing, streamed reply decoding, and joining `raw.part` events.
- `pieces.go`, `redact.go`, `redact_longest.go`, `secretname.go`, `lease.go`: secret collection and redaction from error replies and upstream captures, the names that mark a secret, and the check of a credential lease.
- `nativeonly/`: rules for native-only `generate` calls.
- `testdata/app-manifests/`: shared manifest test cases ([README](testdata/app-manifests/README.md)).

The specification is [docs/protocol.md](../../docs/protocol.md); change the protocol only together with it.

From the repository root: `go test ./sdk/protocol/...`
