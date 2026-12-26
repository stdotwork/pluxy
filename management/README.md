# management

The Go package for pluxy's management API: the request and reply types of every call, and a client
for it. Core's handlers write these types and the clients read them, so the two cannot drift.

- `types.go`: the types, and `APIVersion`, the number `GET /status` reports as `management_api`.
- `client.go`: a client that calls a core's management API and turns its error replies into
  `APIError` values.
- `events.go` and `eventsclient.go`: the event stream's types and names, and `Client.Events`, which
  follows `GET /events`.
- `network.go`: the types of `GET /network`, the ways other computers reach core.
- `link.go`: the types of a home and its devices ([home link](../docs/internals/home-link.md)).
- `commandsclient.go`: `Client.Commands` and `Client.RunCommand`, for the commands packages add.

The API is described in the [management API reference](../docs/reference/management-api.md) and the
commands that use it in the [CLI reference](../docs/reference/cli.md).

From the repository root: `go test ./management`
