# Settings in the panel and the app

Open Settings from the sidebar, or press `G` then `S`. Most changes save at once.

| Section | What is there |
| --- | --- |
| General | Starting with the computer, hiding names, suggested extensions, signing out, running setup again |
| Alerts | [Desktop notifications, phone alerts and rules](#alerts) |
| Appearance | Light and dark, themes, density and layout |
| Updates | New versions of pluxy and its extensions, and model prices |
| About | The version, the address and whether the config file was read |
| Where pluxy runs | The desktop app only: this computer or another one |
| Access | [Other computers](remote-access.md), Tailscale and the management key |
| History & logs | What pluxy records, and for how long |
| What you changed | Every setting that is not at its usual value |
| Network | The address and port, HTTPS, the outbound proxy and reverse proxies |
| Config file | The file itself, a check for mistakes, and its earlier versions |

Settings that belong to one place are there instead: the account order under **Accounts**,
client keys and model names under **Tools**.

## Alerts

Open **Settings** and choose **Alerts**. Turn on the rules you want. All start off.
pluxy checks every 15 seconds and sends one message when a condition starts. Existing problems
stay quiet when you start pluxy or save a rule.

- For a phone, subscribe to a private ntfy topic and paste its full HTTPS address into **Phone or
  webhook**. Or use a webhook that takes a plain text POST. Choose **Send test**, check your phone,
  then **Save address**. The core sends messages without account or computer names even when
  you close the panel. **Disconnect** removes the address.
- For a desktop browser, turn on **Desktop notifications** and allow notifications for this site.
  Keep the panel open in a tab. The [Linux app](desktop-app.md#notifications) has its own tray alerts.
- Local [MCP tools](coding-tools.md#give-an-agent-pluxys-tools) can show warnings as they arrive.
  Ask for `status` to check active alerts.
  Run `pluxy notifications` to see recent messages.

Set a percentage left for **Quota running low**. pluxy warns again at zero. **Quota available
again** waits for a reading that shows room. You can also watch for a sign-in ending, a provider
failing or a particular linked computer going offline for five minutes.

**Unusual spending** counts estimated API costs in the last hour. **Busy coding tool** counts
requests per client key in the last five minutes. Both use the [recent requests](usage.md)
pluxy still has. Missing prices and discarded requests can make those totals too low.

Run `pluxy alerts` to check each rule and the last delivery failure, or `pluxy alerts test` to
test the saved address. For scripts, `pluxy alerts --json` includes the revision needed to
[replace the rules](../reference/management-api.md#alerts).

For daily or monthly [spend limits](usage.md#spend-limits), open **Usage**. Those alerts go to the same destinations.

## Find a setting

The search box at the top finds a setting by what you want, not only by its name: `dark`, `port`,
`password` and `start with computer` all work. The command palette finds them too.

## See and undo what you changed

A setting that is not at its usual value says so under its name, with **Reset** beside it. A closed
**Advanced** says how many of its settings were changed. **What you changed** lists them all, each
with **Reset**, then **Undo** until you leave the page. How the page looks and **Hide names** are not
in the list: they belong to the browser or app you are using.
