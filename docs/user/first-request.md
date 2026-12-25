# Send a first request

This sends one chat request through core to an OpenAI-compatible service, without changing any
coding tool's settings. The service may charge for it. Use a Linux or macOS terminal on the
computer that runs core.

Start core first: `pluxy serve` after a [release install](install.md), or `./pluxy serve` in a
[source build](../../README.md#quick-start). Leave it running and open a second terminal. In a
source build, write `./pluxy` for `pluxy` below.

## Add an account

If you added an account during setup, skip to [Choose a model](#choose-a-model). Otherwise, install
the OpenAI-compatible provider and add an account, with your service's API base URL in place of
the example (the address you would give a client, without `/chat/completions`):

```bash
pluxy ext install pluxy/openai-compatible
pluxy account add pluxy/openai-compatible --input base_url=https://api.example.com/v1
```

Enter the provider's API key when asked, or leave it blank for a local server that takes none. For a
service that speaks OpenAI Chat Completions, press Enter to accept the default API format and quota
check.

For another provider, `pluxy ext available` lists the packages and `pluxy account methods` the
sign-in methods. See [Accounts](accounts.md).

## Choose a model

```bash
pluxy status
pluxy model list
pluxy key list
```

Note the address after `answers at`, a model your account serves, and the ID of a client key. Client
keys are for requests like this one; the management key is only for the panel and `pluxy` commands.

## Send the request

Replace `<key-id>` and `<model-id>`, and the address if `status` showed another one (for
`0.0.0.0`, use `127.0.0.1` with the same port). The pipe passes the key to curl without putting
it in your shell history.

```bash
address=127.0.0.1:7589
key_id='<key-id>'
printf 'Authorization: Bearer %s\n' "$(pluxy key show "$key_id")" |
  curl -sS -H @- -H 'Content-Type: application/json' \
    "http://$address/v1/chat/completions" \
    -d '{"model":"<model-id>","messages":[{"role":"user","content":"Say hello"}]}'
```

The reply is in `choices[0].message.content`. `pluxy usage events` shows the request, the account
that served it and its status.

## If the request fails

| Symptom | What to check |
| --- | --- |
| No models | `pluxy account list` for the sign-in, then `pluxy model refresh`. A quota-only account serves no requests. |
| Connection refused | That core is still running and `address` matches its address and port. |
| 401 | That `key_id` is in the ID column of `pluxy key list`. |
| Model not found | Copy the name from `pluxy model list`; `pluxy route <model>` shows which accounts can serve it. |
