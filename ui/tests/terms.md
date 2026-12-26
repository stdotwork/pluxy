# UI terms

UI text must use the words in the Term column and avoid the ones in the "Do not use" column. `terms.test.ts` reads the English tables below.

## English

### Quota windows

A quota is the whole allowance a credential has with a provider. A limit is one window of that
quota. Credits are a money-like balance.

| Concept | Term | Do not use |
|---|---|---|
| Rolling 5-hour window | `5-hour limit` | `5h limit`, `5 hours limit` |
| 24-hour window | `Daily limit` | `24-hour limit` |
| 7-day window | `Weekly limit` | `7-day limit`, `7 days limit`, `1w limit` |
| About 30-day window | `Monthly limit` | `Monthly total quota` |
| Kimi's monthly coding window | `Monthly coding limit` | `Monthly coding quota` |
| Any other window length | `{n}-hour limit`, `{n}-minute limit`, `{n}-day limit`, `{n}-second limit` | `{n} hours limit`, `{n}h limit` |
| A limit for one scope | `{scope} weekly limit`, for example `Code review weekly limit` | `Code review Weekly limit` |
| Claude's Fable window | `Weekly Fable limit` | `Weekly Fable 5 limit` |
| xAI billing balance | `Monthly credits` | `Monthly included quota` |

A window of exactly 5 hours, 24 hours, 7 days or 28 to 31 days always gets the named label above,
whichever provider reports it and however the provider words it.

### Usage and resets

| Concept | Term | Do not use |
|---|---|---|
| Share of a window left | `{n}% remaining` | a bare `{n}%` on a full card |
| Spending or credits used | `Used {used} / {limit}`, `{n}% used` | `Spent {spent} / Limit {limit}` |
| When a window starts again | `Resets {time}`, `Resets in {duration}` | `Refreshes in`, `Renews` |
| A reset time that has passed | `Reset available` | `Refresh available` |
| Reload data from the server | `Refresh` | `Query`, `Load` |
| Spend a banked reset | `Use reset` | `Reset quota` |
| A reset an account holds and you can spend (Codex) | `banked reset`, `Banked resets` for the list | `reset credit`, `reset grant`, `manual reset` |
| End of a subscription | `Subscription ends {date}` | `Renewal time`, `Subscription expires` |
| End of a consumable | `Expires {time}` | |
| Short durations | `{n}s`, `{n}m`, `{n}h`, `{n}d {n}h` | `{n} min`, `{n} hr` |

### Credentials and status

| Concept | Term | Do not use |
|---|---|---|
| The page and nav entry for stored sign-ins | `Accounts` (the page's tab is `All accounts`) | `Authentication Files`, `Credentials` |
| A CLIProxyAPI sign-in file that Add an account imports, in body text | `auth file` | `credential file`, `OAuth file` |
| The record the proxy routes requests through | `credential` | |
| The upstream identity | `account` | |
| An account's condition, and the groups a list sorts accounts into | `Serving`, `Cooling down`, `Limit used up`, `Needs sign-in`, `Closed by provider`, `Cannot be read`, `Provider stopped`, `Turned off`; groups `Needs you`, `Waiting`, `Serving`, `Turned off` | `Active`, `Ready` |
| Temporary local block after errors (noun) | `cooldown` | `cooling` |
| The same, as a state | `cooling down` | `cooling` |
| Clear that block | `Clear cooldown` | |
| The first page | `Overview` | `Home` |
| The computer that holds the sign-ins | `your home`, with its name where there is room: `your home, office-pc` | `Home` alone, `the home` |
| The network a person's computers share | `your local network` | `home network` |
| Fill a secret input from a file on this computer (a key a person saved in a file) | `Load from file` | |
| Sign-in action | `Sign in` (owner to confirm) | `Log in`, `Login` |


### Provider names

Use one display name per provider, from one shared list in each UI:
`Claude`, `Codex`, `Gemini`, `Devin`, `Kimi`, `xAI`, `Muse (Meta)`, `Vertex AI`,
`AI Studio`, `OpenAI Compatible`. Use `Grok` only for xAI's product, CLI or plan names (`Grok Build`,
`SuperGrok`), not for the provider (owner to confirm). The Claude sign-in method is called `Claude subscription`,
not `Claude OAuth` or `Anthropic OAuth`.

### Casing

Sentence case for quota and credential strings: `Weekly limit`, `Clear cooldown`. Apply it when a
string is touched for another reason; there is no repo-wide casing pass.
