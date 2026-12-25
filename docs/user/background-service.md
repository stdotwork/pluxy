# Run pluxy in the background

`pluxy serve` runs core in the foreground until you stop it. To keep pluxy running, install it as a
background service for your own user. This needs no administrator rights. `pluxy setup` and
`install.sh` offer to do it for you.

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

The service records the `PATH` you installed it from, so it finds the same coding tools. If a tool
keeps its settings somewhere an environment variable points to, tell core with
[`tools.env`](coding-tools.md#when-core-runs-as-a-service).

## Start, stop and restart

```bash
pluxy service stop
pluxy service start
pluxy service restart
```

A stopped service starts again at the next boot or sign-in. `pluxy stop` stops pluxy whether it runs
as a service or not, and `pluxy restart` restarts core in place without the service manager.

For scripts, `pluxy service status` exits 0 when core answers, 3 when it does not and 5 when no service
is installed.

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

Where pluxy cannot install a service, such as in a container, `pluxy setup` starts core as a
background process that logs to `logs/background.log` beside the config. It runs until the computer
restarts or `pluxy stop`. For containers, see [Run pluxy in a container](containers.md).
