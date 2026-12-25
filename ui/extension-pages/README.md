# extension-pages

`pluxy-page.js` is the browser module an extension's page loads to talk to the panel and the desktop
app over the extension page channel. The host side of the channel is `../kit/extensions/channel.ts`,
with `../kit/extensions/page.tsx` and `site.ts`; core serves the pages from `../../internal/pages`.

`connect()` applies the panel's theme and adds default styles for the page, its headings, controls,
tables, code, fieldsets, status lines and tabular numbers, in the kit's sizes and radii. The page's
background stays transparent, so it sits on the panel's own surface. The defaults are in a
`pluxy-page-defaults` cascade layer, so an extension's unlayered stylesheet wins.
`connect({ applyTheme: false })` leaves styling to the page; the theme is still on the returned page
object and in its `theme` event.

The page uses the theme's body font, which falls back to the system UI font. The kit's Inter font
cannot load there: its file is served with the panel, and the page's content policy allows fonts only
from the extension's own folder.

From `ui/`:

```bash
bun test tests/extensions.test.ts
```
