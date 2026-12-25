# The differential corpus

Someone moving from CLIProxyAPI to pluxy should not have to change the coding tools they point at
it. The corpus in `tests/corpus` checks the part of that a recording can show: it sends pluxy the
requests CLIProxyAPI was once sent and compares what pluxy does with what CLIProxyAPI did. How to
run it and how to write a case is in [tests/corpus/README.md](../../tests/corpus/README.md).

## What a case compares

A case sends one client request, or a short series of them, to pluxy. pluxy's provider account
points at a fake upstream that answers with replies scripted in the case and records every request
it gets. The runner then compares two things with CLIProxyAPI's recording of the same case:

- the requests that reached the upstream, in the fields and order that matter;
- the reply the client got: status, headers, body, stream events and errors.

Cases are grouped by client endpoint (Chat Completions, Responses over HTTP and WebSocket, Anthropic
Messages, Gemini, images, model lists and a few management calls), each against the providers that
serve it.

## The bar

pluxy must do what CLIProxyAPI did on every case, except where the case lists an exception with its
reason:

- `intended` when pluxy differs on purpose, such as passing a request to the upstream unchanged where
  CLIProxyAPI rewrote it, or a safer default such as sending CORS headers only for listed origins;
- `gap` when pluxy does not match yet.

An exception also pins pluxy's own value where it differs, so the corpus records pluxy's behaviour
as well as excusing the difference. The runner keeps the exceptions honest: one that covers no
difference fails, and the runner changes each value of pluxy's reply in turn and fails if the case
still passes, so an exception cannot hide a difference it was not written for.

Behaviour CLIProxyAPI never had has nothing to compare with, so it is tested in Go beside the code,
not in the corpus.

## Codex API keys

An OpenAI API key under Codex gets the request as the client wrote it, not the shaping a ChatGPT
subscription needs (the hosted image tool, `store` off, `include`, `instructions` and
`parallel_tool_calls` filled in, a string `input` wrapped in a message, the system role turned into
developer, sampling and state fields removed). The recordings for these cases were made with an API
key under the old shaping, so the `codex` and `codex-ws` entries under `providers` in
`cases/corpus.json` list each of those fields as `sent`: pluxy's value must be the client's. The
ChatGPT sign-in cases (`codex-oauth` and `codex-siwc`) still match the recordings.

## The recordings

Each case file holds CLIProxyAPI's reply in `recorded_old_core`, recorded from live runs. The corpus
never builds or runs CLIProxyAPI, and the recordings cannot be made again, so they are never edited
or regenerated: they are the lasting reference. A new case reuses the recording of an existing case
with the same request and scripted upstream replies.

The corpus runs in the full Go suite, which CI runs in merge-queue groups and on pull requests with
the `full-ci` label ([ci.md](../operations/ci.md)). For a change to the corpus or to translation, run
it locally first.
