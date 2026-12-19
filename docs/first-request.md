# Send a first request with curl

You can try pluxy without changing a coding tool's settings. This example sends one chat
request through a local core to an OpenAI-compatible service. The service may charge for it.

Use a Linux or macOS terminal on the computer running core.

- **Source build.** Follow the [quick start](../README.md#build-and-start-core) through
  `./pluxy serve`. Leave it running and open a second terminal in `~/pluxy`.
- **[Release install](install.md).** If core isn't running yet, start it with `pluxy serve`.
  In another terminal, use `pluxy` in place of `./pluxy` in the commands below.

## Add an account

If you already added an account in Setup, skip to [Choose a model](#choose-a-model).
Otherwise, replace `https://api.example.com/v1` with your service's API base URL, including
the API path. Use the address you would put in a client, without `/chat/completions`.

```bash
./pluxy ext install pluxy/openai-compatible
./pluxy account add pluxy/openai-compatible --input base_url=https://api.example.com/v1
```

Enter the **provider API key** when prompted. Leave it blank for a local server that takes
no key. For a service that speaks OpenAI Chat Completions, press Enter to accept the
defaults for the API format and quota check.

For a different provider, `./pluxy ext available` lists the packages you can install.
After installation, `./pluxy account methods` lists the sign-in methods and inputs.

## Choose a model

```bash
./pluxy status
./pluxy model list
./pluxy key list
```

Find the address after `answers at`, a chat model your account serves and the **ID** of a
client key. The key list masks the key itself. The management key signs you in to the
panel. Only a client key belongs on this request.

## Send the request

Use the address from `status` if it differs from the example. For a listen address of
`0.0.0.0`, use `127.0.0.1` with the same port on this computer. Replace `<key-id>` and
`<model-id>` with the IDs you chose. Keep the quotes. The pipe passes the authorization
header to curl without putting the client key in your shell history.

```bash
address=127.0.0.1:7589
key_id='<key-id>'
printf 'Authorization: Bearer %s\n' "$(./pluxy key show "$key_id")" |
  curl -sS -H @- -H 'Content-Type: application/json' \
    "http://$address/v1/chat/completions" \
    -d '{"model":"<model-id>","messages":[{"role":"user","content":"Say hello"}]}'
```

Look for the reply in `choices[0].message.content`. Run `./pluxy usage events` to see the
request, the account that served it and the response status.

## If the request fails

- **No models.** Run `./pluxy account list` to check the sign-in, then `./pluxy model refresh`.
  An account added for quota only cannot serve requests.
- **Connection refused.** Check that core is still running and that `address` matches its
  listening address, including the port.
- **401.** Check `key_id` against the ID column of `./pluxy key list` on this core.
- **Model not found.** Copy the model name from `./pluxy model list`. Run
  `./pluxy route <model>` with that name to see which accounts can serve it.
