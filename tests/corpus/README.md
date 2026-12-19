# Differential test corpus

Each case sends one client request to pluxy, whose provider points at a fake upstream that records
every request and answers with scripted replies. The runner compares what pluxy did (the reply the
client got and the requests that reached the upstream) with `recorded_old_core` in the case file:
the reply CLIProxyAPI gave for the same case. Why the corpus exists is in
[docs/design/corpus.md](../../docs/design/corpus.md).

## Rules

- Never edit or regenerate `recorded_old_core`. Nothing here runs CLIProxyAPI; the recordings are
  the reference. A case without one fails.
- pluxy must match the recording except where the case lists an exception, each with `path`,
  `reason` and `kind`: `intended` (pluxy differs on purpose) or `gap` (does not match yet).
  `want` pins the value pluxy must give at `path`, and `absent` requires no value there; where
  pluxy is meant to differ, pin it.
- `sent` pins a value to the one the client sent at that field in the case (absent when the client sent
  none): use it where pluxy leaves the client's field alone and the value changes from case to case.
  Over HTTP the client's value is read from the client request at the same position as the upstream
  request when both counts match, else from any of them; over WebSocket, from the frames the client sent.
  Set one of `want`, `absent` or `sent`.
- An exception that covers no difference fails the case. Global exceptions in `cases/corpus.json`
  fail only if they cover nothing in the whole corpus. The same file's `providers` object holds
  exceptions for the cases of one provider (`providers.<provider folder>.exceptions`); they fail the
  same way, over that provider's cases. The run also corrupts each value of pluxy's
  observation in turn and fails if the case still passes.
- A new case needs a `recorded_old_core` that already exists: copy it unchanged from an existing
  case with the same request and scripted upstream replies, and say which in `description`. A
  behaviour CLIProxyAPI never had is not a corpus case: pin it in a Go test beside the code.
- A new provider needs an entry in `Providers` and a new extension an entry in `NewCoreExtensions`
  (both in `cores.go`).

## Run it

From the repository root:

```bash
go test -count=1 -v -run TestCorpus ./tests/corpus
PLUXY_CORPUS_CASE='openai-chat/openai-compatible/<name>' go test -count=1 -v -run TestCorpus ./tests/corpus
```

| Variable | Effect |
| --- | --- |
| `PLUXY_CORPUS_CASE=regexp` | Run only cases whose `format/provider/name` matches. |
| `PLUXY_CORPUS_REPORT=path` | Also write the report to a file. |
| `PLUXY_CORPUS_DUMP_NEW=dir` | Write each of pluxy's observations to a file in `dir`, to read the values an exception's `want` needs. |
| `PLUXY_CORPUS_LOGS=1` | With `-v`, log the core's output. |

## Layout

- `cases/<client format>/<provider>/<name>.json`: one case per file; `cases/corpus.json` holds
  settings for every case. The case schema is the types in `case.go`.
- `cores.go`: how each provider is pointed at the fake upstream; `upstream.go`, `websocket.go`,
  `connect.go`: the fake upstream; `observe.go`, `diff.go`, `report.go`: the observation and its
  comparison; `corpus_test.go`: the test.
- Paths in `exceptions`, `volatile` and `unordered` join keys with `.` and put indexes in brackets
  (`client.events[2].data.choices[0].delta`, `upstream[0].headers.User-Agent`); `*` matches any
  key and `[*]` any index.
- Headers are compared by value except `Connection`, `Content-Length`, `Date`, `Host`, `Keep-Alive`
  and `Transfer-Encoding`. Object key order is not compared; array order is, except under
  `unordered`. Timing is not compared.
- pluxy runs as a separate program on a random local port with a cleared environment, one account
  keyed `sk-Cq7Vx2Np9Lw4Zr8`, and the client key `corpus-client-key`.
