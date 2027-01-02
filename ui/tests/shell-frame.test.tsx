import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { AppFrame, type PageFrame, type PageWidth, usePageFrame } from "../kit/appFrame";
import { homeLinkStatus, homePanel } from "../kit/homeLink";
import { Icon, type IconName } from "../kit/icons";
import { askingBadge, needsYouBadge } from "../kit/shell";
import { type CoreStatus, type NavLink, Sidebar, type Switcher } from "../kit/sidebar";
import type { ThemeState } from "../kit/theme/state";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";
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
  expect(needsYouBadge(1).accounts).toEqual({ count: 1, tone: "attention", label: "1 thing needs you" });
  expect(needsYouBadge(3).accounts?.label).toBe("3 things need you");
  expect(askingBadge(0)).toEqual({});
  expect(askingBadge(1).devices?.label).toBe("1 computer wants to link");
});

const themes = {
  resolved: { layout: { nav: "sidebar", tabs: "top" } },
  subscribe: () => () => {},
} as unknown as ThemeState;

function Page(props: { frame?: PageFrame }) {
  usePageFrame(props.frame ?? {});
  return <p>body</p>;
}

async function frame(props: {
  width?: PageWidth;
  frame?: PageFrame;
  link?: CoreStatus;
  status?: CoreStatus;
  page?: string;
}) {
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
      page={props.page ?? "accounts"}
      link={props.link}
      status={props.status}
      width={props.width}
    >
      <Page frame={props.frame} />
    </AppFrame>,
  );
  await settle();
  return m;
}

test("a phone links to home trouble without disclosing names or duplicating the page warning", async () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, "matchMedia");
  Object.defineProperty(globalThis, "matchMedia", {
    configurable: true,
    value: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }),
  });
  try {
    const link = homeLinkStatus({
      state: "linked",
      core_id: "c".repeat(32),
      name: "laptop",
      home: { core_id: "b".repeat(32), name: "studio", address: "http://192.168.1.20" },
      connection: "offline",
    });
    const accounts = await frame({ link });
    const problem = all(accounts.root, "a").find((a) => a.textContent.includes("Home offline"));
    expect(problem?.textContent).toContain("sign-ins");
    expect(problem?.textContent).toContain("Devices");
    expect(attribute(problem ?? accounts.root, "href")).toBe("#/devices");
    expect(accounts.text()).not.toContain("studio");
    expect(accounts.text()).not.toContain("192.168");
    await accounts.unmount();
    for (const page of ["home", "devices"]) {
      const m = await frame({ link, page });
      expect(m.text()).not.toContain("Home offline");
      await m.unmount();
    }
    const stale = await frame({ link, status: { state: "down", word: "Not answering", where: "Here" } });
    expect(stale.text()).not.toContain("Home offline");
    await stale.unmount();
    const online = await frame({ link: linked });
    expect(online.text()).not.toContain("Home offline");
  } finally {
    if (original) Object.defineProperty(globalThis, "matchMedia", original);
    else Reflect.deleteProperty(globalThis, "matchMedia");
  }
});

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

test("a page puts its view switch in the header, beside the crumbs back and the title", async () => {
  const m = await frame({
    frame: { view: <button type="button">Cards</button> },
  });
  const header = withPart(m.root, "page-header")[0];
  if (!header) throw new Error("no header");
  expect(withPart(header, "freshness")).toEqual([]);
  expect(withPart(header, "header-view").map((v) => v.textContent)).toEqual(["Cards"]);
  const back = all(header, "a").find((a) => attribute(a, "aria-label") === "Back to Home");
  expect(back?.textContent).toBe("Home");
  expect(withPart(header, "page-title").map((t) => t.textContent)).toEqual(["Accounts"]);
});

const linked: CoreStatus = {
  state: "running",
  word: "Device of server",
  where: "Online",
  href: "#/devices",
  home: { id: "b".repeat(32), name: "server", panel: "http://192.168.1.20:7589/panel/" },
};

