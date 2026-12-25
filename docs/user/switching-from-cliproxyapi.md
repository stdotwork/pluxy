# Switching from CLIProxyAPI

pluxy can take over a [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) setup on the same
computer: its accounts, client keys and settings, and its address, so the coding tools you pointed at
CLIProxyAPI reach pluxy with no change. You can switch back.

You have three choices:

| Choice | What happens | Use it when |
| --- | --- | --- |
| **Switch** | pluxy imports the setup, stops CLIProxyAPI and answers at its address | You want pluxy to replace CLIProxyAPI |
| **Copy** | pluxy imports the setup; CLIProxyAPI keeps running | You want to try pluxy beside CLIProxyAPI, on another address |
| **Run on its config.yaml** | pluxy reads CLIProxyAPI's `config.yaml` directly | You want one config file both programs understand |

Do not run both programs on the same sign-ins for long. Many providers issue single-use refresh
tokens, so when both renew the same sign-in, one signs the other out. Switching avoids this: pluxy
imports the sign-ins only after CLIProxyAPI has stopped.

## Switch

pluxy finds CLIProxyAPI setups that belong to your user: one a running CLIProxyAPI uses, one a
systemd user service or a macOS launch agent starts, EasyCLIProxyAPI's folder, and `~/cliproxyapi`,
`~/CLIProxyAPI` and `~/.cli-proxy-api`. The config must be inside your home folder.

Switch from any of these:

- **First-run setup** in the panel or the desktop app shows a CLIProxyAPI step when it finds a setup.
  Choose **Switch to pluxy**, read what will happen, then press **Switch now**.
- **`pluxy setup`** asks `Switch to pluxy now?` at its Switch step. With `--yes`, add `--cpa switch`.
- **`pluxy switch cpa`** switches the setup pluxy found, or the one you name:

  ```bash
  pluxy switch cpa --dry-run                  # show the plan, change nothing
  pluxy switch cpa ~/cliproxyapi/config.yaml  # show the plan, ask, then switch
  ```

The switch runs these steps, and shows them with a status each:

1. Checks the setup, as a dry-run import does.
2. Installs the provider extensions the imported accounts need. An extension no registry offers is
   skipped, and its accounts stay unused.
3. Stops CLIProxyAPI. A user service is stopped and kept from starting at login. Any other process
   gets `SIGTERM`, then `SIGKILL` after 10 seconds.
4. Imports the setup.
5. Answers at CLIProxyAPI's address, at once and after restarts (pluxy writes it to `listen`). The
   address pluxy used before keeps working until pluxy restarts.
6. Turns back on any accounts an earlier switch back turned off.

If a step fails, pluxy undoes the switch: it starts CLIProxyAPI again, stops answering at its
address, and turns off the imported accounts that share a sign-in with it. The rest of the import
stays.

After the switch, follow the advice it prints. Usually:

- Make pluxy start at boot: turn on **Keep pluxy running when the app is closed** in the desktop
  app, or run `pluxy service install`.
- If EasyCLIProxyAPI or another program starts CLIProxyAPI at login, turn that off so it does not
  take the address back.

### When the switch is refused

| Situation | What to do |
| --- | --- |
| CLIProxyAPI runs as a system service | Stop it with the command the message gives, then switch |
| CLIProxyAPI runs on macOS or Windows | pluxy stops and starts CLIProxyAPI on Linux only. Stop it yourself (on macOS, the `launchctl bootout` command the message gives), then switch |
| Several programs run the same config | Stop the extra ones |
| Another program answers at CLIProxyAPI's address | Stop it, or copy instead |
| One side serves HTTPS and the other plain HTTP | Make both use the same scheme |
| pluxy has already taken over a setup | Switch back first |
| The config is outside your home folder | Copy instead, with `pluxy import cpa` |

If pluxy already answers on the same port at another address, it stays where it is and tells you
how to move it.

## Switch back

```bash
pluxy switch back --dry-run
pluxy switch back
```

Or press **Switch back** where the panel shows that pluxy has taken over. pluxy then:

