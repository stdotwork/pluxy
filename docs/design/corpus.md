# The corpus: pluxy's replies against CLIProxyAPI's

Someone moving from CLIProxyAPI to pluxy should not have to change the coding tools they point at
it. The differential test corpus in `tests/corpus` checks the part of that a recording can show: it
sends pluxy the same requests that CLIProxyAPI was once sent, and compares what pluxy does with what
CLIProxyAPI did. The recordings are a regression reference, not the goal: where pluxy does better
on purpose, the case says so. This page explains what the corpus compares and the bar it sets. How
to run it and how to add a case is in [`tests/corpus/README.md`](../../tests/corpus/README.md).

## What a case compares

A case sends one client request (or a short series of them) to pluxy, whose provider account points
at a fake upstream server. The fake upstream answers with replies scripted in the case and records
every request it gets. The corpus then compares two things with CLIProxyAPI's recording of the same
case:

- the requests that reached the upstream, in the fields and order that matter;
- the reply the client got: status, headers, body, stream events and errors.

The cases are grouped by client endpoint (OpenAI Chat Completions; OpenAI Responses over HTTP and
WebSocket, and its compaction endpoint; Anthropic Messages; Gemini GenerateContent and
Interactions; image generation; the Codex CLI's search endpoint; model lists), each against the
providers that serve it. A few cover management API calls: account quotas, account model lists and
the import of a Vertex service account.

## The bar

pluxy must do what CLIProxyAPI did on every case, except where the case lists an exception with
its reason:

- `intended` when pluxy differs on purpose, such as passing a request to the upstream unchanged
  where CLIProxyAPI rewrote it, or a safer default (CORS headers only for listed origins, where
  CLIProxyAPI allowed every origin);
- `gap` when pluxy does not match yet and the difference is still to be settled.

An exception can also pin pluxy's own value, so it records pluxy's behaviour as well as excusing
the difference. The runner keeps the list honest in two ways: an exception that covers no
difference fails its case, and the test changes each value of pluxy's reply in turn and fails if
the case still passes, so an exception cannot hide a difference it was not written for.

An exception can be scoped three ways. It can sit in one case file. It can sit in `cases/corpus.json`
and apply to every case. Or it can sit under that file's `providers` and apply to the cases of one
provider (one folder under `cases/<client format>/`), which is where a difference that comes from one
provider's accounts belongs.

An exception can pin pluxy's value in a third way, `sent`: pluxy's value at that field must be the
one the client sent in that case, or absent when the client sent none. It states a difference whose
value changes from case to case, and whose reason is that pluxy leaves the client's field alone. For a
request over HTTP the client's value is read from the case's own client request, the one at the same
position as the upstream request when the case sent as many requests as the upstream received, else
any of them; over WebSocket, from the frames the client sent. The pin is as strict as `want`: a value
that is not the client's, a field the exception does not list, and any other difference in the case
fail it, and the run's corruption of each value of pluxy's reply fails it too.

The Codex API-key cases use both. Since [#1525](https://github.com/stdotwork/pluxy/commit/f40fd20a73f6b33b87034b4b4b8c77d8843d4b39) an OpenAI API key under Codex gets the request as the
client wrote it, where today's core gave it the ChatGPT subscription's shaping (the hosted image tool,
`store` off, `include`, `instructions` and `parallel_tool_calls` filled in, a string `input` wrapped in
a message, the system role turned into developer, sampling and state fields removed). Their recordings
were made with an API key, so they still show that shaping, and the ChatGPT sign-in cases (`codex-oauth`
and `codex-siwc`) still match it. The `codex` and `codex-ws` entries under `providers` list the fields
[#1525](https://github.com/stdotwork/pluxy/commit/f40fd20a73f6b33b87034b4b4b8c77d8843d4b39) stopped shaping, each as `sent`, with one reason.

The bar covers what pluxy keeps. The CLIProxyAPI `config.yaml` settings pluxy leaves out are
named in the log when a `config.yaml` sets them ([config.md](../config.md)).

## The recorded replies

Each case file holds CLIProxyAPI's reply, recorded from live runs of the copy of CLIProxyAPI that
this repository held until pluxy replaced it (in the case files, the field `recorded_old_core`).
The corpus compares pluxy with those recordings. It never builds or runs CLIProxyAPI.
The [full Go suite](../ci.md) in `core.yml` runs the corpus. The quick suite on a typical
pull request skips it. For a change to the corpus or a translation, run
`go test -count=1 ./tests/corpus` from the repository root or use the `full-ci` label on a
pull request that runs `core.yml`.

The recordings cannot be made again, so they are never edited or regenerated: they are the lasting
regression check. A new case reuses the recording of an existing case whose request and scripted
upstream replies are the same. A behaviour CLIProxyAPI never had has nothing to compare with, so it
is pinned in a Go test beside the code instead. The rules for cases are in
[`tests/corpus/README.md`](../../tests/corpus/README.md#rules).
