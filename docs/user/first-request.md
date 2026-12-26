# Send a first request

This sends one chat request through core to an OpenAI-compatible service, without changing any
coding tool's settings. The service may charge for it. Use a Linux or macOS terminal on the
computer that runs core.

Start pluxy first with `pluxy start`. In a [source build](../../README.md#quick-start), write `./pluxy`
for `pluxy` below.

## Add an account

If you added an account during setup, skip to [Send the request](#send-the-request). Otherwise, add
one, with your service's API base URL in place of the example (the address you would give a client,
without `/chat/completions`). It offers to install what the account needs first:

```bash
pluxy add openai-compatible --input base_url=https://api.example.com/v1
```

Enter the provider's API key when asked, or leave it blank for a local server that takes none. For a
service that speaks OpenAI Chat Completions, press Enter to accept the default API format and quota
check.

For another provider, `pluxy add` lists them all. See [Accounts](accounts.md).

## Send the request

```bash
pluxy ask "Say hello"
```

This sends the message as an app would, prints the answer, and says which account gave it. It uses the
model you asked last, or the first one that chats; `--model` names another.

To send the same request from an app or a script, use pluxy's address, a client key and a model:
`pluxy status`, `pluxy keys` and `pluxy models` show them. Client keys are for requests like this one;
the management key is only for the panel and `pluxy` commands. Replace `<key>` and `<model-id>`, and the
address if `status` showed another one (for `0.0.0.0`, use `127.0.0.1` with the same port). The pipe
passes the key to curl without putting it in your shell history.

```bash
address=127.0.0.1:7589
key='<key>'
printf 'Authorization: Bearer %s\n' "$(pluxy key show "$key")" |
  curl -sS -H @- -H 'Content-Type: application/json' \
    "http://$address/v1/chat/completions" \
    -d '{"model":"<model-id>","messages":[{"role":"user","content":"Say hello"}]}'
```

The reply is in `choices[0].message.content`. `pluxy history` lists the requests, and `pluxy why` tells
what happened to one.

## If the request fails

| Symptom | What to check |
| --- | --- |
| No models | `pluxy account list` for the sign-in, then `pluxy model refresh`. A quota-only account serves no requests. |
| Connection refused | That core is still running and `address` matches its address and port. |
| 401 | That `key` is a name or ID `pluxy key list` shows. |
| Model not found | Copy the name from `pluxy model list`; `pluxy route <model>` shows which accounts can serve it. |
