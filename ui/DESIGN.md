# Designing pluxy's UI

The rules every page in the kit follows, in the web panel and the desktop app, so the product reads
as one thing. Each rule has its reason; when a case is not covered, follow the reason. When a page
breaks a rule, change the page. When a rule is wrong, change it here first, in the same change.

The aim is calm, dense and polished, like T3 Code and Linear, for people who do not know what most of
the terms mean, with themes controlling as much of the look as possible.

## Show the system

1. **A page answers what is happening, why, and what comes next.** pluxy decides a lot for people:
   which account goes first, what it skips, what it tries again and when. Show that where they look for
   it. Do not leave it for them to work out from the parts.
2. **Glance, detail, act, in one place.** The list says how things stand, a row opens to why, and what
   people do every day is on the row itself. Nobody should have to open an account to turn it off.
3. **Places are for doing, Settings is for settings.** Something you look at, order or fix belongs to
   its place: account order in Accounts, logs in Requests, model names in Tools. An address that moves
   keeps working (`MOVED` in `kit/nav.ts`).

   A picture answers its own page's question: Overview says whether all is well, what is left and until when, and what
   needs the person; Devices shows how your computers work together: who
   is joined to whom, which tools each one runs, and where its requests go. Two pages never draw the same picture.

## One cause, one message, one button

4. **Group what shares a cause.** Twelve accounts held back by one missing extension are one message
   with one button; their rows only say their state. The badge in the sidebar counts causes too.
5. **If pluxy can fix it, it does, and says so.** Ask only for what needs the person: a sign-in, a
   payment, a choice. While pluxy is at work, say what it is doing and offer no button.
6. **Every bad state has its own words, a time, and the way out.** Limit used up, slowed by the
   provider, signed out and closed are four things. Say when it ends, or that nobody knows.
7. **Undo beats asking.** Turning off, reordering and renaming happen at once and offer Undo. Ask first
   only for what cannot be put back.

## Plain words

8. **Labels are nouns or verbs a person uses.** "Sign in again", not "Re-authenticate the
   credential". Terms follow `tests/terms.md`.
9. **A short sentence where a label is not enough.** Say what a choice does and when to pick it, under
   the choice, in one line. No taglines, and nothing that only repeats the label.
10. **Say a fact once per screen.** No summary line that repeats the list under it, no row that repeats
    the message above it.

## Keep it calm

11. **One way to show each kind of thing.** Quota is always the kit `Meter`; an account is always the
    kit account row; a status is always a dot and a word; a shared problem is always `ProblemList`. A
    page never draws its own version.
12. **At most one badge per row.** The plan pill is the badge. Status is a dot and a word in the row,
    not a chip. Group or filter by the rest.
13. **No alternative layouts or view switches** unless people really use both. A switch moves a
    decision we should make onto every person.
14. **One Refresh, always in the same place.** Every page that shows what core holds has it at the right
    end of the header (left of Close in Settings), and `R` and the command palette do the same thing. It
    reads everything on the page again where it stands: scroll, search, filters and open details stay,
    and a read that fails keeps the last data. What could not be read is named under the header, in
    view however far the page is scrolled, with Try again, until it is read or the page is left. An
    account whose quota could not be read says so in its row, with the time of the numbers shown.
    The notice names three of each kind and opens to the rest, the first line and Try again always in
    reach; it closes again when a new Refresh starts, and keyboard focus stays in it, or goes to
    Refresh when it goes. It is the only warning about what it names. Accounts that never answer do not
    keep the others from being read: a provider with several in a row that never answer is left for
    that Refresh, and all reading stops once pluxy itself does not answer. A page never draws its own
    Refresh button. Pages that only change settings have no Refresh.
    What only the open page has, such as Usage's time range, stands on the page, never behind the
    phone's “…”.
15. **Say how fresh a page is.** Beside Refresh stands one of: "Live" while the page follows core's
    events, "Paused" while it holds still on purpose, or "Updated 2m ago" when it does neither or has
    lost its connection. Its tooltip says why and when the page was last read. Never show an age on a
    page that is live.
16. **Colour is for information.** The default theme uses gold for the current place in navigation
    and blue for actions. On the page, green means serving, amber means waiting and red means
    something needs you. Provider colour lives in the provider mark only.

## Scales

Use these values only. They live as tokens in `kit/theme/contract.ts`; themes change the values,
pages use the names.

