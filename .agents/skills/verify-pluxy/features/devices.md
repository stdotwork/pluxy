# Devices

One pluxy is your home and keeps the sign-ins. Pluxy on other computers links to it and serves requests
with your home's accounts. Guide: [devices](../../../../docs/user/devices.md).

## On one machine

`pv up-linked 2` starts a home and two linked devices on loopback, with the real `pluxy/codex`
extension against a fake Codex. `PV_CORE=device-1` aims a command at a device.

| Do | Expect |
| --- | --- |
| `pv cli devices -- device list` | Both devices `online`, and which accounts are lent |
| `PV_CORE=device-1 pv cli link -- link status` | `linked to your home` and `connection: online` |
| `PV_CORE=device-1 pv cli accounts -- account list` | Your home's account, source `from home` |
| `PV_CORE=device-1 pv run chat -- sh -c 'curl ...'` for `gpt-6-luna` on `/v1/responses` | 200, answered by the lent account; your home's `usage events` names the device |
| `pv panel journeys/devices.journey.ts` | The Devices map, a device's details, a provider's details, and the device's usage |

For updates, use the [Devices browser test](../../../../ui/e2e/devices.spec.ts) matching
`a phone reviews only the updates`. It simulates older computers and intercepts update requests.
Check that **Cancel** sends nothing and that each update or retry goes only to computers in the review.

To compare one failed request against a working sign-in, start a fresh `pv up-linked`, then run

```bash
PV_CORE=device-1 pv run missing -- sh -c 'curl -sS -o /dev/null -w "%{http_code}\n" "$PV_BASE/v1/responses" -H "Authorization: Bearer $PV_CLIENT_KEY" -H "Content-Type: application/json" -d "{\"model\":\"missing-invalid-test\",\"input\":\"hello\"}"'
pv panel journeys/device-health.journey.ts
```

On the home, run `pv term why --size 60x30 -- why`. Check that it names the linked computer.
Use its trace ID in `PV_CORE=device-1 pv cli trace -- history --trace <id>` to find the same failure.

With a fresh `pv up-linked 2`, run `pv cli group -- device group work device-2 chatgpt --tool-keys none`.
Use `pv term details --size 80x24 --keys 'd Down Enter' --` to check the group and saved access.
Run `pv term cancel --keys Enter -- device accounts device-2 none` and check that
`pv cli unchanged -- device show device-2` still shows the group. Repeat with `--keys 'y Enter'`.
Check that the computer left the group, lost the account and still gets no tool keys from home.

With `pv up`, run `pv panel journeys/guest.journey.ts` to try guest access and end it early.

With a fresh `pv up-linked 3`, run `pv panel journeys/device-groups.journey.ts` to change accounts and tool keys for two computers at once. Check which keys remain with `PV_CORE=device-1 pv cli keys -- key list`.

To approve into an existing group on a fresh `pv up-linked 2`, run
`pv cli group -- device group work device-1 chatgpt --tool-keys none`, then
`PV_CORE=device-2 pv cli leave -- unlink` and
`PV_CORE=device-2 pv cli ask -- link <home loopback address> --no-wait` (exit 7).
On **Overview** or **Devices**, choose **work** under **Computer group** and check both choices
before approving. Or use `pv term approve --keys 'y Enter' -- device approve <match> --group work`.
Check **device-2** with `account list` and `key list`. It should have **chatgpt** and no home tool keys.

To test a lost connection, use the lab's control address, which `pv up-linked` prints:
`curl -X POST <control>/home/stop`, then `/home/start`. Between the two, the device's `link status`
says `offline` and what to check. In **Devices** on the linked computer, choose **Reconnect now**
while the home is down. Check that it still shows offline and that a second click is unavailable
for a few seconds. Start the home, then choose **Reconnect now** again if it is still offline.
Check that the warning clears, `link status` shows the same home online and its requests count once.

To prove a move or a lost home, use **Make this pluxy your home** on a device and **Move your home** on the
home, then paste the join code on the rest. On one computer, make the code with
`{"address": "http://127.0.0.1:<port>"}` on `POST /devices/codes`: sign-ins do not travel over plain
`http` to any other address.

To link by hand, run `pluxy device add` on your home, then `pluxy link` on an unlinked core, and
approve or decline its match phrase with `pluxy device approve` or `device decline`. Check the exit
codes against the [CLI reference](../../../../docs/reference/cli.md), including a wrong phrase and a
home that takes no link requests.

## On a tailnet

Finding a home, sharing it and the state of the network need Tailscale. Run them only in the
repository's lab, a private network in Docker containers that never joins the machine's own tailnet:

```bash
go run ./tests/e2e/tailnetlab -devices 2          # the scripted scenario
go run ./tests/e2e/tailnetlab -devices 2 -keep    # leaves the lab up until standard input closes
```

It needs Docker and `/dev/net/tun`, and says why when it skips. In the kept lab, use `docker exec` to
drive `pluxy network status`, `network share tailscale`, `pluxy link` without an address, and Tailscale
stopped on a device. The lab has no HTTPS certificates, so sharing over HTTPS needs a real tailnet:
report it as not driven.

`pv` gives its cores no `tailscale` program, so they never see the machine's own. `PV_TAILSCALE` names
one to use instead.
