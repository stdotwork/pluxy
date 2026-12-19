# management

The Go package for pluxy's management API: the request and reply types of every call, and a client
for it. Core's handlers write these types and the clients read them, so the two cannot drift.

- `types.go`: the types, and `APIVersion`, the number `GET /status` reports as `management_api`.
- `client.go`: a client that calls a core's management API and turns its error replies into
  `APIError` values.
- `events.go`: the event stream's types (`Event`, `PackageChanged`) and the event names.
- `eventsclient.go`: `Client.Events`, which follows `GET /events` and hands each event to a function.
- `network.go`: the types of `GET /network`, the ways other computers reach core, and the detail of each.
- `link.go`: the types of a home and its devices ([link.md](../docs/link.md)).
- `commandsclient.go`: `Client.Commands`, which lists the commands of the packages that are turned on, and `Client.RunCommand`, which runs one and hands each line of its output to a function.

The API is described in [`docs/management-api.md`](../docs/management-api.md) and the commands that use it in [`docs/cli.md`](../docs/cli.md).

From the repository root: `go test ./management`
