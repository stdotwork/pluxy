# Add and manage accounts

An account is one subscription sign-in or one API key at a provider. Each provider is a package that
comes with pluxy and runs as its own program; install the ones you use, then add accounts to them.
Several accounts of one provider form a pool, and pluxy shares requests between them and moves on
when one runs out. [Routing](routing.md) explains how.

## Providers

| Package | What it serves |
| --- | --- |
| `pluxy/claude` | Claude models, with a Claude subscription, a setup token or an Anthropic API key. |
| `pluxy/codex` | OpenAI's Codex models, with a ChatGPT subscription or an OpenAI API key. |
| `pluxy/gemini` | Gemini models, with a Gemini API key or Vertex AI. |
| `pluxy/antigravity` | Gemini and Claude models through a Google account signed in to Antigravity. |
| `pluxy/xai` | Grok models, with an xAI API key or a Grok account. |
| `pluxy/kimi` | Moonshot AI's Kimi Code subscription. |
| `pluxy/meta` | Meta's Muse models, with a Muse Code subscription or a Meta API key. |
| `pluxy/devin` | The models a Devin account gets. |
| `pluxy/openai-compatible` | Any service with an OpenAI-style API: OpenAI, OpenRouter, DeepSeek, and local servers such as Ollama, LM Studio, vLLM and llama.cpp. |
| `pluxy/ollama-quota`, `pluxy/zai-quota` | Read the quota of an Ollama Cloud or Z.ai GLM Coding Plan account, without serving requests. |

`pluxy ext available` lists what your pluxy offers. Install one with `pluxy ext install`:

```bash
pluxy ext install pluxy/claude
```

## Add an account

```bash
pluxy account methods
pluxy account add pluxy/claude --method subscription
```

`pluxy account methods` lists each provider's sign-in methods and what each asks for. When a
provider has several, name one with `--method`:

- **Browser**: the command prints an address to open. Sign in there, and pluxy catches the page the
  browser is sent back to.
- **Device code**: the command prints a code to enter on the provider's page.
- **API key or token**: the command asks for the key, with typing hidden. To script it, pipe the key
  on standard input:

  ```bash
  printf '%s\n' "$ANTHROPIC_API_KEY" | pluxy account add pluxy/claude --method api_key
  ```

Other values go in `--input name=value`, such as a service's address:

```bash
pluxy account add pluxy/openai-compatible --input base_url=https://openrouter.ai/api/v1
```

In Setup, choose **Other service** for an OpenAI-compatible server. Enter its API base address.
For example, if your proxy accepts requests at `https://proxy.example.com/v1/chat/completions`,
enter `https://proxy.example.com/v1`. pluxy adds the rest of the path for each request.

For a local server that needs no key, leave the API key blank. `--label` gives the account a name,
and `--quota-only` adds an account only to show its quota, never to serve requests.