1. moves back to its old address (or a free port on the same host), giving CLIProxyAPI its address;
2. turns off its accounts that share a sign-in with CLIProxyAPI, so the two never renew the same
   one. They stay in pluxy, only turned off;
3. writes the sign-ins it renewed since the switch into CLIProxyAPI's auth files, so CLIProxyAPI
   does not start with used-up tokens. It keeps a copy of each old file in `state/cpa-switch-backup/`
   and leaves alone any file that changed since the switch;
4. starts CLIProxyAPI the way it ran before and waits up to 15 seconds for it to answer.

Every other account, key and setting stays in pluxy. A panel open on CLIProxyAPI's address loses its
connection; reopen it at pluxy's address.

## Copy without switching

Copy a setup into pluxy and leave CLIProxyAPI running:

```bash
pluxy import cpa ~/cliproxyapi/config.yaml --dry-run   # report only
pluxy import cpa ~/cliproxyapi/config.yaml
```

`--auth-dir` names the auth folder when it is not the config's `oauth.auth-dir`. In the setup pages,
choose **Only copy its accounts**; with `pluxy setup --yes`, add `--cpa copy`.

To bring over only some sign-in files, use **Import from CLIProxyAPI** on the Add an account page,
or `pluxy account import <file>`. These read files you pick, one account file at a time.

An import does not install providers: its report lists the ones the accounts need (`needs`).
Install them with `pluxy ext install <id>`, then import again.

## What comes across

| From CLIProxyAPI | In pluxy |
| --- | --- |
| Settings | pluxy's config file, in one change |
| Client keys (`access.api-keys`) | Client keys |
| API key entries of the provider sections | Accounts of the matching provider extension |
| Sign-in files of the auth folder, including subfolders | Accounts named after each file |
| Model aliases and exclusions | Each extension's `model_alias` and `excluded_models` |
| `management.allow-remote: true` | `management_allow_remote` |
| `server.tls` with `enable: true` | pluxy's `tls`, only when the certificate and key load; used after a restart |

What stays as pluxy has it:

- **The management key.** pluxy keeps its own.
- **The listen address**, on an import. Only a switch takes CLIProxyAPI's address.
- **Accounts and fallback chains pluxy already has** under the same ID or name.
- **A sign-in pluxy already holds** in another account; that file is not brought.
- **`routing.strategy: round-robin`**, CLIProxyAPI's default, is left out, so pluxy uses its own
  default, `soonest-reset`.

The report puts every config key and every auth file in exactly one list: brought, changed (with why
and how to keep CLIProxyAPI's value), or not brought (with why). Nothing is dropped silently.

[config.md](../reference/config.md#configyaml-with-cliproxyapi-key-names) says which `config.yaml` keys
work differently, and where the list of unsupported ones is.

## Run pluxy on CLIProxyAPI's config.yaml

pluxy reads a `config.yaml` with CLIProxyAPI's key names:

```bash
pluxy serve --config ~/cliproxyapi/config.yaml
```

Install the provider extensions its sections use first. A few things work differently on a
`config.yaml`:

- pluxy writes changes back with CLIProxyAPI's key names, keeping comments and key order. Settings
  that have no `config.yaml` key are refused.
- Fallback chains cannot be stored.
- Accounts set in the file change only in the file.

To move to pluxy's own format later, start pluxy on its own config and run `pluxy import cpa` on the
`config.yaml`. An import into a pluxy that runs on a `config.yaml` is refused, except as a dry run.

## Files

| File | Holds |
| --- | --- |
| `state/cpa-switch.json` | The switch, while pluxy has CLIProxyAPI's place |
| `state/cpa-switch-back.json` | Accounts a switch back turned off |
| `state/cpa-switch-backup/` | CLIProxyAPI's auth files as they were before a switch back wrote them |
| `state/setup.json` | When each setup was last imported, and how many rows each list had |

The management API calls behind these commands are in
[management-api.md](../reference/management-api.md#cliproxyapi-import-and-switch).
