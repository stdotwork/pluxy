# Run pluxy in the background

`pluxy serve` runs core in the foreground until you stop it. To keep pluxy running, install it as a
background service for your own user. This needs no administrator rights. `pluxy setup` and
`install.sh` offer to do it for you, and `pluxy start` does it when pluxy is not running (or runs it
until the computer restarts, where no service can run).

Without a terminal, turn on **Start with the computer** in the panel (**Settings › General**, and at the
end of the setup). The pluxy you are using keeps running, and the service takes over the next time the
computer starts.

```bash
pluxy service install
pluxy service status
```

| System | Runs as | Starts | Logs |
| --- | --- | --- | --- |
| Linux | systemd user unit `pluxy.service` in `~/.config/systemd/user/` | At boot, and keeps running after you sign out | `journalctl --user -u pluxy.service` |
| macOS | Launch agent `~/Library/LaunchAgents/dev.pluxy.core.plist` | When you sign in; stops when you sign out | `logs/service.log` beside the config |
| Windows | Task Scheduler sign-in task `pluxy-<your user's SID>` | When you sign in; stops when you sign out | `logs/service.log` beside the config |

On every system, the service starts core again 2 seconds after it stops. On macOS and Windows,
starting before anyone signs in would need an administrator, so pluxy does not offer it.

On Linux, pluxy turns on lingering for your user (`loginctl enable-linger`) so the service starts at
boot. If the system refuses, the service starts when you sign in instead, and the command prints the
`sudo` command that turns lingering on.

The service records the `PATH` you installed it from, less temporary folders such as `/tmp`, so it
finds the same coding tools. If a tool keeps its settings somewhere an environment variable points to,
tell core with [`tools.env`](coding-tools.md#when-core-runs-as-a-service).

## Start, stop and restart

```bash
pluxy service stop
pluxy service start
pluxy service restart
```

A stopped service starts again at the next boot or sign-in. `pluxy stop` stops pluxy whether it runs
as a service or not, and `pluxy restart` restarts core in place without the service manager.

Use `pluxy restart` while coding tools are working: running requests finish first, for up to 2½ minutes,
and new ones wait instead of failing. `pluxy service restart` refuses new requests at once and ends the
running ones after 10 seconds.

On Windows, a sign-in task that is turned off can be stopped but not started or restarted;
`pluxy service install` turns it on again.

`pluxy status` says whether pluxy starts with the computer, and the command that turns that on. It says
nothing when it cannot tell, such as under a service manager of your own.

For scripts, `pluxy service status` exits 0 when core answers, 3 when it does not and 5 when no service
is installed. `--brief` prints one line without paths, addresses or logs, which is safe to share.

## When pluxy does not start

```bash
pluxy doctor
```

This looks for what is wrong, whether pluxy runs or not, says what it means and offers each fix. `--yes`
runs the fixes that need no answer from you.

`pluxy repair` is the fix for two of them. When pluxy cannot read its config file, it puts back the last one that worked and keeps the damaged
one beside it. When another program took pluxy's port, it moves pluxy to the next free port. Then start
pluxy again. The desktop app offers the same repair as a button, and points your connected tools at the
new port.

## Things that stop an install

`pluxy service install` refuses, and changes nothing, when:

- the config's port is `0`: a service needs a fixed port;
- another program holds the port, such as `pluxy serve` in a terminal or the desktop app's own
  core. Quit it first, or for the app turn off "Keep pluxy running when the app is closed";
- the program is in Go's build cache, as with `go run`: build it to a fixed path first;
- a service for another config is installed: one service runs one pluxy, so remove that one first.

Run it again after updating or moving the program, and it rewrites the service to match.

## Remove the service

```bash
pluxy service remove
```

This stops the service and removes it. The config, accounts, usage and logs stay;
[`pluxy uninstall`](install.md#uninstall-pluxy) removes those too.

## Without a service manager

Where pluxy cannot install a service, such as in a container, `pluxy setup` starts core as a background
process that logs to `logs/background.log` beside the config, cut to its last 1 MB when it passes 8 MB.
It runs until the computer restarts or `pluxy stop`. For containers, see
[Run pluxy in a container](containers.md).
