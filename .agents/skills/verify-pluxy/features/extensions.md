# Extensions

A user finds, installs, updates and removes packages from the CLI or the panel. An author builds one
against a running core. Guides: [extensions](../../../../docs/user/extensions.md),
[developing one](../../../../docs/develop/extensions.md).

## In the panel

| Core | Journey |
| --- | --- |
| `pv up` | `extensions-live`: the list and the sidebar follow changes made in the CLI and the API, without a reload |
| `pv up -store -pieces` | `extensions-store`: search, try, keep, consent, settings, update, roll back, remove, and adding from a folder, a git link and a file |
| `pv up -store -pieces` | `extensions-look`: a screenshot of each page, changing nothing |
| `pv up -pieces` | `pieces`: cards on Overview and on an extension's page, live updates, removing and installing |
| `pv up` | `pieces-slots`: what each place for pieces shows |
| `pv build --bundled --unstamped`, `pv up-bare` with an account | `pieces-consent`: installing an unverified suggestion asks first |
| `pv up -commands` | `commands`: finding, running and stopping a command from the palette |

`extensions-live` changes `test/beta`, so give each run a fresh core.

## Install and follow a change

Make a theme package in `$PV_RUN/work/themes`:

- `pluxy-extension.json`: `{"manifest_version":2,"id":"acme/themes","version":"1.0.0","title":"Acme themes","summary":"A dark theme","contributes":{"themes":["themes/*.json"]}}`
- `themes/dusk.json`: `{"theme_version":0,"id":"acme/dusk","name":"Dusk","appearance":"dark","tokens":{}}`

`pv run` records output when the command ends, so a command that keeps running writes to a file and
saves its PID:

```bash
pv run events -- sh -c 'echo $$ >"$PV_RUN/events.pid"; exec pluxy events >"$PV_RUN/evidence/events.out"' &
```

1. `pv cli install -- ext install "$PV_RUN/work/themes"` exits 6 and prints what the package adds and
   its digest, because no trusted key signed it. Nothing is installed.
2. The same command with `--sha256 <digest>` installs it.
3. `ext disable`, `ext enable` and `ext remove acme/themes`: the events file gets one `package.changed`
   line for each change, such as `active → disabled`.
4. `kill -INT "$(cat "$PV_RUN/events.pid")"` ends the follower with exit 130.

The API has the same gate: `POST /v0/management/packages` returns 409 `unverified` with the facts until
the call carries `allow_unverified` ([packages](../../../../docs/reference/management-api.md)). To see
the question a person gets, give the command a terminal:

```bash
pv run ask -- sh -c 'printf "n\n" | script -qec "pluxy ext install $PV_RUN/work/themes" /dev/null'
```

## Signed registries

Make a key and a signed registry outside the checkout. Run these from the checkout's root, with the
theme package above in `<packages>/themes`:

```bash
go run ./cmd/pluxy-pack -keygen <keys>/test
go run ./cmd/pluxy-pack -dir <packages> -out <registry> -sign-key <keys>/test.key
```

Add it to the config that `core.json` names, as
`"packages": {"registries": [{"name": "test", "url": "<registry>/bundled/index.json"}]}`. Core reads
the change within seconds.

| Do | Expect |
| --- | --- |
| `ext search acme` | `Unverified`; installing names the key that signed it |
| `ext keys add test <keys>/test.pub` | `ext search` says `Verified by test`, and `ext install acme/themes` needs no digest |
| Edit `index.json` | `ext available` shows `refused: the index does not match its signature` |
| Add `"revoked":[{"id":"acme/themes","versions":["*"],"reason":"test"}]` and sign again with `pluxy-pack -sign <index.json> -sign-key <key>` | The installed package is turned off with the reason; `ext enable` exits 6; `ext remove` works |

Keep signing keys out of the evidence.

## Updates

On `pv up -store`, `acme/sunset-themes` 1.0.0 has an update:

| Do | Expect |
| --- | --- |
| `ext update --check` | 1.1.0 is offered |
| `ext pin acme/sunset-themes`, then `ext update acme/sunset-themes` | Exit 5: no update is offered |
| `ext unpin`, then `ext update` | 1.1.0 is installed |
| `ext rollback` | Back to 1.0.0; `ext list` says why. A second rollback exits 6 |

A release that keeps crashing rolls back by itself. `tests/e2e/updates_test.go` drives that and shows
how to publish such a release.

## Commands a package adds

On `pv up -commands`, `pluxy example-count [--slow] [--json] [n]` counts up to `n`.

- `pluxy ext commands` and `pluxy help` list it. `pluxy ext run pluxy/example-count example-count 3`
  runs it by package.
- With `--slow 5`, the numbers arrive a second apart. Ctrl-C ends it with exit 130, and
  `$PV_RUN/core.log` says it was cancelled.
- The command's own bad flag exits 2, and so does a command nobody declares.
- When core does not answer, `pluxy help` still exits 0 and says the commands could not be listed.

## UI pieces

Extensions add cards and charts to named places. `pluxy pieces <slot>` lists what a place has, such as
`home.card`, `extension.detail` or `account.detail`.

To see Secret guard count, send `fake-model` a message with a made-up key: `sk-` and 30 letters. The
card's number goes up without a reload. With `logs.request_log` on, `pluxy log request <trace>` shows
`[key removed]` where the key was.

## Write a package

```bash
pv cli new -- ext new "$PV_RUN/work/my-provider" --kind provider --sdk <checkout>
pv run dev -- sh -c 'echo $$ >"$PV_RUN/dev.pid"; exec pluxy ext dev "$PV_RUN/work/my-provider" 2>"$PV_RUN/evidence/dev.err"' &
```

1. When `dev.err` says it is watching, `ext list` shows the package on trial.
2. Give it an account in the config: `"extensions": {"local/my-provider": {"accounts": [{"id": "my-provider"}]}}`.
   A chat for `my-provider-model` answers `Hello from local/my-provider.`
3. Change that text in `main.go` and save. The next reply has the new text.
4. Break the syntax and save. `dev.err` has the compiler's error, and chat still answers from the last
   good build.
5. `kill -INT "$(cat "$PV_RUN/dev.pid")"` removes the trial.

`--kind` also takes `theme`, `rules`, `hook`, `router`, `command` and `card`. `ext try <folder>` runs a package until core
stops, and `ext keep <id>` keeps it.

With `--kind card`, run `go test` in the new folder and start `ext dev` there. Compare
the failed request count on Home with `pv cli counts -- pieces home.card`. Change the
time window and label in the handler. After “reloaded” both should reflect the edit.
Stop the trial and check that the card disappears.

## Notes

- `idle` means the program can start on demand. A card-only program defaults to stopping after two minutes without a call.
- `pv cli` has no terminal, so `--unverified` alone never installs anything; pass the digest.