On a linked computer, pluxy tries to [move new accounts to your home](devices.md#accounts-you-add-on-a-device).
To keep one here, turn on **Keep on this computer** in **Add an account** before starting sign-in
or submitting an API key. On the command line, use `--only-here`.

If the sign-in is for an account pluxy already has, pluxy adds nothing and prints the command that
puts the new sign-in on the existing account (`--update-existing`).

### Claude subscriptions serve only Claude Code

On a Claude subscription, Anthropic refuses most requests that do not come from Claude Code. pluxy does
not disguise other tools as Claude Code. Such a request gets a 400 that says so, and the account goes on
serving Claude Code. For other tools, add an Anthropic API key account.

### When core is on another computer

A browser sign-in sends the browser back to `127.0.0.1` on core's computer, which a browser
elsewhere cannot reach. The page it ends on will not load: copy its address from the address bar
and paste it into the waiting command.

To finish a sign-in later, or from a script, start it with `--no-wait`. The command prints the
address or code and a sign-in ID, then exits. Finish or cancel it with `pluxy account finish`:

```bash
pluxy account add pluxy/codex --method browser --no-wait
pluxy account finish login-1 --input redirect_url='<the address your browser ends on>'
pluxy account finish login-1 --cancel
```

A browser sign-in listens on port 1455 or 1457 for Codex, 54545 for Claude and 51121 for Antigravity.
For Claude and Antigravity it takes another free port when that one is in use, or the one
`--input callback_port=<port>` names.

### Sign in through a proxy

`--login-proxy` sends one sign-in through a proxy (`http`, `https`, `socks5` or `socks5h`, or
`direct` for none) instead of the global `proxy_url`. Add `--keep-proxy` to keep using it for that
account's requests.

```bash
pluxy account add pluxy/claude --login-proxy socks5://127.0.0.1:1080 --keep-proxy
```

The proxy's address, and any password in it, is visible to other programs on the computer and may
end up in your shell history.

## Import an account from a file

In **Add an account**, choose **Import from CLIProxyAPI** to select one or more files.
On a linked computer, turn on **Keep on this computer** before choosing files to keep
every account in that batch here. With the switch off, pluxy tries to move them to your home.

```bash
pluxy account import service-account.json
pluxy account import ~/.codex/auth.json
```

`pluxy account import` takes a Google service account key (a Vertex AI account; `--location` sets
the region), a Codex `auth.json`, or a CLIProxyAPI credential file. An imported `auth.json` is a
copy, and Codex and pluxy will each sign the other out when they renew it. To move Codex's sign-in
into pluxy instead, run `pluxy setup use-sign-in codex`.

To bring a whole CLIProxyAPI setup across, see
[Switching from CLIProxyAPI](switching-from-cliproxyapi.md).

## Check your accounts

Run `pluxy` on a terminal for a live view: each account with what is left and when it resets, the
requests running now, and what needs you with the command that fixes it. The arrow keys choose an
account, Enter opens it, Space turns it on or off, `r` reads the limits again and `f` runs the fix; `?`
lists every key. `pluxy status` prints the same once. `pluxy status --details` prints core's own state:
its version, config and extensions.

### Everyday changes

```bash
pluxy use work               # this account goes before its provider's others
pluxy use                    # the order accounts are used in
pluxy off work --until reset # no request uses it until its limit resets
pluxy on work
pluxy refresh                # ask every provider what is left now
```

`pluxy use` raises the account's [priority](routing.md) and prints the command that undoes it.

### Every detail

```bash
pluxy account list
pluxy account show <id>
```

`HEALTH` says whether an account can serve. When it cannot, `WHY` says what the provider said, `UNTIL`
when pluxy tries it again, and `FIX` the command that brings it back, such as
`pluxy account login <id>` for an expired sign-in. An account that is `ok` can have a `WHY` and an
`UNTIL` too, when only [one model waits or other accounts go first](routing.md#when-an-account-fails).
`pluxy glance` sums up what needs you.

```bash
pluxy account quota <id>
pluxy account quota-history <id> --since 7d
pluxy account test <id>
```

`pluxy account quota` reads the account's usage windows from the provider now. pluxy shows quota as the
share left ("63% left") everywhere. `quota-history` shows the readings of the last 30 days.

In **Accounts**, choose **Check quota** to read one account’s limits without sending a test
request. The time under the button tells you when pluxy got the reading. **Refresh** at the top
updates the whole page, including accounts hidden by a search, and can reuse recent readings.
Choose **Sort › Oldest quota first** to find failed checks and older readings.

**Accounts** flags limits that may run out early. Open an account to see the estimate beside
each limit and compare it with the chart. pluxy needs at least four readings over half an hour
in the same window, with a steady rise of at least three percentage points. It leaves the estimate
out when the latest reading is over 30 minutes old or the result is too close to call.
`pluxy account test` sends one small request; for a Claude subscription it only reads usage limits,
unless you add `--model`. A model that answers can be used again at once, if the account was resting
for it.

## Find accounts by tag

In **Accounts**, choose **Select**, tick accounts from any providers and choose **Tags…**.
Enter a name like **Work** and choose **Add tag**. For one account, use **⋯ › Tags…**.
An account can have several tags. To take one off, choose it in **Tags…** and use **Remove tag**.

Choose **Work** under **All tags** to see just those accounts. You can narrow the list further
by name or state. **Select › Select shown** picks the visible matches. Changing the tag filter
clears the selection.

```bash
pluxy account set main add_tag=Work
pluxy account set studio add_tag=Work
pluxy account list --tag Work
pluxy account set studio remove_tag=Work
```

Tags stay on the computer running this pluxy. They have no effect on routing, sharing or who
may use an account. **Hide names** hides tag names and turns off tag editing.

## Change an account

```bash
pluxy account set <id> label=work priority=10
pluxy account disable <id>
pluxy account enable <id>
pluxy account remove <id>
```

In the panel, choose an account to see its limits, recent requests, tools and models beside
the list. Choose **All settings** for the full account page.

On your home, use these two lists to answer different questions.

- **Linked computers** shows which computers are set to receive the account. A computer can
  still have it turned off. Check its last report or select its name to
  [change what it gets](devices.md#choose-what-a-device-gets).
- **Requests by computer** appears when your home has requests from other computers for this
  account. It ranks computers by the number of requests reported today and over the previous
  six days. Select a row to [see usage](usage.md#check-usage-by-computer) for just that account
  and computer. A computer can appear here even after it stops receiving the account.

On a linked computer, select the home named on the account to check the connection.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/screens/accounts-dark.webp">
  <img alt="The Accounts page groups accounts by provider and shows each plan, remaining quota and reset time. One account needs a new sign-in and another has reached its limit." src="../assets/screens/accounts-light.webp" width="100%">
</picture>

Choose **Turn off** on the row or open **⋯** for more actions, including **Test it**, **Use first**,
**Rename** and **Remove**. You can undo turning off, putting first and renaming an account.

The “no other account from home” warning tells you how many linked computers would lose their
last shared account if you turned off or removed the selected accounts. They can still use any
local accounts. [A computer that can’t reach home](devices.md#while-your-home-is-offline) may keep
using a saved sign-in until it reconnects, the sign-in expires or the provider refuses it.

If a pause has changed since you saw it, newer cores can refuse **Turn on** or skip that account
during **Undo** in the **Accounts** list. Check the current pause and choose **Turn on** only if
you still want to end it. Older cores may let you end a newer pause by mistake.

**Test all** tests every available account and shows each result on its row. When a search or
filter hides accounts, **Test shown** tests only the ones you see. Providers may charge for test
requests. The order accounts are used in, and what
pluxy tries when they run out, are under Accounts › Order & fallbacks.

`pluxy account set` changes the account's name, priority, weight, models, proxy, headers, timeouts
and provider settings; [config.md](../reference/config.md#accounts) describes each key.
`pluxy account set <id> api_key=-` reads a new API key from standard input. An account you turn off
stays off until you turn it on, or until the time you choose: tomorrow, or when its limit resets.
pluxy turns it on again by itself, also after a restart, and says so:

```bash
pluxy account disable <id> --until tomorrow
pluxy account disable <id> --until reset
pluxy account disable <id> --until 3h
```

When routing has taken an account out after failures and you have fixed the cause,
`pluxy account clear <id>` lets it serve again at once.

## Who may use an account

Every tool that pluxy connects has its own key, so an account can be kept for some tools, or kept out of
some:

```bash
pluxy account set <id> only_for=codex                      # nothing but Codex uses it
pluxy account set <id> only_for=null not_for=claude-code   # everything but Claude Code
pluxy account set <id> only_for=null not_for=null          # every tool again
```

Both take several names (`codex,opencode`), and the ID of any client key (`pluxy key list`). In the
panel, use **Who may use it** in the account's settings, or **Only for…** beside an account on
Accounts › Order & fallbacks after you pick a tool.

pluxy never uses an account for a tool or key it is not kept for:

- When only such accounts have room, the request fails with a usage limit, and the message says that
  accounts kept for others were not used.
- It does not cross to another kind of account because of it. Keeping a subscription for Codex does not
  move Claude Code to an API key that costs money. A fallback chain can.
- A conversation that is on the account moves to another one with its next message.
- Naming the account in a request or pinning a session to it does not open it.
- A tool whose key you remove, or a request sent without a key, cannot use an account with `only_for`.
- A key has another ID on another computer. When `not_for` names a key that this pluxy does not have, because
  you removed it or moved your config here, the account is still used. The panel's Overview, the account's
  settings, `pluxy account show` and `pluxy glance` say that it is kept from a key that no longer exists
  here. Press **Choose again** to pick who it is kept from.

`pluxy route <model> --for codex` shows what pluxy would use now for Codex.

### A key for someone else

Give a friend a key of their own, with an end and only the accounts you choose:

```bash
pluxy key add --label sam --ends 1d --accounts work,play
```

`--ends` takes a length (`12h`, `1d`, `1w`), a day (its end) or a time. In the panel, open
**Tools › Manage keys** and choose **New key**. Set **Stops working**, select **Only chosen**,
tick the accounts your friend can use and choose **Make key**.

For a short visit, [Devices › Guest access](devices.md#give-a-guest-temporary-access)
requires both an end and a choice of accounts. The key sees only its own accounts and their models.
An account you add later is not among them. When the key ends, pluxy refuses new requests.
Running requests can finish. **Tools** and `pluxy key list` show when the key ended if pluxy
recorded the time. You can give it more time with `pluxy key set <id> ends=1d`.

A key's accounts and an account's rule both count: `accounts` does not open an account that is kept for
something else. Both also apply on [linked computers](devices.md#accounts-and-keys-with-a-limit).

## Paid usage

Some plans let the provider bill you once the plan's limits are used up: Claude's Extra Usage, Codex
credits and spend limits, xAI's pay-as-you-go and prepaid balance. pluxy never turns these on, and by
default it stops sending an account requests once its plan limits are used up, until they reset.
`pluxy account list` shows such an account as `exhausted`. To let pluxy spend it:

```bash
pluxy account set <id> spend_paid_usage=true
```

Some accounts hold banked resets that reset their limits early. `pluxy account quota <id>` lists
them under `resets:`, and `pluxy account use-reset <id> <reset>` spends one. It cannot be undone.

## Accounts in the config file

Accounts added with `pluxy account add` are kept in the `credentials` folder beside the config. An
API-key account can also be written into the config file itself, under its provider in
`extensions`; see [config.md](../reference/config.md#accounts).
