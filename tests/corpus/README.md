# Differential corpus

Each case sends a client request to pluxy, whose provider points at a fake upstream that records
every request and answers with scripted replies. The runner compares what pluxy did with
`recorded_old_core` in the case file: what CLIProxyAPI did for the same case. Why the corpus exists
and the bar it sets are in [docs/internals/corpus.md](../../docs/internals/corpus.md).

## Run it

From the repository root:

```bash
go test -count=1 -v -run TestCorpus ./tests/corpus
PLUXY_CORPUS_CASE='openai-chat/openai-compatible/<name>' go test -count=1 -v -run TestCorpus ./tests/corpus
```

| Variable | Effect |
| --- | --- |
| `PLUXY_CORPUS_CASE=regexp` | Run only the cases whose `format/provider/name` matches. |
| `PLUXY_CORPUS_REPORT=path` | Also write the report to a file. |
| `PLUXY_CORPUS_DUMP_NEW=dir` | Write each of pluxy's observations to `dir`, to read the values an exception's `want` needs. |
| `PLUXY_CORPUS_LOGS=1` | With `-v`, log core's output. |

## Rules

- Never edit or regenerate `recorded_old_core`. Nothing here runs CLIProxyAPI. A case without a
  recording fails.
- A new case copies `recorded_old_core` unchanged from an existing case with the same request and
  scripted upstream replies, and says which in `description`. Behaviour CLIProxyAPI never had is not
  a corpus case: test it in Go beside the code.
- A new provider needs an entry in `Providers`, and a new extension one in `NewCoreExtensions`, both
  in `cores.go`.

## Exceptions

pluxy must match the recording except where an exception covers the difference. Each exception has
a `path`, a `reason` and a `kind`: `intended` (pluxy differs on purpose) or `gap` (does not match
yet). It also sets one of:

- `want`: the value pluxy must give at `path`;
- `absent`: pluxy must give no value there;
- `sent`: pluxy's value must be the one the client sent at that field in the case, or absent when the
  client sent none. Use it where pluxy leaves the client's field alone and the value changes from case
  to case. Over HTTP the client's value comes from the client request at the same position as the
  upstream request when both counts match, else from any of them; over WebSocket, from the frames
  the client sent.

Exceptions live in three places:

- in a case file, for that case;
- in `cases/corpus.json`, for every case;
- under `providers.<provider folder>.exceptions` in `cases/corpus.json`, for the cases of one provider.

An exception that covers no difference fails: one in a case file fails that case, and a global or
provider exception fails when it covers nothing in any case it applies to. The run also corrupts each
value of pluxy's observation in turn and fails if the case still passes.

## Case files

- `cases/<client format>/<provider>/<name>.json` holds one case. The schema is the types in
  `case.go`.
- Paths in `exceptions`, `volatile` and `unordered` join keys with `.` and put indexes in brackets
  (`client.events[2].data.choices[0].delta`, `upstream[0].headers.User-Agent`). `*` matches any key
  and `[*]` any index.
- Headers are compared by value, except `Connection`, `Content-Length`, `Date`, `Host`, `Keep-Alive`
  and `Transfer-Encoding`. Object key order is not compared. Array order is, except under
  `unordered`. Timing is not compared.
- pluxy runs as a separate program on a random local port with a cleared environment, one account
  keyed `sk-Cq7Vx2Np9Lw4Zr8`, and the client key `corpus-client-key`.

`cores.go` points each provider at the fake upstream; `upstream.go`, `websocket.go` and `connect.go`
are the fake; `observe.go`, `diff.go` and `report.go` record and compare; `corpus_test.go` is the
test.
