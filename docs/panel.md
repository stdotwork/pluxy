# The web panel

Core serves the web panel at `/panel/` while the management API is on. Sign in with pluxy's
**Management key**: `pluxy key management --show-key`, run on the computer pluxy runs on, prints it.
With **Remember on this device** ticked, the browser keeps the key after it restarts; without it,
the key is gone when the tab closes.

To open the panel from another computer, set `listen` to an address that computer can reach and
`management_allow_remote` to `true` ([config.md](config.md#top-level)), then restart pluxy. Over
plain HTTP the management key crosses the network unencrypted: turn on [`tls`](config.md#tls) or put
HTTPS in front of pluxy.

The desktop app shows the same pages, and adds its own ([app.md](app.md)).

Nothing in the panel spends from an account behind a click except **Send a test request** on an
account's page and in Setup's third step; both state that the test uses the account before you press
them.

## Navigation

The frame has five destinations in its navigation (**Home**, **Accounts**, **Activity**, **Tools**,
and **Settings** at the foot), a **Search** field under the product name, a header strip for the
page title, destination tabs and main actions, and a status block at the foot of the navigation.

- **Status block:** shows whether pluxy answers (**Checking**, **Running**, or **Not answering**)
  and its host. While the tab is visible and signed in, it checks pluxy every 15 seconds. Selecting
  it opens a menu with pluxy's full address and **Copy**.
- **Names hidden:** appears at the end of the header strip whenever **Hide names** is turned on in
  **General**; pressing it turns hiding off.
- **Safe address:** adding `?safe` to the panel URL (for example,
  `http://127.0.0.1:8317/panel/?safe`) turns off custom CSS and keeps it off until you re-enable
  **Custom CSS** on **Themes**.

| Destination | Page, tab or topic | Address | `data-page` | What it holds |
| --- | --- | --- | --- | --- |
| **Home** | **Home** | `#/status` | `status` | Service verdict, accounts needing attention, provider pools, connection details, 7-day summary and latest requests |
| **Accounts** | **All accounts** (tab) | `#/accounts` | `accounts` | Every account grouped by condition, provider filter, list or card view, search and batch actions |
| **Accounts** | An account's page (under **All accounts**) | `#/accounts/<id>` | `account` | One account's limits, facts, weekly usage, settings, models and test request |
| **Accounts** | **Add an account** (under **All accounts**) | `#/add-account` | `add-account` | Provider picker, sign-in and API-key flows, and CLIProxyAPI auth-file import |
| **Accounts** | **Order & fallback** (tab) | `#/routing` | `routing` | Per-provider account priority and weight, model fallback chains and routing rules |
| **Activity** | **Requests** (tab) | `#/activity`, `#/usage` | `usage` | Recent requests kept in memory, filters, routing explanation and CSV export |
| **Activity** | **Usage** (tab) | `#/activity/usage` | `activity/usage` | Request, success-rate, token and latency totals, chart and breakdowns over 24 hours, 7 days or 30 days |
| **Tools** | **Tools** | `#/tools` | `tools` | Detected coding tools, connect and disconnect, setup snippets, address for tools and client keys |
| **Settings** | **General** (topic, **This device**) | `#/settings` | `settings` | Appearance, **Hide names** and **Sign out** |
| **Settings** | **Themes** (topic, **This device**) | `#/themes` | `themes` | Active theme, layout overrides, adding themes and custom CSS |
| **Settings** | **Config** (topic, **pluxy**) | `#/config`, `#/config/source` | `config` | Live network, remote-access, logging and management-key settings, plus the raw settings file editor |
| **Settings** | **Extensions** (topic, **pluxy**) | `#/extensions` | `extensions` | Installed provider extensions, extension settings forms and available packages |
| **Settings** | **Logs** (topic, **pluxy**) | `#/logs`, `#/logs/<trace ID>` | `logs` | Core's log file and full logs of failed requests |
| **Settings** | **System** (topic, **pluxy**) | `#/system` | `system` | Version, build info, served models and base URLs by API format |
| **Settings** | **Setup** (topic, **pluxy**) | `#/setup` | `setup` | Three-step guided setup and CLIProxyAPI setup import |
| **Settings** | Extension pages (topics, **From extensions**) | `#/ext/<publisher>/<name>/<page>` | `ext/<publisher>/<name>/<page>` | Sandboxed pages provided by running extensions |

Settings opens on **General** and groups its topics into **This device** (**General**, **Themes**),
**pluxy** (**Config**, **Extensions**, **Logs**, **System**, **Setup**) and **From extensions**.

### Command menu

**Search** in the navigation, or Ctrl+K (⌘K on a Mac, iPhone or iPad), opens the command menu,
**Search pages, accounts and settings**. The field shows the keys for this computer; in the rail
and the narrow bar it is an icon named **Search**. The same menu opens in the desktop app.

- **What it lists:**
  - **Pages:** the five destinations, and each tab and topic, with its destination as a hint.
  - **Settings:** the Settings topics, extension pages among them.
  - **Accounts:** every account by the name pages show (masked under **Hide names**), with its
    provider and condition.
  - **Actions:** **Copy address for tools** (it shows **Copied**, or why it could not copy),
    **Add an account**, **Refresh this page** (on pages that refresh), and **Switch to dark
    appearance** or **Switch to light appearance** (when the theme has both).
- **With nothing typed:** **Recent** (the last five things opened from the menu, kept on this
  device), then the destinations and the actions.
- **Matching:** every word typed must match, ignoring case and accents. A match at the start of a
  name comes before one at the start of a word, then one inside a word, then one only in the hint
  or the account's real name. The group with the best match comes first, so **Enter** opens the
  likeliest one. A group shows eight rows and then `{count} more. Keep typing to narrow it.`
- **Other states:** `Nothing matches “{typed}”.` with **Try a page, an account's name or a
  setting.**; placeholder rows while accounts load; and **Couldn't read accounts.** with **Try
  again**.
- **Keys:** **↑** and **↓** move and go round at the ends, **Enter** opens the row, **Esc** or the
  shortcut again closes the menu, and **Tab** stays in the field. Closing puts focus back where it
  was. A press outside the menu closes it too.
- **Where the shortcut does nothing:** before you sign in, in Setup's first-run window, while a
  dialog waits for an answer, and while focus is inside an extension page (its own frame).

## Home

- **Address:** `#/status` (`data-page="status"`).
- **Refresh:** reads accounts, status, 7-day usage and the latest 10 requests every 60 seconds while
  the tab is visible. The header shows `Updated {when}` and **Refresh** (which also forces fresh
  quota reads for shown accounts). If a refresh fails over existing data, a warning notice names
  when the shown data was read and offers **Try again**.
- **Empty state (no accounts):** shows **pluxy has no accounts yet.** with **Add an account**
  (`#/add-account`), **Guided setup** (`#/setup`), provider quick links (**Claude**, **ChatGPT
  (Codex)**, **Gemini**, **Another service with an API key**, and **More**), a line listing detected
  coding tools (or `Next: connect a coding tool.`), and the **Point a tool at pluxy** card.
- **Finish setting up pluxy:** after **Finish later** in Setup, a card at the top of Home lists the
  three steps, which are done, **Continue setup** (`#/setup`) and **Hide**.
- **Verdict strip and notices:** shows the current verdict headline and note — in priority order:
  safe mode, accounts needing you, provider status unread, nothing serving (with when the first
  waiting account returns), most 7-day requests failed, accounts waiting, or everything serving —
  plus a counts line (waiting, serving, not checked, turned off, and 7-day request total and success
  rate) and a proportional state bar. When core refused the latest settings-file reload, a warning
  notice gives the error and links to **Open Config** (`#/config`).
- **Needs you band:** lists every account requiring action (**Needs sign-in**, **Closed by
  provider**, **Cannot be read**, **Provider stopped**) with its inline fix (**Sign in again**,
  **See what to do**, **Open Extensions**, or **Turn on**).
- **Pools:** one card per provider that has accounts. Each card shows the provider mark and name,
  the shortest shared request window (**5-hour**, **Daily**, **Weekly**, **Monthly**, or window
  label), the average remaining percentage across serving accounts (or summed USD **Balance** when
  no window is reported, or `Not reported by {provider}` / `Nothing is serving`), a segmented bar
  with one segment per account, `{serving} of {total} serving`, and the soonest reset gain
  (`+{gain}% back in {duration}`) or return time.
- **Accounts:** lists the remaining accounts grouped by provider (ordered waiting soonest-back
  first, then serving least-left first, then unchecked, then turned off), with a link to **All
  accounts** (`#/accounts`). Each row shows the account's condition, plan pill, two shortest request
  limits (read for up to 24 accounts per view), and inline fix (**Turn on** or **Clear cooldown**).
- **Point a tool at pluxy:** links to **Tools** (`#/tools`), switches between **OpenAI** (`/v1`),
  **Claude** (origin) and **Gemini** (origin) to display the matching **Base URL** with **Copy**,
  shows the first client key's name and masked value with a **Keys** link to **Tools**, and lists
  detected coding tools as chips linking to **Tools**.
- **Last 7 days:** links to **Usage** (`#/activity/usage`). Displays request count, **went through**
  percentage, **tokens** (when reported), and a 7 local-day stacked bar chart (succeeded and failed,
  with hover/focus readout). When at least 3 requests failed and more than half asked for one model,
  a line names that model with a **See them** link to filtered **Requests**. If `usage.enabled` is
  off, shows a note with **Turn it on in Config** (`#/config/logging`); if 0 requests ran in 7 days,
  shows whether detected coding tools are connected, with a **Connect it** / **Connect a tool** link
  to **Tools**.
- **Latest requests:** links to **All requests** (`#/activity`) and lists up to 10 compact request
  rows showing time, provider mark, model, account, and result (check mark, failure chip, or backup
  try chip such as **2nd**). Selecting any row opens that request on **Requests**
  (`#/activity?trace=<id>`).
- **Spends or deletes:** nothing.
- **Settings read:** `usage.enabled` ([config.md](config.md#usage)).

## Accounts

- **Address:** `#/accounts` (`data-page="accounts"`), tab **All accounts**.
- **Empty state:** when core has no accounts, shows **No accounts yet.** and **Add an account**
  (`#/add-account`).
- **Summary and provider filter:** above the list, a counts line (total accounts and provider count,
  or one provider's account count when filtered, plus non-zero counts for accounts needing you,
  serving, waiting, not checked, and turned off) sits over a proportional state bar. When accounts
  span 2 or more providers, **Filter by provider** chips (**All** and one chip per provider with its
  count) filter the summary, state bar, and groups to one provider and show that provider's pool
  card above the groups (when provider status is checked).
- **Listing, grouping and sorting:** groups matching accounts by condition in order: **Needs you**,
  **Waiting**, **Serving**, and **Turned off**, each heading showing its count. When core's provider
  status could not be read on initial load, accounts whose condition depends on whether their
  provider runs appear under **Not checked** (sorted by name, then ID) in place of **Waiting** and
  **Serving**. **Needs you** and **Waiting** sort by soonest return time (accounts without a return
  time last), then name, then ID; **Serving** and **Turned off** sort by name, then ID.
  - Each row (or card) shows the provider mark with condition dot, account name (linking to
    `#/accounts/<id>`), condition word and reason (or provider name and `base_url` host when simply
    serving; provider name is omitted when filtered to one provider), plan pill, two shortest
    request limits (read for up to 24 serving or waiting accounts per view, cached 5 minutes), 7-day
    request count (`{count} this week`, omitted if usage could not be read), and inline fix.
  - At most one filled primary button appears on the page: the first repair action in **Needs you**,
    or **Add an account** when no repair is needed.
- **Kept current:** polls accounts, provider status, and 7-day usage every 10 seconds while visible
  (paused while **Select** is active or a batch action runs). If a refresh fails over existing data,
  or provider status or 7-day usage could not be read, a warning notice keeps the last loaded rows
  and offers **Try again**.
- **Actions:**
  - **Add an account:** opens `#/add-account`.
  - **Filter by provider** (when 2 or more providers have accounts): **All** or one provider chip.
  - **Find an account** (shown when more than 6 accounts exist, or while a search is entered):
    filters by account label, ID, public ID, provider name, extension ID, condition word, or last
    error (case-insensitive). Offers **Clear search** when nothing matches.
  - **Account view** (**List** / **Cards**): switches this page between rows and cards. Starts from
    the active theme's **Lists** layout and remembers a page-only choice in browser storage
    (`pluxy.accounts.view`) without changing **Themes**.
  - Inline row fixes: **Sign in again** (`#/accounts/<id>/sign-in`), **See what to do**
    (`#/accounts/<id>`), **Open Extensions** (`#/extensions`), **Turn on**, **Clear cooldown**.
  - **Select** (shown when 2 or more accounts exist): adds per-row checkboxes and a bottom batch bar
    (**Actions for the selected accounts**) showing `{count} selected` (or
    `{count} selected, {hidden} hidden` when search or the provider filter hides selected accounts),
    **Select all** / **Clear** (for visible accounts), **Turn on**, **Turn off**, **Clear
    cooldown**, **Remove…**, and **Done**.
- **Spends or deletes:** **Remove…** opens a confirmation dialog (**Remove** / **Cancel**), noting
  if search or the provider filter hides selected accounts, before deleting saved sign-ins from
  core's credential store. Accounts defined in the settings file are skipped by batch **Turn off**
  and **Remove…** (reported in a notice); batch **Turn on** and **Clear cooldown** still run on
  them. Nothing spends from an account.
- **Settings read:** none directly. The 7-day counts come from core's usage record, which core keeps
  while `usage.enabled` is on ([config.md](config.md#usage)). The view starts from the active
  theme's **Lists** layout (default view before `pluxy.accounts.view` is set in browser storage).

## An account's page

- **Address:** `#/accounts/<id>` (`data-page="account"`). `#/accounts/<id>/sign-in` opens **Sign in
  again** on the page (for sign-in accounts). `#/accounts/<id>?alias=<name>` opens **Edit settings**
  (for readable sign-in accounts) with a new alias row prefilled with `<name>`, then removes
  `?alias` from the address when closed. If `<id>` is not in core, the page shows **This account is
  not in pluxy.** and **Back to accounts** (`#/accounts`).
- **Kept current:** polls accounts, provider status, 7-day usage for this account, and its latest 6
  requests every 10 seconds while visible. If a refresh fails over loaded data, or provider status
  could not be read initially, a warning notice keeps the last loaded data and offers **Try again**.
- **What it shows:**
  - Opening header: provider mark with condition dot, account name, plan pill (when the provider
    reports a plan), condition line (**Serving** or the reason sentence, with the provider name
    appended when the reason does not start with it), last error with timestamp (when needing
    attention or waiting), and the one inline fix action (**Sign in again**, **Turn on**, **Clear
    cooldown**, **Open Extensions**, or **Open the settings file** for a config-file account whose
    key was refused; exhausted accounts show no fix button). When an account cannot be read, the
    header explains how to replace or restore its file, offers a **Details** fold with core's error
    when present, and shows only **Change it** below it (and **Sign in again** when opened from its
    address).
  - **Limits:** every limit reported by the provider, `Read at {time}` and **Refresh** once read
    (otherwise a read is kept for 5 minutes, and read again once a reset it names has passed).
    Windowed limits show the limit name (**5-hour limit**, **Daily limit**, **Weekly limit**,
    **Monthly limit**, `{count}-day limit`, `{count}-hour limit` or `{count}-minute limit` for other
    whole lengths, or the provider's label), remaining share (`{percent}% left`, **Used up**, or
    **No limit**), a full-width meter bar, reset time (`Resets {when} · in {duration}`, or **Reset
    available** once passed), an even-pace tick on the bar for active finite windows, and a pace
    warning below the bar when spending runs ahead of even pace. Unwindowed USD credit balances show
    the provider's label (or **Credit balance**) and `{amount} left` without a bar. When reported,
    the footer shows `Manual resets: {count} left` and `Subscription ends {date}`. When no limits
    show, states **Limits are read while the account takes requests.** (when not serving or
    waiting), **Reading limits…**, `Not reported by {provider}` (or **No limits reported**), or
    **Limits unavailable**.
  - **This week** and **Latest requests:** **This week** shows
    `{count} request · {percent}% succeeded` (plural: `{count} requests · {percent}% succeeded`),
    horizontal bars for the top 5 models in the last 7 days, and **See its requests**
    (`#/activity?account=<id>`, when at least 1 request ran), or **No requests in the last 7
    days.** (**Try again** if unreadable). When the account has recent requests in the last 7 days
    (up to 6) or reading them failed, **Latest requests** sits beside **This week** above
    **About**; each row expands inline to show **Attempts** (when more than one ran) and facts
    (**Account**, **Provider**, **Model used**, **Key**, **Path**, **Tokens**, and **Trace** linking
    to `#/logs/<trace>`). With no recent requests, **Latest requests** is omitted and **This week**
    sits beside **About**.
  - **About:** **Provider**, **Signs in with** (`a sign-in with {provider}`, `an API key`, or core's
    kind, adding `, set in pluxy's settings file` for config-file accounts), **Sign-in** (omitted
    for API-key and signed-out accounts; otherwise **Stays signed in by itself**,
    `Could not renew: {error}`, or `Ends {when}`), **Order** (`First among {provider} accounts` or
    `Backup {count}`, linking to **Order & fallback** at `#/routing`), **Right now**
    (`{count} request under way` or `{count} requests under way`, when active), **Added**, and
    **Known to tools as** (`public_id`, when different from `id`).
  - **Change it:** for accounts added by sign-in, offers **Rename**, **Turn off** (when readable,
    enabled and not closed), **Edit settings**, and **Remove…** (unreadable accounts offer only
    **Remove…**). For config-file accounts, shows **Set in pluxy's settings file.** with **Open the
    settings file** (`#/config/source?account=<id>`).
  - **Settings, models and a test request** (folded; omitted when unreadable): read-only **Account
    settings**, **Models it serves** (non-excluded models with `→` aliases, or **It serves no
    models. Check its settings.**), **Test with** model selector (**The first model it serves** or a
    served model) with **Send a test request** (`Uses one request.`), and **Renew sign-in now**
    (only for refreshable sign-in accounts).
- **Actions:**
  - **Turn on**, **Turn off**, and **Clear cooldown:** run immediately without asking first.
  - **Refresh** (in **Limits**): runs immediately, clearing the cached read and fetching fresh
    limits from core.
  - **Rename:** opens a dialog (`Rename {name}`) editing **Name** (up to 64 characters; blank clears
    it), with **Save** and **Cancel**.
  - **Edit settings:** opens a dialog (`Edit {name}`) with a field for each account setting,
    labelled with its key (`request_retry` is **Credential request retries** and `model_alias` is
    **Account model aliases**): `prefix`, `proxy_url`, `priority`, `weight`, `disable_cooling`,
    `websockets` (Codex accounts only), `request_retry` (**Inherit** or **Custom**),
    `max_concurrency`, `models`, `excluded_models`, `headers`, `model_alias` and `settings`.
    Redacted proxy credentials, headers and settings stay unchanged unless edited. **Save** saves;
    leaving with unsaved edits asks first (**Discard unsaved changes?**, **Discard changes** /
    **Keep editing**).
  - **Remove…:** asks for confirmation (`Remove {name}?`, **Remove** / **Cancel**) before deleting
    the saved sign-in and returning to `#/accounts`.
  - **Send a test request:** runs immediately without asking first, sending one live request through
    this account using the chosen model (or **The first model it serves**) and showing **Succeeded**
    (or the failure word), the served model, latency, error message, and reply preview.
  - **Renew sign-in now:** runs immediately without asking first, triggering a credential refresh
    and showing **Signed in again.** on success.
  - **Sign in again** (`#/accounts/<id>/sign-in`): opens the **Sign in again** section below the
    opening header (hidden in the header while open). Lists the provider's sign-in methods (**How to
    sign in**) when more than one exists, or starts the sole method automatically; if none exist,
    links to **Open Extensions** (`#/extensions`). Keeps non-secret settings already on the account
    optional under **More options**, uses the same sign-in controls as **Add an account**
    (**Continue**, **Cancel** / **Cancelling…**, **Open sign-in page**, **Copy link**, **Copy
    code**, **Paste the address you land on**, **Load from file**, **Try again**), and refuses a
    sign-in to a different upstream account (with a **Details** fold). On success, shows **Signed in
    again.** and returns to `#/accounts/<id>`.
- **Spends or deletes:** **Send a test request** spends one request against this account immediately
  without asking first (marked `Uses one request.`). **Remove…** asks for confirmation (**Remove** /
  **Cancel**) before deleting the saved sign-in from core's credential store and returning to
  **Accounts** (`#/accounts`). **Turn on**, **Turn off**, **Clear cooldown**, and **Renew sign-in
  now** run immediately without asking first and do not spend from the account or delete
  credentials.
- **Settings keys:** account fields under `extensions.<id>.accounts[]`
  ([config.md](config.md#accounts)).

## Add an account

- **Address:** `#/add-account` (`data-page="add-account"`).
- **Empty state:** when no installed provider offers sign-in methods, shows a notice and **Open
  Extensions** (`#/extensions`).
- **Pick a provider** (skipped when only one provider runs): the page asks **Which account do
  you want to add?** with up to 4 main tiles (**Claude**, **ChatGPT (Codex)**, **Gemini**, **Another
  service with an API key**, filled from other running providers up to 4). Any remaining running
  providers appear under **More providers** (`{count} more`).
- **Pick a way to add it:** the page says **Choose how to add it.** and shows **All providers** to
  go back, the provider heading, and each login method the extension offers (browser sign-in, device
  code, or API key). When a provider offers two or more methods, the first browser sign-in is marked
  **Recommended**. Press **Start** on a method.
- **Sign-in flow:**
  - Methods requiring upfront inputs show required fields first and optional fields under **More
    options**. Every secret field provides **Load from file** (reads UTF-8 text up to 1 MiB). Press
    **Continue** to begin, or **Cancel** to go back.
  - While waiting: shows provider instructions, **Open sign-in page** and **Copy link** (browser
    sign-in), the device code and **Copy code** (device flow), a countdown timer when `expires_in`
    is set, and any follow-up input (such as **Paste the address you land on**) with **Continue**.
  - **Cancel** cancels the in-flight sign-in (**Cancelling…** while waiting for core) and checks
    whether the sign-in finished before returning to the method list; leaving or closing the page
    also cancels a pending sign-in. On failure, shows the reason and **Try again**.
- **After adding:** shows the added account name (and plan pill if known), polls core's automatic
  provider check every second (up to 10 times) until it reports success or failure, and offers:
  - **Name** and **Save name:** optional display label (up to 64 characters). Prefills the
    provider-supplied label or the host from `base_url`; when **Hide names** is on, starts empty
    with the masked name as placeholder.
  - **Open account** (`#/accounts/<id>`) and **Add another**.
- **Or bring them from CLIProxyAPI:** **Import files…** picks one or more `.json` auth files (up to
  1 MiB each), imports each one, and lists added accounts, ignored unsupported settings, or skip
  reasons until you leave the page.
- **Spends or deletes:** nothing.

## Order & fallback

- **Address:** `#/routing` (`data-page="routing"`), tab **Order & fallback**.
- **Header action and refresh:** shows `Updated {when}` and **Refresh**, which marks the kept limit
  reads out of date and reloads accounts, routing rules, fallback chains, served models, config
  format and status. Only limit reads refresh on their own: each is read again once it is 5 minutes
  old (checked every 30 seconds). If a refresh fails over loaded data, a warning
  notice names when the shown data was read and offers **Try again** to reload everything.
- **Account order:**
  - **Empty states:** when core has no accounts, shows **No accounts yet.** and **+ Add an
    account** (`#/add-account`). When every provider has only one account, explains there is nothing
    to order yet and offers **+ Add an account** (`#/add-account`).
  - **Provider cards:** shows one card per provider with two or more accounts (sorted by provider
    name; unreadable accounts are omitted). Each header shows the provider mark, name and account
    count (`{count} accounts · {serving} serving`, excluding unchecked accounts). Providers with one
    account each appear in a summary line below
    (`One account each, so nothing to order: {providers}.`).
  - **Priority groups:** groups each provider's accounts by priority, highest first (unset priority
    is `0`), under **First**, **Backup 1**, **Backup 2**, and so on, each showing
    `Priority {priority}` beside its heading.
  - **Account rows:** each row shows the provider mark with condition dot, account name (linking to
    `#/accounts/<id>`), condition word and reason (or `base_url` host when simply serving), plan
    pill, two shortest request limits (read for up to 24 serving or waiting accounts, cached 5
    minutes), and inline fix (**Sign in again**, **See what to do**, **Open Extensions**, **Turn
    on**, or **Clear cooldown**). At most one filled primary repair button appears on the page, and
    all repair buttons draw outlined while the fallback editor is open.
  - **Changing order and weight:**
    - Move a sign-in account up or down a group with **↑** or **↓** (disabled as **Already first**
      or **Already last** when it is alone in the first or last group), or drag its handle onto
      another group or the top or bottom drop edge (**Drop here to make a new first group** / **Drop
      here to make a new last group**). Each move saves immediately.
    - Config-file accounts cannot be moved here. In a provider card with both kinds, each
      config-file row links to **In the settings file** (`#/config/source?account=<id>`). When every
      account in a provider card comes from the settings file, handles and per-row controls are
      omitted and one **In the settings file** link (`#/config/source`) sits in the card header.
    - When **How a group shares requests** is set to **Split by weight**, each sign-in account shows
      **Weight {n}** (default `1`). Pressing it opens an inline **Weight** integer input (`0` takes
      no requests; empty resets to `1`; saves on Enter or blur; cancels on Escape).
- **Fallbacks:** lists model fallback chains (`routing.chains`). When none exist, shows a note that
  requests wait or fail until one of the model's accounts returns. When core runs on `config.yaml`,
  **+ Add a fallback** is hidden and a warning notice points to `pluxy import cpa`.
  - Each chain shows the requested model, **Edit**, **Remove…**, and its steps in order (each with
    its provider mark when set, model name, and optional provider and `only {accounts}` limit).
  - **+ Add a fallback** (opens below the list) and **Edit** (opens inline inside that chain's row)
    open the editor: **When a tool asks for** (read-only when editing; on a new fallback, step 1
    follows this name until changed), **Try, in order:** with up to 8 steps — each having **Model**
    (picking a served model fills **Provider**), **Provider** (**Any provider** or a running
    provider with accounts), **Only some accounts** checkboxes (shown once a provider is picked,
    including config-file accounts), **↑** / **↓**, and **Remove step** — plus **+ Add a step**
    (disabled at 8 steps), **Save**, and **Cancel**. Warns if no step names the requested model
    itself.
  - **Remove…** asks for confirmation (**Remove** / **Cancel**) before deleting the chain.
- **Rules:** shown in a side pane. Each switch or select saves immediately, and number or text
  fields save on Enter or blur; a brief **Saved** tick confirms each save. **Release a quiet
  conversation after** is disabled while **Keep a conversation on one account** is off.

| Rule label | Where shown | Config key ([config.md](config.md#routing)) | Notes |
| --- | --- | --- | --- |
| **How a group shares requests** (**Take turns**, **Split by weight**, **Fill one first**, **Least busy first**, **Soonest reset first**) | Always | `routing.strategy` | Controls weight inputs in **Account order** when set to **Split by weight** |
| **Keep a conversation on one account** | Always | `routing.session_affinity.enabled` | Keeps a conversation on the account it started on |
| **Release a quiet conversation after** | **More rules** | `routing.session_affinity.ttl_ms` | Duration such as `1h` or `30m`; disabled while **Keep a conversation on one account** is off |
| **Extra rounds when every account fails** | **More rules** | `routing.request_retry` | Blank (**Automatic**) lets core decide |
| **Accounts to try per round** | **More rules** | `routing.max_accounts` | `0` tries every account |
| **Longest wait for a free account (seconds)** | **More rules** | `routing.max_wait_ms` | `0` never waits |
| **Rest an account after it fails** | **More rules** | `routing.disable_cooling` | Inverted: off sets `disable_cooling` to `true` |
| **Rest after a provider error (seconds)** | **More rules** | `routing.transient_error_cooldown_ms` | `0` uses pluxy's own wait, from 1 second up to a minute; `-1` never rests |
| **Show tools when a limit resets** | **More rules** | `routing.quota_response_mode` | On sets `usage-limit`; off sets `retryable` |
| **Prefixed accounts answer only prefixed names** | **More rules** | `routing.force_model_prefix` | Prefixed accounts answer only names carrying their prefix |

- **Spends or deletes:** **Remove…** deletes the chosen fallback chain after confirmation
  (**Remove** / **Cancel**). Priority moves, weight edits, rule changes, **Turn on**, and **Clear
  cooldown** save immediately without asking first. Nothing spends from an account.
- **Settings keys:** account `priority` and `weight` under `extensions.<id>.accounts[]`
  ([config.md](config.md#accounts)), `routing.chains`, and the `routing.*` keys in the table
  ([config.md](config.md#routing)).

## Activity

Activity has two tabs: **Requests** and **Usage**. When `usage.enabled` is off, both tabs show a
single notice linking to **Turn it on in Config** (`#/config/logging`).

### Requests

- **Address:** `#/activity` or `#/usage` (`data-page="usage"`). Supports query parameters
  `failed=1`, `provider`, `account` (ID or public ID), `model`, `key`, and `trace=<id>` (reads down
  up to 10,000 events to locate and open that request).
- **Header actions:**
  - **Refresh:** reloads requests, accounts, keys, logging settings and summary. Requests do not
    auto-refresh on a timer, so rows do not shift while you inspect them.
  - **Save as spreadsheet:** exports up to 10,000 newest matching requests to
    `pluxy-requests-YYYY-MM-DD.csv` with columns
    `Time, Model, Provider, Account, Client key, Failed, Status, Latency, Tokens, Trace ID`. Notes
    if the export hit the 10,000-row cap, and warns when **Hide names** is on that the downloaded
    CSV contains real names.
- **Filters:** **All** / **Failed** switch, **Filter** button opening dropdowns for **Provider**,
  **Account**, **Model** and **Key** (each appears when at least 2 options exist or the filter is
  active), removable filter chips, and **Clear filters**.
- **Table:** groups requests under local day headings (**Today**, **Yesterday**, or full date),
  loading 50 rows at a time with **Show older**. Columns: **Time**, **Model**, **Account** (with
  detour chips such as **2nd**, **3rd**, **4th**, **5th or later**, **fallback {step}**, or **via
  backup**), **Key**, **Tokens**, **Time taken**, and **Result** (check mark or failure word chip);
  narrower list panes hide **Key**, **Tokens**, and then **Time taken** (and wide screens hide all
  three while the side detail pane is open), though every field stays in the detail pane. At the end
  of an unfiltered list, states how far back core's memory keeps requests and links to **Usage**
  when older day files exist. If core dropped or failed to write usage records to disk since
  starting, a warning banner states the count and links to **Logs**.
- **Request detail pane:** opens when you select a row. Shows:
  - Provider, account, outcome chip, and three tiles: **Time taken**,
    **Tokens** (`{input} → {output}`), and **Tries** (or **Fallback step**).
  - Why it went where it did: a decision sentence (for example,
    `Tried <account>: rate limited. Then <account> answered in 2.4 s.`), fallback note, accounts
    left out and why, and why the answering account was chosen (linking to **Order & fallback** when
    driven by account order). When no account serves the requested model, lists served models per
    account with **Add an alias** / **Add an alias on {account}** links (opening
    `#/accounts/<id>?alias=<model>`) or **Open {account}** for config-file accounts, plus a link to
    **Tools**.
  - **Attempts** list when more than one attempt ran.
  - The request's facts: **Time**, **Account**, **Provider**, **Model used** (when different from
    requested), **Key**, **Path**, **Tokens** (`in`, `out`, `cached`), and **Trace** (links to
    `#/logs/<trace>` for failed requests or when `logs.request_log` is on; otherwise copyable text).
  - Next-step button: **Open {account}** or **Open its log**.
- **Spends or deletes:** nothing.
- **Settings read:** `usage.enabled`, `usage.max_events`, `usage.max_age_ms`
  ([config.md](config.md#usage)); `logs.request_log` ([config.md](config.md#logs)).

### Usage

- **Address:** `#/activity/usage` (`data-page="activity/usage"`). Supports a single filter in the
  query (`provider`, `account`, `model`, or `key`).
- **Refresh:** auto-refreshes every 60 seconds while visible; **Refresh** in the header reloads
  immediately.
- **Range selector:** **24 hours** (1 hour per bar), **7 days** (default, 1 local day per bar), or
  **30 days** (1 local day per bar). Aggregates closed day files from disk (`usage.keep_days`,
  default 90 days) with today's events from memory; notes when pluxy's record starts after the
  beginning of the selected range.
- **Summary tiles and chart:** four tiles — **Requests** (with failed count), **Went through**
  (percentage and ratio), **Tokens** (with cached count), and **Avg time** (per request). Selecting
  **Requests**, **Went through**, or **Tokens** switches the bar chart below; **Avg time** is
  read-only. Chart bars support mouse hover and keyboard navigation (`ArrowLeft`, `ArrowRight`,
  `Home`, `End`) to read individual bar figures. **Show the numbers** / **Hide the numbers** toggles
  the tabular data behind the chart.
- **Failure hotspot:** when at least 3 requests failed in the range and one model accounts for half
  or more, shows a line naming that model with **See them** linking to filtered **Requests**.
- **Breakdown table:** switch between **Provider**, **Model**, **Account**, and **Key**. Columns
  show name, **Requests**, **Share** (stacked bar and percentage), **Failed**, **Tokens**, and **Avg
  time**. Displays the top 10 rows with **Show all {count}** / **Show the top 10**. Selecting any
  row filters **Usage** to that item, displaying a removable filter chip and a **See these
  requests** link to **Requests**.
- **Spends or deletes:** nothing.
- **Settings read:** `usage.enabled`, `usage.keep_days` ([config.md](config.md#usage)).

## Tools

- **Address:** `#/tools` (`data-page="tools"`).
- **Header action:** **Refresh** runs a fresh tool scan and reloads keys and 7-day key usage. If
  core has never scanned, opening the page starts one scan and polls every second while it runs. If
  a refresh or scan fails over an already-loaded tool list, a warning notice names when the shown
  data was read and offers **Try again**.
- **Coding tools:** lists coding tools detected on the computer core runs on, with a summary line
  (`{installed} installed · {connected} connected · checked {when}`, plus **Detected on the
  computer pluxy runs on.** when viewed from another computer). Connected tools appear first, then
  other installed tools; uninstalled or unchecked tools sit under the **Other tools ({count})** fold
  (open automatically alongside **No coding tools found.** when no tool is installed).
  - Each row shows the tool's mark, name (**Codex** for `codex`), version (when found), state badge
    (**Connected**, **Installed · not connected**, **Settings need update**, **Cannot change
    settings**, **Not installed**, or **Not checked**), settings file path (shortened when **Hide
    names** is on), and action.
  - Outside an open form, at most one filled primary button appears on the page: the first
    installed tool with **Settings need update** that has settings to paste and no host action
    (its **Connect** / **Connect again** or **Set up** button, unless **New key** is open), or
    **New key** in **Keys** when no tool needs an update.
  - Tools without paste snippets (**Claude Desktop**, **Grok Build**, **Hermes Agent**) read **Set
    up from the desktop app** (and a footer note says the same unless all three appear as rows).
  - Warns with an **Add an account** link (`#/add-account`) when pluxy has no accounts. On cores
    without `GET /setup`, displays a note to use the address and a key below.
- **Connecting and disconnecting a tool from the panel:**
  - **Which tools:** **Claude Code** (`~/.claude/settings.json`) and **Codex**
    (`~/.codex/config.toml`), when installed on core's computer and their settings file is neither
    refused nor already connected by hand.
  - **Buttons and hint:** an unconnected eligible row shows **Connect** and **Set up by hand**,
    with a line naming the file and noting that **Connect** makes a key, writes it into that file
    on this computer (or on the computer pluxy runs on when remote), keeps a copy of the file as it
    was, and **Disconnect** puts it back. Once connected by pluxy, the row shows **Disconnect** (and
    **Connect again** if the file later stops pointing at pluxy), and **Set up by hand** is hidden.
    A tool connected by hand keeps **Set up** alone.
  - **What Connect writes and where:** runs immediately without asking first and closes any open
    **Set up by hand** steps on success. Core makes a client key named after the tool (reusing an
    existing core key if the file already holds one), uses the model picked in **Set up by hand** if
    any (otherwise the best-matching served chat model, or leaves model settings alone when core
    serves no chat model yet), and merges pluxy's settings into the tool's file in the home folder
    of the user core runs as. Other settings stay, except that for Claude Code it removes
    `env.ANTHROPIC_API_KEY`, which **Disconnect** puts back, and for Codex it removes `env_key` and
    `requires_openai_auth` under `[model_providers.pluxy]`. It tightens the file to owner-only:
    `0600` for a new file, or group and other access removed from an existing one:
    - What each tool's file gets is in [clients.md](clients.md#what-each-tool-gets).
    - Core refuses symlinks, non-regular files, files larger than 2 MiB, files or folders owned by
      another user, unexpected formats, or a file modified while being updated.
    - Before writing, core saves a private backup record (original file contents, permissions,
      whether the file or folder was created, applied bytes, and created key ID) in
      `state/tools/<tool>.json` beside core's config. A note under the row prompts you to restart
      the tool after connecting.
  - **What Disconnect puts back:** runs immediately without asking first (available only for tools
    pluxy connected). If the file still matches what **Connect** wrote, restores the original file
    bytes and permissions (or deletes the file — and its folder if empty — when **Connect** created
    them). If the file changed since, keeps those later changes and reverts or removes only the
    settings **Connect** changed that still hold **Connect**'s values (and removes an empty
    `[model_providers.pluxy]` table that **Connect** added). Deletes the backup record and removes
    the client key **Connect** created unless another connected tool's record uses it or it is the
    last client key. A note under the row reports whether the file was restored, merged, or
    removed.
- **Set up by hand** / **Set up** (**Claude Code**, **Codex**, **OpenCode**, **Pi**, **Oh My Pi**;
  toggled with **Hide**, one row open at a time): opens three inline numbered steps:
  1. **Make key** (or **Make another key** if a key with that tool's name already exists): creates
     a client key named after the tool and substitutes it directly into step 2's snippet in page
     memory only (closing its one-time notice in **Keys**, deleting the key, or leaving the page
     clears it from the snippet).
  2. **Model {tool} starts with** selector (when pluxy serves models; picking a model here also
     sets the model **Connect** writes for that tool; when none are served, keeps `<model-id>` and
     links to **Models your tools can ask for** on **System**) and config file snippet(s) with
     **Copy**.
  3. Start the tool again so it reads the new settings.
- **Point a tool at pluxy** (side pane, accessible region **Address for tools**): switches between
  **OpenAI** (`/v1`), **Claude** (origin) and **Gemini** (origin) to display the matching **Base
  URL** with **Copy** (or notes when pluxy's address is not known yet), and shows the first client
  key's name (`Key · {name}` or **Key**) and masked value when keys exist. Below the card, when
  viewing a local core, states **Only programs on this computer can reach it.** or **Other computers
  on your network can reach it too.**, and links to **Addresses for other programs** on **System**
  (`#/system`).
- **Keys:** titled **Keys ({count})** once loaded, lists every client key with its name and masked
  value (an unnamed key shows as `Key {masked}`, with no second line), 7-day request count
  (`{count} request this week`, `{count} requests this week`, or `Not used this week`), and an
  actions menu button (`Actions for {name}`). When no keys exist, shows **No keys. Until there is
  one, any program that reaches pluxy can use it.** and **New key**. While keys are listed, a footer
  note says a key is shown only once, when it is made.
  - **New key:** opens an inline form with an optional **Name** (up to 64 characters), **Make key**,
    and **Cancel**. Creating a key displays its full value once with **Copy** and **Close** (held
    only in page memory until closed, deleted, or you leave the page).
  - **Rename** (in the row's actions menu): opens an inline input (up to 64 characters) with
    **Save** and **Cancel** to edit the key's label (`client_key_labels`). If core answers that it
    cannot rename keys, **Rename** is hidden and a notice says so.
  - **Delete** (in the row's actions menu): disabled when only one key remains (with a row note to
    add another key first). Otherwise opens an inline confirmation (**Yes, delete** / **Cancel**)
    before deleting the key.
- **Spends or deletes:** nothing spends from an account. **Connect** and **Disconnect** write or
  revert the tool's settings file on core's computer immediately without asking first (**Connect**
  creates a client key and backs up the original file; **Disconnect** restores, merges, or removes
  the file and deletes the created key if unused and not the last key). **Delete** in **Keys**
  permanently removes a client key after confirmation (tools using it stop working).
- **Settings keys:** `client_keys`, `client_key_labels` ([config.md](config.md#top-level)); backup
  records in `state/tools/<tool>.json`.

## Settings

Settings lists its pages as topics in three groups: **This device** (**General**, **Themes**),
**pluxy** (**Config**, **Extensions**, **Logs**, **System**, **Setup**), and **From extensions**
(pages added by running extensions). In narrow windows (below 820 px), the topics list switches to a
dropdown above the page.

**General**, **Themes**, and the **Settings** tab of **Config** include a **Search settings** box at
the top of the column that filters rows by label, description, note, and config key (showing
`No setting matches that.` when nothing matches). Rows that save on change show **Saving…** while
saving and a brief **Saved** tick after saving, or revert to the saved value with an error under the
row if saving fails.

### General

- **Address:** `#/settings` (`data-page="settings"`), group **This device**.
- **Search:** **Search settings** filters the rows on this page.
- What it sets (kept in this browser, each saved at once with a brief **Saved** tick):
  - **Appearance** (under **Look**): **Light**, **Dark**, or **Follow the system**. When the active
    theme supports only one appearance, states that it is dark only or light only and links to
    **Themes** (`#/themes`).
  - **Hide names** (under **Privacy**): masks account e-mail addresses, names, IDs and key labels on
    screen across every page (does not mask copied text or downloaded files) and adds the **Names
    hidden** button to the header strip.
  - **Sign out** (under **This browser**): asks for confirmation (**Yes, sign out** / **Cancel**),
    then removes the management key from browser storage and returns to the sign-in screen.
- **Spends or deletes:** **Sign out** clears the stored management key from this browser after
  confirmation (**Yes, sign out** / **Cancel**).

### Themes

- **Address:** `#/themes` (`data-page="themes"`), group **This device**. See [themes.md](themes.md)
  for the theme file format, tokens, hooks and T3 Code compatibility.
- **Search:** **Search settings** filters the **Layout** and **Custom CSS** rows on this page.
- **Theme** (stored in core, shared across all windows; everything below it is for this device
  only): shows a grid of visual preview cards for built-in themes (**Default**, **Terminal**,
  **Paper**) and any added themes. Each card renders a miniature preview (split light and dark for
  dual-appearance themes), five palette dots, the theme's name, description, and appearance support
  (**Light and dark**, **Light only**, or **Dark only**). Selecting a card applies and saves that
  theme immediately. Unusable stored themes appear as unselectable cards explaining the error, with
  **Remove** (**Yes, remove {name}** / **Cancel**).
  - **Save theme file:** downloads the active theme's JSON file.
  - **Remove:** shown for user-added themes; asks for confirmation (**Yes, remove {name}** /
    **Cancel**) before deleting the theme from core and reverting to Default.
- **Layout** (device-local; overrides the active theme until you press **Reset layout**; marks the
  active theme's own default with `· theme` and flashes **Saved** on change):
  - **Frame:** **Inset**, **Flat**
  - **Navigation:** **Sidebar**, **Rail**, **Top**
  - **Width:** **Wide**, **Full**, **Narrow**
  - **Density:** **Compact**, **Normal**, **Roomy**
  - **Tabs:** **Top**, **Side**
  - **Details:** **Beside**, **Below**
  - **Lists:** **Table**, **Cards**
- **Add a theme:** drop a `.json` file onto the drop area (**Drop a theme file here, or choose
  one.**), pick one with **Theme file** (checked against the 256 KiB limit before reading), or paste
  JSON into **Or paste a theme file** and press **Add** (**Adding…** while saving). Accepts pluxy or
  T3 Code `.json` theme files; valid themes are stored in core and turned on immediately (replacing
  a stored theme with the same ID).
- **Custom CSS** (device-local):
  - **Custom CSS** switch: turns both the theme's own CSS (noted when the active theme includes CSS)
    and your own CSS on or off (flashes **Saved**; if custom CSS hides this switch, reload with
    `?safe`).
  - **Your CSS:** applies as you type on top of every theme.
- **Spends or deletes:** **Remove** deletes a stored theme from core after confirmation (**Yes,
  remove {name}** / **Cancel**).

### Config

- **Address:** `#/config` (**Settings** tab) and `#/config/source` (**Settings file** tab;
  `?account=<id>` highlights and scrolls to that account in the editor), `data-page="config"`, group
  **pluxy**. `#/config/network` and `#/config/logging` open the **Settings** tab scrolled to that
  section; `#/config/common` also opens **Network**, and `#/config/connectivity` and
  `#/config/advanced` open **Keys**.
- **Top notices:** warns if the settings file on disk does not parse (disabling **Settings**
  controls with **Try again**, while keeping links to **Order & fallback** and **Tools** usable) or
  if core rejected the latest reload and is running the previous version. If a settings refresh
  fails over loaded data, shows a stale warning notice with **Try again**.
- **Settings tab:** includes **Search settings** at the top. Each row displays its config key in the
  current file format (`config.json` or `config.yaml`). Switches save immediately; text and number
  fields save on Enter or blur; each row shows **Saving…** while saving and a brief **Saved** tick
  after saving.

| Section | Label | Config key ([config.md](config.md)) | Notes |
| --- | --- | --- | --- |
| **Network** | **Outbound proxy** | `proxy_url` | Shows saved proxy without password; changing the address requires re-entering credentials if a password was saved |
| **Network** | **Account order, retries and cooldowns** | — | **Open Order & fallback** links to `#/routing` |
| **Other computers** | **Let other computers manage pluxy** | `management_allow_remote` | Takes effect at once; asks (**Turn off** / **Keep it on**) before disabling when accessed remotely |
| **Other computers** | **Address pluxy listens on** | `listen` | Takes effect on next start (notes current and pending addresses once changed, and warns if non-loopback while remote management is off); asks (**Save the address** / **Do not change it**) if the new host or port could lock out the current session |
| **Logging** | **Write pluxy's log to a file** | `logs.to_file` | Required to view **pluxy's log** on **Logs** |
| **Logging** | **Largest log size (MB)** | `logs.max_total_size_mb` | `0` means no limit |
| **Logging** | **Failed requests to keep** | `logs.error_logs_max_files` | `0` keeps all |
| **Logging** | **Keep a record of requests** | `usage.enabled` | Controls recording for **Home** and **Activity** |
| **Logging** | **Log every request** | `logs.request_log` | While on, the **Failed requests** tab on **Logs** lists none; open logs by trace ID |
| **Keys** | **Keys for coding tools** | — | **Open Tools** links to `#/tools` |
| **Keys** | **Management key** (**Replace key**) | `management_key` | Asks (**Yes, replace key** / **Cancel**), generates a new random key, signs this browser in with it, and shows **New management key** once with **Copy** and **Close** (other windows and commands must sign in again) |

- **Settings file tab:** edits the raw `config.json` (or `config.yaml`) with secrets shown as
  placeholders (leaving a placeholder unchanged preserves the secret).
  - **Find in file** with **Previous**, **Next**, and match count.
  - **Check for mistakes:** validates the draft with core without saving.
  - **Review and save** (shown when you have unsaved edits): opens **Review changes** with a line
    diff (**Removed** / **Added**, masking any newly typed secrets) before **Save** or **Cancel**.
  - **Refresh:** reloads from disk (asks **Discard your edits and refresh the file?** with
    **Refresh** / **Cancel** before discarding unsaved edits).
  - **Discard edits** (shown when you have unsaved edits): reverts the editor to the last loaded
    file.
  - Leaving the tab or page with unsaved edits asks (**Leave** / **Stay**).
- **Spends or deletes:** **Replace key** invalidates the previous management key after confirmation
  (**Yes, replace key** / **Cancel**); **Save** overwrites the config file after diff review.

### Extensions

- **Address:** `#/extensions` (`data-page="extensions"`), group **pluxy**.
- **Header action:** **Refresh** reloads installed packages, running status and registries. Polls
  installed packages and status every 1.5 seconds while any extension is in state **Starting**.
  Displays a warning notice when core runs with `pluxy serve -safe-mode`.
- **Installed:** lists installed extensions with an initial mark, provider name, package ID, version
  and state badge (or **No extensions yet** when none are installed). Selecting an extension opens
  its detail view:
  - Facts: **State**, **Version**, **Installed from**, **Installed**, **Checksum** (first 16 hex
    chars), **Why it stopped** (if any), and for each running process copy (older draining versions
    labelled **Finishing requests on the version before**): **Process ID**, **Requests now**,
    **Restarts**, and **Last error**.
  - **Settings** form (when enabled and the extension declares a settings schema): saves
    extension-specific settings with **Save** (secret fields show `A value is set.` with a **Clear
    {label}** checkbox).
  - **Turn off** / **Turn on:** stops or starts the extension program immediately without asking
    first (its accounts stop taking requests while off, but are kept).
  - **Remove:** asks for confirmation (**Yes, remove** / **Cancel**), then deletes the extension
    program while keeping its accounts.
- **Available to install:** lists uninstalled packages from `packages.registries` (and the bundled
  registry) with mark, provider name, package ID, version and **Install** (**Installing…** while
  installing). Shows `Every extension on offer is installed.` when none remain. Warns individually
  for any registry that could not be read; links to **Open the settings file** (`#/config/source`)
  when no registry is configured.
- **Spends or deletes:** **Remove** deletes the installed extension package after confirmation
  (**Yes, remove** / **Cancel**); accounts stay. **Turn off**, **Turn on**, and **Install** run
  immediately without asking first.
- **Settings keys:** `packages.registries` ([config.md](config.md#packages)).

### Logs

- **Address:** `#/logs` (`data-page="logs"`), group **pluxy**. `#/logs/<trace ID>` opens the
  **Failed requests** tab on that trace ID. When **Hide names** is on, a notice states that masking
  applies on screen only and downloads contain the raw log.
- **pluxy's log** (tab):
  - Follows core's log file every 2 seconds while visible and **Follow new lines** is on (both
    **Follow new lines** and **Wrap lines** start on). Keeps the latest 10,000 lines in browser
    memory.
  - **Find in log** and **Show** (**All lines**, **Warnings**, **Errors**) filter the loaded lines.
  - **Download:** saves the currently shown lines as `pluxy-log.txt` (unmasked).
  - **Clear log:** asks for confirmation (**Yes, clear** / **Cancel**) and deletes core's log file;
    failed request logs stay.
  - When `logs.to_file` is off, shows **Turn on file logging** (enables `logs.to_file` in one click)
    and **Logging settings** (`#/config/logging`).
- **Failed requests** (tab):
  - Lists full logs kept for recent failed requests (columns: **Request**, **Time**, **Trace ID**,
    **Size**). While `logs.request_log` is on, the list is empty and requests are opened by trace
    ID.
  - **Trace ID** and **Open:** validates the trace ID format (`YYYYMMDDHHMMSS-<16 hex>`) and opens
    that request's log.
  - Opening a log shows **Download** and **Copy trace ID** above the log text. Logs larger than 2
    MiB cannot be shown or downloaded in the panel (read them in core's `logs` folder).
- **Spends or deletes:** **Clear log** deletes core's log file after confirmation (**Yes, clear** /
  **Cancel**).
- **Settings keys:** `logs.to_file`, `logs.max_total_size_mb`, `logs.error_logs_max_files`,
  `logs.request_log` ([config.md](config.md#logs)).

### System

- **Address:** `#/system` (`data-page="system"`), group **pluxy**.
- **Header action:** **Refresh** reloads status and served models. Shows a warning notice when core
  runs with `pluxy serve -safe-mode`.
- **About:** shows **Version** (and 12-character commit hash), **Built** timestamp (or **Unknown**),
  **Address** with **Copy**, and **Settings file** (whether the latest file is in use, or why reload
  refused it).
- **Models your tools can ask for:** shows the total model count in its header and lists served
  models grouped by provider and extension ID (with each group's model count), with **Model** (and
  **Copy**), **Also called** (aliases), and **Accounts**. When none are served, shows **No models
  yet** with **Open Accounts** (`#/accounts`) and **Open Extensions** (`#/extensions`).
- **Addresses for other programs:** links to **Tools** (`#/tools`) and lists base URLs (**What it
  speaks**, **Base URL**, **Copy**) for **OpenAI API** (`<origin>/v1`), **Anthropic (Claude) API**
  (`<origin>`), **Gemini API** (`<origin>`), **Codex with an API key** (`<origin>/v1`), and **Codex
  signed in with ChatGPT** (`<origin>/backend-api/codex`).
- **Spends or deletes:** nothing.

### Setup

- **Address:** `#/setup` (`data-page="setup"`), group **pluxy**. Titled **Set up pluxy** on a first
  run and **Setup** afterwards.
- **First-run behavior:** on a first run, signing in with no page in the URL hash opens Setup
  automatically in place of Home, in a focused window with no navigation: one step on screen
  (**Step {n} of 3**) under a row of the three steps, each a button that opens it, with **Back**
  and **Continue** at the card's foot and **Finish later** at the top. After the first run Setup is
  a checklist among the Settings topics, in the frame. If core does not serve `GET /setup` (404),
  Setup is omitted from Settings.
- **CLIProxyAPI import line** (shown when core detects a CLIProxyAPI setup: at the end of step 1,
  below its sign-in form, on a first run; above the steps afterwards):
  - **Preview import** runs a dry run and shows three folded lists (**Will import**, **Set
    differently in pluxy**, **Left out**).
  - **Import now** (available only from a current preview; a newer scan clears the preview) runs
    that exact import, reloads setup and accounts, and pre-ticks needed providers in step 1 (naming
    any unavailable provider with an **Open Extensions** link). Import never changes core's
    management key.
  - Once an import is recorded, the line shows when it ran and offers **Import again**. If core runs
    on `config.yaml` (409) or lacks the endpoint (404), **More details** shows the terminal command
    (`pluxy init` or `pluxy import cpa`).
- **Three numbered steps** (one open at a time; first incomplete step opens on first run, all start
  folded afterwards):
  1. **Your AI accounts:** tick provider kinds (detected kinds are pre-ticked with core's reason;
     additional kinds sit under **More ({count})**), press **Add {names}** to install them, then
     sign in below (**Choose how to add it.**: **Start** on one way, as on **Add an account**).
     Press **Continue**, quiet until at least one account can take requests and filled after.
  2. **Your coding tool:** shows the same coding-tool list, **Connect** / **Disconnect** actions
     (for Claude Code and Codex), and three-step **Set up** / **Set up by hand** snippets as
     **Tools** (keys made in **Set up** / **Set up by hand** stay in memory only while step 2 is
     open). Press **Continue** (filled once a tool uses pluxy), or **Refresh** to re-scan.
  3. **Check it works:** choose an account (when 2 or more can be tested) and optionally **Choose a
     model**, then press **Send a test request**. The test is not listed in Activity or Usage. Press
     **Finish setup** (after passing), **Test again**, **Finish anyway**, or **Finish without
     testing**.
- **Leaving setup:** on first run, **Finish later** marks setup done and opens **Home** with a
  **Finish setting up pluxy** card (the three steps, what is left, **Continue setup** and **Hide**),
  kept in this browser for this pluxy until setup is finished or the card hidden. Setup stays under
  Settings. Afterwards, **Back to Home** returns to **Home**.
- **Spends or deletes:** **Send a test request** spends one request against the chosen account
  (stated above the button). **Import now** writes imported accounts and settings only after you
  preview and confirm. In step 2, **Connect** and **Disconnect** write or revert the tool's
  settings file on core's computer (and create or remove its client key) immediately without asking
  first.

### Extension pages

- **Address:** `#/ext/<publisher>/<name>/<page>` (`data-page="ext/<publisher>/<name>/<page>"`),
  group **From extensions**.
- **How they run:** each page contributed by a running extension renders inside a sandboxed
  `<iframe>` served from core's separate extension-pages origin (`extension_pages`). The frame never
  receives the management key; it communicates with the panel over a message channel that provides
  theme tokens, layout, **Hide names** state, and the extension's own settings. If the frame
  navigates to another document, the panel closes its channel and offers **Reload**.
- **Settings keys:** `extension_pages.listen`, `extension_pages.url`
  ([config.md](config.md#extension_pages)). See the
  [extension pages contract](extension-pages.md).

## Where API keys added in the panel are kept

An API key added on **Add an account** is stored in core's credential store (`credentials_dir`, by
default `credentials` beside the config file; [config.md](config.md#top-level)), one file per
account, readable only by core's user (mode `0600` on Unix; restricted to core's user and `SYSTEM`
on Windows). It is never written to `config.json` or `config.yaml`, and no management reply shows it
again.

Accounts already defined in the config file appear in the panel, keep working, and are edited in the
**Settings file** tab of **Config**.
