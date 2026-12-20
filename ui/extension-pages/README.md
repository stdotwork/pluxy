# extension-pages

Holds `pluxy-page.js`, the browser module an extension's page loads to connect to the panel and the
desktop app over the extension page message channel. The host side of that channel is
`../kit/extensions/channel.ts`, with `../kit/extensions/page.tsx` and `site.ts`; core serves the pages
from `../../internal/pages`.

`connect()` applies the panel's theme and adds default styles for the page, its headings, controls and
tables, code, fieldsets, status lines and tabular numbers, in the kit's sizes and radii. The page's
background stays transparent, so it sits on the panel's own surface. The defaults
sit in a `pluxy-page-defaults` layer, so an extension's unlayered stylesheet wins. Pass
`connect({ applyTheme: false })` to manage styling yourself. The theme is still available on the
returned page object and through its `theme` event.

The kit's Inter font cannot load in the page: its file is served with the panel, and the page's
content policy only allows fonts from the extension's own folder. The page uses the theme's body
font, which falls back to the system UI font.

From `ui/`:

```bash
bun test tests/extensions.test.ts
```
