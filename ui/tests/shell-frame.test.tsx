import { afterEach, expect, test } from "bun:test";
import { AppFrame, type PageFrame, type PageWidth, usePageFrame } from "../kit/appFrame";
import { Icon, type IconName } from "../kit/icons";
import { needsYouBadge } from "../kit/shell";
import { type NavLink, Sidebar } from "../kit/sidebar";
import type { ThemeState } from "../kit/theme/state";
import { all, mountIn, restoreDom, settle } from "./fakeDom";
import { attribute, descend, withPart } from "./setupWorld";

afterEach(restoreDom);

const BEFORE_LUCIDE: IconName[] = [
  "home",
  "accounts",
  "activity",
  "tools",
  "settings",
  "copy",
  "check",
  "eye",
  "eyeOff",
  "arrow",
  "needsYou",
  "waiting",
  "serving",
  "off",
  "search",
  "plus",
  "appearance",
  "refresh",
  "chevron",
  "grip",
  "key",
  "devices",
  "computer",
  "usage",
  "extensions",
  "routing",
  "log",
  "file",
  "download",
  "pulse",
  "info",
  "close",
  "updown",
  "share",
  "globe",
];

test("every icon name pages used before the Lucide set still draws, on Lucide's 24 grid", async () => {
  const { root } = await mountIn(
    <div>
      {BEFORE_LUCIDE.map((name) => (
        <Icon key={name} name={name} />
      ))}
    </div>,
  );
  const svgs = all(root, "svg");
  expect(svgs).toHaveLength(BEFORE_LUCIDE.length);
  for (const svg of svgs) {
    expect(attribute(svg, "viewBox")).toBe("0 0 24 24");
    const d = attribute(all(svg, "path")[0] ?? svg, "d") ?? "";
    expect(d).toMatch(/^[Mm]/);
    expect(d.length).toBeGreaterThan(8);
  }
});

const places = (accounts?: NavLink["badge"]): NavLink[] => [
  { id: "home", label: "Home", icon: "home", href: "#/home", current: true },
  { id: "accounts", label: "Accounts", icon: "accounts", href: "#/accounts", badge: accounts },
];

async function sidebar(links: NavLink[]) {
  return mountIn(
    <Sidebar brand="pluxy" places={links} extensions={[]} extensionsLabel="From extensions" icons={false} />,
  );
}

test("a nav badge shows its count beside the link, and the link's name stays the place's name", async () => {
  const { root } = await sidebar(places({ count: 2, tone: "attention", label: "2 accounts need you" }));
  const link = all(root, "a").find((a) => attribute(a, "data-place") === "accounts");
  expect(link?.textContent).toBe("Accounts");
  const badge = withPart(root, "nav-badge");
  expect(badge.map((b) => b.textContent)).toEqual(["2"]);
  expect(attribute(badge[0] ?? root, "data-tone")).toBe("attention");
  expect(attribute(badge[0] ?? root, "aria-hidden")).toBe("true");
  const described = attribute(link ?? root, "aria-describedby");
  const said = descend(root).find((n) => attribute(n, "id") === described);
  expect(said?.textContent).toBe("2 accounts need you");
  expect(attribute(link ?? root, "title")).toContain("2 accounts need you");
});

test("a nav badge past 99 reads 99+, and a count of 0 draws none", async () => {
  const many = await sidebar(places({ count: 120, tone: "quiet", label: "120 waiting" }));
  expect(withPart(many.root, "nav-badge").map((b) => b.textContent)).toEqual(["99+"]);
  restoreDom();
  const none = await sidebar(places({ count: 0, tone: "attention", label: "none" }));
  expect(withPart(none.root, "nav-badge")).toHaveLength(0);
  const link = all(none.root, "a").find((a) => attribute(a, "data-place") === "accounts");
  expect(attribute(link ?? none.root, "aria-describedby")).toBeUndefined();
});

test("the accounts badge counts the accounts that need the person, and shows nothing at 0", () => {
  expect(needsYouBadge(undefined)).toEqual({});
  expect(needsYouBadge(0)).toEqual({});
  expect(needsYouBadge(1).accounts).toEqual({ count: 1, tone: "attention", label: "1 account needs you" });
  expect(needsYouBadge(3).accounts?.label).toBe("3 accounts need you");
});

const themes = {
  resolved: { layout: { nav: "sidebar", tabs: "top" } },
  subscribe: () => () => {},
} as unknown as ThemeState;

function Page(props: { frame?: PageFrame }) {
  usePageFrame(props.frame ?? {});
  return <p>body</p>;
}

async function frame(props: { width?: PageWidth; frame?: PageFrame }) {
  const m = await mountIn(
    <AppFrame
      themes={themes}
      brand="pluxy"
      places={places()}
      extensions={[]}
      extensionsLabel="From extensions"
      head={{
        title: "Accounts",
        icon: "accounts",
        crumbs: [{ label: "Home", href: "#/home", name: "Back to Home" }],
      }}
      page="accounts"
      width={props.width}
    >
      <Page frame={props.frame} />
    </AppFrame>,
  );
  await settle();
  return m;
}

test("the frame centres the page at the width its route asks for, and a page can ask for the full width", async () => {
  const wide = await frame({});
  expect(withPart(wide.root, "content").map((c) => attribute(c, "data-width"))).toEqual(["wide"]);
  restoreDom();
  const reading = await frame({ width: "reading" });
  expect(withPart(reading.root, "content").map((c) => attribute(c, "data-width"))).toEqual(["reading"]);
  restoreDom();
  const full = await frame({ width: "reading", frame: { width: "full" } });
  expect(withPart(full.root, "content").map((c) => attribute(c, "data-width"))).toEqual(["full"]);
});

test("a page puts its freshness and view switch in the header, beside the crumbs back and the title", async () => {
  const m = await frame({
    frame: { freshness: "Updated just now", view: <button type="button">Cards</button> },
  });
  const header = withPart(m.root, "page-header")[0];
  if (!header) throw new Error("no header");
  expect(withPart(header, "freshness").map((f) => f.textContent)).toEqual(["Updated just now"]);
  expect(withPart(header, "header-view").map((v) => v.textContent)).toEqual(["Cards"]);
  const back = all(header, "a").find((a) => attribute(a, "aria-label") === "Back to Home");
  expect(back?.textContent).toBe("Home");
  expect(withPart(header, "page-title").map((t) => t.textContent)).toEqual(["Accounts"]);
});
