import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { measureContrast } from "./contrast";
import { closeSettings, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();
const appCss = readFileSync(join(import.meta.dirname, "..", "..", "app", "src", "app.css"), "utf8");

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
const APPEARANCES = ["light", "dark"] as const;
const AA = 4.5;
const GRAPHIC = 3;
const PLAN_STEPS = ["500", "200", "api", "100", "80", "50", "30", "20", "10", "3", "free"];
const PLAN_LOOKS = [
  { pick: "Accent", gradients: ["500", "200", "api"] },
  { pick: "Metal", gradients: ["500", "200", "api", "100"] },
  { pick: "Ink", gradients: [] },
];

async function open(page: Page, theme: string, appearance: (typeof APPEARANCES)[number]) {
  await core.mgmt("PUT", "/theme", { id: theme });
  await page.emulateMedia({ colorScheme: appearance });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Home");
}

async function addSamples(page: Page) {
  await page.evaluate((steps) => {
    document.getElementById("look-samples")?.remove();
    const host = document.createElement("div");
    host.id = "look-samples";
    const surface = document.createElement("div");
    surface.className = "card";
    surface.dataset.part = "card";
    for (const step of steps) {
      const pill = document.createElement("span");
      pill.className = "b-pill b-plan";
      pill.dataset.part = "plan-pill";
      pill.dataset.tier = step;
      pill.textContent = `${step} plan`;
      surface.append(pill, " ");
    }
    for (const series of ["1", "2", "3", "4", "5", "6"]) {
      const mark = document.createElement("span");
      mark.className = "provider-mark";
      mark.dataset.part = "provider-mark";
      mark.dataset.initial = "";
      mark.dataset.series = series;
      mark.textContent = "M";
      surface.append(mark, " ");
    }
    for (const tone of ["ok", "warn", "danger"]) {
      const meter = document.createElement("div");
      meter.className = "meter";
      meter.dataset.part = "meter";
      meter.dataset.mode = "left";
      meter.dataset.tone = tone;
      const fill = document.createElement("span");
      fill.style.width = "50%";
      meter.append(fill);
      surface.append(meter);
    }
    const table = document.createElement("table");
    table.className = "table";
    table.innerHTML = "<thead><tr><th>Heading</th></tr></thead><tbody><tr><td>Cell</td></tr></tbody>";
    surface.append(table);
    host.append(surface);
    for (const tone of ["danger", "warn", "ok", "info", "update", "muted"]) {
      const notice = document.createElement("p");
      notice.className = "notice";
      notice.dataset.tone = tone;
      notice.textContent = `${tone} notice`;
      host.append(notice);
    }
    const stale = document.createElement("div");
    stale.className = "home";
    stale.dataset.stale = "";
    stale.innerHTML =
      '<section class="hq-card"><span class="hq-card-name">Serving</span><span class="hq-mini-left">58%</span><span class="hq-provider-count">2 of 3 serving</span></section>';
    host.append(stale);
    const off = document.createElement("div");
    off.className = "home";
    off.innerHTML =
      '<section class="hq-card" data-group="off"><a class="hq-card-head"><span class="hq-card-name">Turned off</span></a></section>';
    host.append(off);
    document.querySelector("main")?.prepend(host);
  }, PLAN_STEPS);
}

function rgbScript() {
  return `
    const ctx = document.createElement("canvas").getContext("2d");
    const rgb = (c) => { ctx.clearRect(0, 0, 1, 1); ctx.fillStyle = "#000"; ctx.fillStyle = c; ctx.fillRect(0, 0, 1, 1); return [...ctx.getImageData(0, 0, 1, 1).data]; };
    const lum = ([r, g, b]) => { const l = (v) => { const s = v / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; }; return 0.2126 * l(r) + 0.7152 * l(g) + 0.0722 * l(b); };
    const ratio = (a, b) => { const [h, o] = [lum(a), lum(b)].sort((x, y) => y - x); return (h + 0.05) / (o + 0.05); };
    const over = (top, below) => { const a = top[3] / 255; return [0, 1, 2].map((i) => top[i] * a + below[i] * (1 - a)).concat(255); };
    const effOpacity = (el) => {
      let o = 1;
      for (let e = el; e; e = e.parentElement) o *= Number.parseFloat(getComputedStyle(e).opacity);
      return o;
    };
    const withOpacity = (c, o) => [c[0], c[1], c[2], c[3] * o];
    // The colour stops of a gradient (computed background-image): its top-level arguments, less the
    // angle or direction and any stop position, each resolved by the browser on a probe.
    const gradientStops = (image) => {
      const open = image.indexOf("(");
      if (!/^(repeating-)?(linear|radial|conic)-gradient\\(/.test(image) || open < 0) return [];
      const args = [];
      let depth = 0, start = open + 1;
      for (let i = start; i < image.length; i++) {
        const c = image[i];
        if (c === "(") depth++;
        else if (c === ")") { if (depth === 0) { args.push(image.slice(start, i)); break; } depth--; }
        else if (c === "," && depth === 0) { args.push(image.slice(start, i)); start = i + 1; }
      }
      const probe = document.createElement("span");
      document.body.append(probe);
      const stops = [];
      for (const arg of args.map((a) => a.trim())) {
        if (/^(to\\s|[-\\d.]+(deg|turn|rad|grad)$)/.test(arg)) continue;
        // A stop position follows the colour at the top level: "color-mix(...) 55%".
        let colour = arg;
        const end = arg.lastIndexOf(")");
        if (end >= 0) colour = arg.slice(0, end + 1);
        else colour = arg.split(/\\s+/)[0];
        probe.style.backgroundColor = "";
        probe.style.backgroundColor = colour;
        if (probe.style.backgroundColor) stops.push(getComputedStyle(probe).backgroundColor);
      }
      probe.remove();
      return stops;
    };
    const bgOf = (el) => {
      const layers = [];
      for (let e = el; e; e = e.parentElement) { const c = rgb(getComputedStyle(e).backgroundColor); if (c[3] > 0) layers.push(c); }
      let b = [255, 255, 255, 255];
      for (const l of layers.reverse()) b = over(l, b);
      return b;
    };
  `;
}

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    const name = `${theme || "pluxy/default"} in ${appearance}`;

    test(`navigation, headings, notices and plain pills are readable: ${name}`, async ({ page }) => {
      await open(page, theme, appearance);
      await addSamples(page);
      const parts = page.locator(
        [
          '[data-part="nav-item"] .nav-label',
          ".status-text b",
          ".status-text span",
          '[data-part="page-title"]',
          "#look-samples .notice",
          "#look-samples thead th",
          '#look-samples .b-plan[data-tier="20"]',
          '#look-samples .b-plan[data-tier="free"]',
          "#look-samples .provider-mark[data-initial]",
          "#look-samples .home[data-stale] .hq-card-name",
          "#look-samples .home[data-stale] .hq-mini-left",
          "#look-samples .home[data-stale] .hq-provider-count",
          '#look-samples .hq-card[data-group="off"] .hq-card-name',
        ].join(", "),
      );
      const measured = await measureContrast(parts);
      const texts = await parts.allTextContents();
      expect(measured.length).toBeGreaterThanOrEqual(16);
      const low = measured
        .map((m, i) => ({ text: texts[i]?.trim().slice(0, 30), ...m }))
        .filter((m) => m.ratio < AA)
        .map((m) => `"${m.text}": ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
      expect(low).toEqual([]);
    });

    test(`plan badges are readable across their whole finish in every look: ${name}`, async ({ page }) => {
      await open(page, theme, appearance);
      const low: string[] = [];
      for (const look of PLAN_LOOKS) {
        await goTo(page, "Appearance");
        const radio = page
          .getByRole("radiogroup", { name: "Look", exact: true })
          .getByRole("radio", { name: look.pick });
        await radio.check();
        await expect(radio).toBeChecked();
        await closeSettings(page);
        await addSamples(page);
        const badges = (await page.evaluate(`(() => {
          ${rgbScript()}
          return [...document.querySelectorAll("#look-samples .b-plan")].map((pill) => {
            const style = getComputedStyle(pill);
            const base = over(rgb(style.backgroundColor), bgOf(pill.parentElement));
            const gradient = style.backgroundImage !== "none";
            const stops = gradientStops(style.backgroundImage);
            const grounds = gradient ? stops.map((stop) => over(rgb(stop), base)) : [base];
            const ratios = grounds.map((ground) => ratio(over(rgb(style.color), ground), ground));
            return { step: pill.dataset.tier, gradient, ratios };
          });
        })()`)) as { step: string; gradient: boolean; ratios: number[] }[];
        expect(badges.map((b) => b.step)).toEqual(PLAN_STEPS);
        expect(badges.filter((b) => b.gradient).map((b) => b.step)).toEqual(look.gradients);
        expect(badges.filter((b) => b.ratios.length < (b.gradient ? 2 : 1))).toEqual([]);
        for (const b of badges) {
          const worst = Math.min(...b.ratios);
          if (worst < AA) low.push(`${look.pick} ${b.step}: ${worst.toFixed(2)}:1`);
        }
      }
      expect(low).toEqual([]);
    });

    test(`a gauge's fill and a badge's dot stand out from what they sit on: ${name}`, async ({ page }) => {
      await open(page, theme, appearance);
      await addSamples(page);
      await page.evaluate(() => {
        const box = document.querySelector("#look-samples .card");
        for (const tone of ["ok", "warn", "danger", "info", "update"]) {
          const badge = document.createElement("span");
          badge.className = "badge";
          badge.dataset.part = "badge";
          badge.dataset.tone = tone;
          badge.textContent = tone;
          box?.append(badge, " ");
        }
        const method = document.createElement("div");
        method.className = "method";
        const flow = document.createElement("div");
        flow.className = "login-flow";
        const wait = document.createElement("p");
        wait.className = "notice";
        wait.dataset.tone = "muted";
        wait.textContent = "Waiting for sign-in…";
        flow.append(wait);
        method.append(flow);
        box?.append(method);
        const offRow = document.createElement("div");
        offRow.className = "account-row";
        offRow.dataset.group = "off";
        offRow.innerHTML =
          '<span class="account-mark"><span class="provider-mark">A</span><span class="group-mark" data-group="off" data-dot=""></span></span>';
        box?.append(offRow);
        const poolBar = document.createElement("div");
        poolBar.className = "pool-bar";
        poolBar.innerHTML =
          '<span class="pool-segment" data-kind="unknown"></span><span class="pool-segment" data-kind="out"></span>';
        box?.append(poolBar);
      });
      const results = await page.evaluate(`(() => {
        ${rgbScript()}
        const out = [];
        const card = document.querySelector("#look-samples .card");
        const ground = bgOf(card);
        for (const meter of document.querySelectorAll("#look-samples .meter")) {
          const track = over(rgb(getComputedStyle(meter).backgroundColor), ground);
          const fill = over(rgb(getComputedStyle(meter.firstElementChild).backgroundColor), track);
          out.push({ what: "gauge " + meter.dataset.tone + " on its track", ratio: ratio(fill, track) });
        }
        for (const badge of document.querySelectorAll("#look-samples .badge")) {
          const dot = over(rgb(getComputedStyle(badge, "::before").backgroundColor), ground);
          out.push({ what: "dot " + badge.dataset.tone + " on the card", ratio: ratio(dot, ground) });
        }
        const wait = document.querySelector('#look-samples .method .login-flow .notice[data-tone="muted"]');
        const flowGround = bgOf(wait.parentElement);
        const waitDot = (label) => {
          const style = getComputedStyle(wait, "::before");
          const c = rgb(style.backgroundColor);
          c[3] = Math.round(c[3] * Number(style.opacity));
          out.push({ what: "waiting dot " + label + " on login-flow", ratio: ratio(over(c, flowGround), flowGround) });
        };
        waitDot("at rest");
        const anim = document.getAnimations().find((a) => a.effect?.target === wait && a.effect?.pseudoElement === "::before");
        if (anim) {
          const dur = Number(anim.effect.getTiming().duration) || 0;
          anim.pause();
          for (const pct of [0, 0.5, 0.7]) {
            anim.currentTime = dur * pct;
            waitDot("at " + Math.round(pct * 100) + "% pulse");
          }
          anim.play();
        }
        const offDot = document.querySelector('#look-samples .account-row[data-group="off"] .group-mark[data-dot]');
        const offDotColor = over(withOpacity(rgb(getComputedStyle(offDot).color), effOpacity(offDot)), ground);
        out.push({ what: "turned-off dot on the row", ratio: ratio(offDotColor, ground) });
        for (const seg of document.querySelectorAll("#look-samples .pool-segment")) {
          const style = getComputedStyle(seg);
          const track = over(rgb(style.backgroundColor), ground);
          const stops = (style.backgroundImage.match(/(?:rgba?|color|oklab|oklch|lab|lch)\\([^()]*\\)/g) ?? [])
            .map(rgb)
            .filter((c) => c[3] > 0);
          const stroke = stops[0] ? over(stops[0], track) : track;
          out.push({ what: "pool hatch " + seg.dataset.kind + " on its track", ratio: ratio(stroke, track) });
        }
        return out;
      })()`);
      const list = results as { what: string; ratio: number }[];
      expect(list).toHaveLength(theme === "pluxy/terminal" ? 12 : 15);
      const low = list.filter((r) => r.ratio < GRAPHIC).map((r) => `${r.what}: ${r.ratio.toFixed(2)}:1`);
      expect(low).toEqual([]);
    });

    test(`Home's quota fills, activity bars and status dots stand out from what they sit on: ${name}`, async ({
      page,
    }) => {
      await open(page, theme, appearance);
      await addSamples(page);
      await page.evaluate(() => {
        const box = document.querySelector("#look-samples .card");
        const host = document.querySelector("#look-samples");
        const track = (parent: Element | null | undefined, kind: string, colour: string) => {
          const bar = document.createElement("span");
          bar.className = "hq-mini-track";
          bar.dataset.sample = kind;
          bar.style.display = "block";
          bar.style.width = "100px";
          bar.style.setProperty("--b-colour", colour);
          const fill = document.createElement("span");
          fill.className = "hq-mini-fill";
          fill.style.width = "50%";
          bar.append(fill);
          parent?.append(bar);
        };
        for (const provider of ["claude", "codex", "gemini", "kimi"])
          track(box, provider, `var(--px-color-provider-${provider}, var(--px-quota-fallback))`);
        track(box, "other", "var(--px-quota-fallback)");
        const stale = document.createElement("div");
        stale.className = "home";
        stale.dataset.stale = "";
        host?.append(stale);
        track(stale, "stale", "var(--px-quota-fallback)");
        const share = document.createElement("span");
        share.className = "ha-share-track";
        share.style.display = "block";
        share.style.width = "100px";
        const shareFill = document.createElement("span");
        shareFill.className = "ha-share-fill";
        shareFill.style.width = "50%";
        share.append(shareFill);
        box?.append(share);
        for (const tone of ["good", "warn", "bad"]) {
          const status = document.createElement("header");
          status.className = "home-status";
          status.dataset.tone = tone;
          const dot = document.createElement("span");
          dot.className = "home-status-dot";
          status.append(dot);
          host?.append(status);
        }
      });
      const results = await page.evaluate(`(() => {
        ${rgbScript()}
        const out = [];
        const shown = (el, under) => over(withOpacity(rgb(getComputedStyle(el).backgroundColor), effOpacity(el)), under);
        for (const track of document.querySelectorAll("#look-samples [data-sample]")) {
          const under = bgOf(track.parentElement);
          const trackColour = shown(track, under);
          const fill = shown(track.firstElementChild, trackColour);
          out.push({ what: "quota fill (" + track.dataset.sample + ") on its track", ratio: ratio(fill, trackColour) });
        }
        const card = document.querySelector("#look-samples .card");
        const shareTrack = document.querySelector("#look-samples .ha-share-track");
        const shareColour = shown(shareTrack, bgOf(card));
        out.push({ what: "activity share fill on its track", ratio: ratio(shown(shareTrack.firstElementChild, shareColour), shareColour) });
        for (const status of document.querySelectorAll("#look-samples .home-status")) {
          const ground = bgOf(status);
          out.push({ what: "status dot " + status.dataset.tone + " on the page", ratio: ratio(shown(status.firstElementChild, ground), ground) });
        }
        return out;
      })()`);
      const list = results as { what: string; ratio: number }[];
      expect(list).toHaveLength(10);
      const low = list.filter((r) => r.ratio < GRAPHIC).map((r) => `${r.what}: ${r.ratio.toFixed(2)}:1`);
      expect(low).toEqual([]);
    });

    test(`the first-launch starting bar clears 3:1 with reduced motion: ${name}`, async ({ page }) => {
      await open(page, theme, appearance);
      await page.emulateMedia({ colorScheme: appearance, reducedMotion: "reduce" });
      await page.waitForFunction(
        () =>
          getComputedStyle(document.documentElement).getPropertyValue("--px-motion-duration-slow").trim() ===
          "0ms",
      );
      await page.evaluate((css) => {
        const sheet = new CSSStyleSheet();
        sheet.replaceSync(css);
        document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
        const card = document.createElement("div");
        card.id = "first-progress-sample";
        card.className = "focus-card";
        card.innerHTML = '<div class="first-progress-bar"><span></span></div>';
        document.querySelector("main")?.prepend(card);
      }, appCss);
      const result = await page.evaluate(`(() => {
        ${rgbScript()}
        const card = document.querySelector("#first-progress-sample");
        const bar = card.querySelector(".first-progress-bar");
        const fill = bar.firstElementChild;
        const ground = bgOf(card);
        const track = over(rgb(getComputedStyle(bar).backgroundColor), ground);
        const style = getComputedStyle(fill);
        const raw = rgb(style.backgroundColor);
        raw[3] = Math.round(raw[3] * Number(style.opacity));
        const painted = over(raw, track);
        return { ratio: ratio(painted, track), animation: style.animationName };
      })()`);
      const { ratio, animation } = result as { ratio: number; animation: string };
      expect(animation).toBe("none");
      expect(ratio).toBeGreaterThanOrEqual(GRAPHIC);
    });

    test(`the Setup rail's marks, including steps not reached yet, and its connectors clear 3:1 against the focused ground: ${name}`, async ({
      page,
    }) => {
      await open(page, theme, appearance);
      await page.evaluate(() => {
        const focus = document.createElement("div");
        focus.id = "rail-sample";
        focus.className = "focus";
        focus.innerHTML =
          '<nav class="setup-rail"><ol><li data-state="done"><button type="button" class="setup-rail-item"><span class="setup-rail-mark"></span>Found</button></li><li data-state="now"><button type="button" class="setup-rail-item"><span class="setup-rail-mark"></span>Install</button></li><li data-state="skipped"><button type="button" class="setup-rail-item"><span class="setup-rail-mark"></span>Accounts</button></li><li data-state="todo"><button type="button" class="setup-rail-item"><span class="setup-rail-mark"></span>Tools</button></li></ol></nav>';
        document.querySelector("main")?.prepend(focus);
      });
      const results = await page.evaluate(`(() => {
        ${rgbScript()}
        const focus = document.querySelector("#rail-sample");
        const ground = bgOf(focus);
        const out = [];
        for (const li of focus.querySelectorAll(".setup-rail li")) {
          const mark = getComputedStyle(li.querySelector(".setup-rail-mark"));
          const paint = li.dataset.state === "done" ? mark.backgroundColor : mark.borderTopColor;
          out.push({ state: li.dataset.state, ratio: ratio(over(rgb(paint), ground), ground) });
          if (li.previousElementSibling) {
            const line = getComputedStyle(li, "::before");
            out.push({ state: "connector before " + li.dataset.state, ratio: ratio(over(rgb(line.backgroundColor), ground), ground) });
          }
        }
        return out;
      })()`);
      const list = results as { state: string; ratio: number }[];
      expect(list.map((r) => r.state)).toEqual([
        "done",
        "now",
        "connector before now",
        "skipped",
        "connector before skipped",
        "todo",
        "connector before todo",
      ]);
      const low = list.filter((r) => r.ratio < GRAPHIC).map((r) => `${r.state}: ${r.ratio.toFixed(2)}:1`);
      expect(low).toEqual([]);
    });

    test(`selected text, switches, inputs and chart series are clear: ${name}`, async ({ page }) => {
      await open(page, theme, appearance);
      await addSamples(page);
      await page.evaluate(() => {
        const box = document.querySelector("#look-samples .card");
        const track = document.createElement("span");
        track.className = "track";
        const input = document.createElement("input");
        input.type = "text";
        input.dataset.slot = "input";
        const words = document.createElement("p");
        words.id = "look-selected";
        words.textContent = "Selected words";
        box?.append(track, input, words);
        for (const n of [1, 2, 3, 4, 5, 6]) {
          const bar = document.createElement("span");
          bar.dataset.series = String(n);
          bar.dataset.probe = "series";
          bar.style.display = "inline-block";
          bar.style.width = "12px";
          bar.style.height = "12px";
          box?.append(bar);
          const onPage = bar.cloneNode() as HTMLElement;
          onPage.dataset.onPage = "";
          document.querySelector("#look-samples")?.append(onPage);
        }
      });
      const results = await page.evaluate(`(() => {
        ${rgbScript()}
        const out = [];
        const card = document.querySelector("#look-samples .card");
        const ground = bgOf(card);
        // Selected text: the ::selection colours over the card.
        const words = document.getElementById("look-selected");
        const sel = getComputedStyle(words, "::selection");
        const selBg = over(rgb(sel.backgroundColor), ground);
        out.push({ what: "selected text", ratio: ratio(over(rgb(sel.color), selBg), selBg), min: 4.5 });
        // An off switch: its track against the card, and its knob against the track.
        const trackEl = card.querySelector(".track");
        const track = over(rgb(getComputedStyle(trackEl).backgroundColor), ground);
        const knob = over(rgb(getComputedStyle(trackEl, "::after").backgroundColor), track);
        out.push({ what: "off switch track on the card", ratio: ratio(track, ground), min: 3 });
        out.push({ what: "off switch knob on its track", ratio: ratio(knob, track), min: 3 });
        // An input's border against the card and against the input's own fill.
        const input = card.querySelector("input");
        const fill = over(rgb(getComputedStyle(input).backgroundColor), ground);
        const edge = over(rgb(getComputedStyle(input).borderTopColor), ground);
        out.push({ what: "input border on the card", ratio: ratio(edge, ground), min: 3, inputs: true });
        out.push({ what: "input border on its fill", ratio: ratio(edge, fill), min: 3, inputs: true });
        // Chart series on a card and on the page.
        for (const bar of document.querySelectorAll('#look-samples [data-probe="series"]')) {
          const under = bgOf(bar.parentElement);
          const colour = over(rgb(getComputedStyle(bar).backgroundColor), under);
          const where = "onPage" in bar.dataset ? "the page" : "the card";
          out.push({ what: "series " + bar.dataset.series + " on " + where, ratio: ratio(colour, under), min: 3 });
        }
        return out;
      })()`);
      const list = results as { what: string; ratio: number; min: number; inputs?: boolean }[];
      expect(list).toHaveLength(17);
      const low = list
        .filter((r) => !(r.inputs && theme !== ""))
        .filter((r) => r.ratio < r.min)
        .map((r) => `${r.what}: ${r.ratio.toFixed(2)}:1`);
      expect(low).toEqual([]);
    });
  }
}