- **Type:** 12 (meta: times, counts, captions), 13 (secondary text, table cells), 14 (body, sidebar
  links, row titles), 15 semibold (section titles), 20 semibold (the page's title, `font.size-page`),
  24 semibold tabular (key figures). One thing on a page is the largest: its title, then its key
  figures. Weights 400, 500 for row titles and labels, 600 for titles and figures. Numbers are always
  `tabular-nums`. Use mono only for model IDs, keys, paths and code.
- **Space:** 4, 8, 12, 16, 24, 32, 48. Inside a row 8–12; between rows a hairline, no gap; between
  sections 24 (32 on wide pages); page padding 24 (16 on phones).
- **Depth:** three steps, in light and dark: the window (`color.chrome`), the page (`color.bg`), the card
  (`color.surface`). A card inside a card has a hairline and no fill of its own.
- **Edges:** the page title, section titles and cards share one left edge (`--page-edge`) at every window width; a
  narrower page ends sooner, it is not centred. A page's first content starts 12 px under the header.
- **Colour roles a page uses:** text, muted text, hairline, surface, accent. Plus status (ok, warn,
  danger) only on a status. No gradients, glows or sheens outside the brand mark and plan tiers.
- **Shape:** controls 8, cards 12, dialogs 16; hairline borders, and on a card in light only the
  faintest shadow (`shadow.card`).
- **Widths:** wide pages 1200, reading pages 880, settings 720. Lists use the full card width; text never runs wider
  than 65ch.

## Components

- **Page:** a header (title, actions on the right, Refresh last; the sidebar carries the icon) and sections. A section is a 15 px title and
  its content; a trailing link if the full view lives elsewhere.
- **List:** one card, rows split by hairlines, 44–52 px rows, hover tint, the whole row is the link.
  Identity first (mark, name, plan), facts in fixed columns, actions last. A list that grows by itself
  holds still while it is scrolled: new rows wait behind one “3 new” button. The same thing repeated
  is one row with “×3”, which opens into the single ones.
- **Details of a row:** the address names the row that is open. Opening it adds one step back, moving
  between rows adds none, and Back closes it onto the same filters, rows, scroll and focus at any
  width. Coming back from another page or from Settings finds it still open.
- **Details panel:** one frame for every kind (`kit/pages/detailPane`): what it is, its state in a dot and a word,
  its actions, then small headed sections. On a phone it takes the page's place, filters and charts included,
  with “Back to …” at the top instead of a close button.
- **Finding rows:** the search comes first, then the filters, then sorting and actions at the right end. Picking one of a
  few is always the grey track with the raised choice, with counts where they help; a dashed button adds a filter.
- **Account in use:** “In use” and “Next” come only from requests core reports and its own route answer. When
  core's answer leaves it open, or a service has one account, say neither.
- **Meter:** a 6 px bar filled with what is left, and under it “19% left” and “resets Mon”. The number never
  stands without “left”, nor the time without “resets”. The limit's name is beside the bar on an account's page, above it in a details
  panel, in the column heading in a table, and otherwise before “resets”: “Weekly resets Mon”. Fill is a quiet neutral (`color.chart-success`), so that amber and red are what the eye finds; amber
  under 20 %, red under 5 % (theme tokens `meter.mid-below`, `meter.low-below`); “Not read” over a hatched bar
  when unread. An empty bar only means none left. No pace ticks, segments or legends.
  In a row, a reset or a return is a clock time or a day, “resets Mon”, “back 04:34”, not a countdown.
  Quota shows what the provider reports: never an estimate of when it will run out.
- **Account row:** Check quota shows the age of the reading and asks for just that account’s limits.
  Keep it on the row at every width. Turn off stands beside it and moves into “⋯” on phones.
  The one repair a state calls for is a button with words.
- **Settings:** grouped rows; the label on the left, the control on the right, and under the label one
  plain line on what it changes when the label cannot say it.
- **State words:** an account is Ready (In use, Next), Kept aside, Paused, Limit used up, Turned off, or
  names what it needs from the person. The words come from `kit/states.ts` and `kit/parts/status.ts` on every page.
- **Money:** rounded with `money()`; the exact amount is its tooltip and in a request's details.
- **Which computer:** a tool on a linked computer carries that computer's name after its own, muted.
- **Touch:** controls are at least 36 px high where the pointer is a finger (`kit/ui.css`).
- **Rare tasks:** what people do once a year, such as moving the home, setting model prices or a certificate, or
  need only with another app, stands folded at the end of its page under `Fold`, with a name that says what is inside.
- **Empty and error states:** one line and one action.

## Charts

Charts come from `kit/charts` (`StackedBars`, `Spark`, `Ring`, `Heatmap`, `Flow`); a page never draws its own.
`e2e/specimen/charts.tsx` shows each one.

- **Colour names a thing.** Each provider, tool and computer has one colour everywhere: ask `useColours()`
  for it, by kind and ID. Accounts and models get one for as long as the page is open. A chart shows at most
  eight; the rest is “Other”, in grey. Red and amber stay for problems, on `meter` and `tone` tokens.
- The colours are `color.chart-1` to `color.chart-8`. `tests/chart-colours.test.ts` holds every pair of them
  apart for colour-blind people too, in light and dark. Change one there first.
- Every chart has details on hover and on keyboard focus (arrow keys move between marks), and says the same
  numbers as text: “Show the numbers” opens a table, and a flow lists its links for a screen reader.
- Text is never in a series colour. A swatch beside it carries the colour.
- The previous period is a dashed grey line, never a second colour.
- On the Devices map your home stands in the middle of its computers, each drawn as the machine it is
  (`kit/pages/machine`), with its tools and its health on the machine. A name there wraps and is never cut off.
- On a map, a line in the service's colour carried requests, thicker for more, a thin grey one is only a
  connection, and a moving tool's mark (a dot while names are hidden) is a request running now. With reduced motion the dots stand still.

## Motion

Motion follows Emil Kowalski's rules ([emilkowalski/skills](https://github.com/emilkowalski/skills)):

- No animation on keyboard-started actions or anything seen many times a day (palette, navigation,
  list updates, tab switches).
- Overlays enter with `ease-out` under 200 ms from `scale(0.97)` and opacity, origin at the trigger;
  dialogs stay centred. Exits are faster than entrances.
- Buttons press to `scale(0.97)`. Hover effects only under `(hover: hover) and (pointer: fine)`.
- `prefers-reduced-motion` keeps opacity, drops movement.

## Checking a page

Before calling a page done: look at it at 1440 and 390 wide, light and dark, with the demo, pool and
first-run cores (`ui/README.md`, "A core to look at"); feed it worst-case data (long names, zero, one,
hundreds); tab through it with the keyboard only; and read it top to bottom asking what each element
tells the person that nothing else on the screen already does. Remove what doesn't answer.