async function linkedSidebar(link?: CoreStatus, switcher?: Switcher) {
  return mountIn(
    <Sidebar
      brand="pluxy"
      places={places()}
      extensions={[]}
      extensionsLabel="From extensions"
      icons={false}
      link={link}
      switcher={switcher}
    />,
  );
}

const click = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};

test("a linked device's sidebar says it shows This device, and its menu offers its home's panel", async () => {
  const { root } = await linkedSidebar(linked);
  const [view] = withPart(root, "view-switch");
  expect(view).toBeDefined();
  const button = view as FakeNode;
  expect(button.localName).toBe("button");
  expect(button.textContent).toBe("This device");
  expect(attribute(button, "aria-label")).toBe("Showing This device. Change");
  expect(attribute(button, "aria-haspopup")).toBe("dialog");
  expect(attribute(button, "aria-expanded")).toBe("false");
  expect(withPart(root, "view-menu")).toHaveLength(0);

  await click(button);
  expect(attribute(button, "aria-expanded")).toBe("true");
  const dialog = withPart(root, "popover")[0] as FakeNode;
  expect(attribute(dialog, "aria-label")).toBe("Views");
  const menu = withPart(dialog, "view-menu")[0] as FakeNode;
  const here = descend(menu).find((n) => attribute(n, "aria-current") === "true");
  expect(here?.textContent).toBe("This device");
  const home = withPart(menu, "view-home")[0] as FakeNode;
  expect(home.localName).toBe("a");
  expect(home.textContent).toBe("Your home, server");
  expect(attribute(home, "href")).toBe("http://192.168.1.20:7589/panel/");

  await click(button);
  expect(withPart(root, "view-menu")).toHaveLength(0);
});

test("Escape closes the view menu and puts focus back on the switch", async () => {
  const m = await linkedSidebar(linked);
  const button = withPart(m.root, "view-switch")[0] as FakeNode;
  await click(button);
  expect(withPart(m.root, "view-menu")).toHaveLength(1);
  await act(async () => {
    m.document.dispatch("keydown", Object.assign(new Event("keydown"), { key: "Escape" }));
  });
  await settle();
  expect(withPart(m.root, "view-menu")).toHaveLength(0);
  expect(attribute(button, "aria-expanded")).toBe("false");
  expect(m.document.activeElement).toBe(button);
});

test("there is no view switch without a home panel to go to, and the desktop app's own switcher, handed the link, takes its place", async () => {
  const alone = await linkedSidebar();
  expect(withPart(alone.root, "view-switch")).toHaveLength(0);
  expect(
    attribute(withPart(alone.root, "brand")[0]?.parentNode as FakeNode, "data-switcher"),
  ).toBeUndefined();
  restoreDom();
  const waiting = await linkedSidebar({ ...linked, home: undefined });
  expect(withPart(waiting.root, "view-switch")).toHaveLength(0);
  restoreDom();
  const handed: (CoreStatus | undefined)[] = [];
  const app = await linkedSidebar(linked, (link) => {
    handed.push(link);
    return <button type="button" data-part="app-switcher" />;
  });
  expect(withPart(app.root, "view-switch")).toHaveLength(0);
  expect(withPart(app.root, "app-switcher")).toHaveLength(1);
  expect(handed.at(-1)).toBe(linked);
  restoreDom();
  const shown = await linkedSidebar(linked);
  expect(attribute(withPart(shown.root, "brand")[0]?.parentNode as FakeNode, "data-switcher")).toBe("");
});

test("a home's panel address is its address with /panel/, with http:// added when it has no scheme", () => {
  expect(homePanel("192.168.1.20:7589")).toBe("http://192.168.1.20:7589/panel/");
  expect(homePanel("https://home.example:7589/")).toBe("https://home.example:7589/panel/");
  expect(homePanel("HTTP://box:8330//")).toBe("HTTP://box:8330/panel/");
});
