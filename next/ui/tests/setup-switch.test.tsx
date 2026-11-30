import { afterEach, beforeEach, expect, test } from "bun:test";
import type { SetupImport, SwitchReport } from "../kit/api";
import { SetupPage } from "../kit/pages/setup";
import { addressWords, panelAt, servesPage } from "../kit/pages/setupImport";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { all, fakeWindow, restoreDom } from "./fakeDom";
import {
  attribute,
  buttonIn,
  type Call,
  flush,
  hasButton,
  IMPORT,
  must,
  press,
  withPart,
  world,
} from "./setupWorld";

const place = { hash: "#/setup" };
const original = Object.getOwnPropertyDescriptor(globalThis, "location");
beforeEach(() => {
  place.hash = "#/setup";
  Object.defineProperty(globalThis, "location", { configurable: true, value: place });
});
afterEach(() => {
  restoreDom();
  if (original) Object.defineProperty(globalThis, "location", original);
  else Reflect.deleteProperty(globalThis, "location");
});

const PAGE = "http://127.0.0.1:8330";

const CPA: SetupImport = { ...IMPORT, address: "127.0.0.1:8317", running: { pid: 4242 } };
const SWITCHED: SetupImport = {
  ...IMPORT,
  address: "127.0.0.1:8317",
  switched: { at: "2026-11-20T10:30:00Z", address: "127.0.0.1:8317", before: "127.0.0.1:8330" },
};

const IMPORTED = {
  dry_run: true,
  brought: [{ what: "auth file", name: "claude-work.json", as: "pluxy/claude account claude-work" }],
  changed: [{ what: "port", why: "listen cannot change while pluxy runs" }],
  not_brought: [{ what: "auth file", name: "qwen-a.json", why: "no extension takes it" }],
  needs: [{ pick: "pluxy/claude", why: "1 account needs it" }],
};

function plan(dry: boolean): SwitchReport {
  const status = dry ? "would" : "done";
  return {
    dry_run: dry,
    done: !dry,
    address: "127.0.0.1:8317",
    import: { ...IMPORTED, dry_run: dry },
    steps: [
      { what: "import", status, detail: "1 brought, 1 set differently, 1 left out" },
      { what: "install pluxy/claude", status, detail: "1 account needs it" },
      { what: "stop CLIProxyAPI", status, detail: "cli-proxy-api (PID 4242)" },
      {
        what: "answer on 127.0.0.1:8317",
        status,
        detail: "where CLIProxyAPI answered, so tools set up for it reach pluxy",
      },
    ],
    advice: ["pluxy stops when this computer restarts. To keep it running, run: pluxy service install"],
  };
}

function backPlan(dry: boolean, address = "127.0.0.1:8330"): SwitchReport {
  const status = dry ? "would" : "done";
  return {
    dry_run: dry,
    done: !dry,
    address,
    steps: [
      { what: "answer on 127.0.0.1:8330 again", status, detail: "and leave 127.0.0.1:8317 to CLIProxyAPI" },
      {
        what: "hand the sign-ins back to CLIProxyAPI",
        status,
        detail: "1 of 1 auth files get the sign-in pluxy renewed since; the rest are as pluxy found them",
      },
      {
        what: "turn off the accounts that share a sign-in with CLIProxyAPI",
        status,
        detail: "claude-work: so pluxy and CLIProxyAPI never renew the same sign-in",
      },
      { what: "start CLIProxyAPI", status, detail: "/usr/bin/cli-proxy-api -config c.yaml in /home/u" },
    ],
    advice: [],
  };
}

type Answer = (
  call: Call,
  dry: boolean,
) => { status: number; body?: unknown; error?: { code: string; message: string } } | undefined;

function switching(found: SetupImport, answer: Answer, more: Parameters<typeof world>[0] = {}) {
  const w = world({
    address: PAGE,
    ...more,
    imports: [found],
    reply: (c) => {
      if (c.path !== "/setup/switch" && c.path !== "/setup/switch/back") return undefined;
      return answer(c, (c.body as { dry_run: boolean }).dry_run);
    },
  });
  return w;
}

const line = (root: Parameters<typeof withPart>[0]) => must(withPart(root, "setup-import")[0]);
const stepRows = (root: Parameters<typeof withPart>[0]) =>
  all(line(root), "li").filter((li) => attribute(li, "data-status") !== undefined);
const stepTexts = (root: Parameters<typeof withPart>[0]) =>
  stepRows(root).map((li) => [attribute(li, "data-status"), li.textContent]);
const sentTo = (w: ReturnType<typeof world>, path: string) =>
  w.sent("POST", path).map((c) => c.body as { dry_run: boolean });

test("a running CLIProxyAPI is named with its address and accounts, and the switch is the first offer", async () => {
  const m = await switching(CPA, () => undefined).mount(<SetupPage />);
  const l = line(m.root);
  expect(attribute(l, "data-state")).toBe("found");
  expect(l.textContent).toContain(
    "CLIProxyAPI is running on this computer at 127.0.0.1:8317, with 3 account files.",
  );
  expect(l.textContent).toContain(
    "Switching brings its accounts, keys and settings into pluxy, stops CLIProxyAPI and has pluxy answer at 127.0.0.1:8317 instead, so tools set up for CLIProxyAPI keep working with no change.",
  );
  expect(l.textContent).toContain("~/.cli-proxy-api/config.yaml");
  const named = all(l, "button").map((b) => [b.textContent, attribute(b, "data-variant")]);
  expect(named).toEqual([
    ["Preview switch", "primary"],
    ["Only import", "quiet"],
  ]);
});

test("a stopped setup, one on every address and one an app runs are each said plainly", async () => {
  const cases: [SetupImport, string, string][] = [
    [
      { ...IMPORT, address: ":8317" },
      "Found a CLIProxyAPI setup on this computer, with 3 account files. It is not running.",
      "has pluxy answer at port 8317 on every network address, where CLIProxyAPI did",
    ],
    [
      { ...CPA, running: { pid: 7, app: "EasyCLIProxyAPI" } },
      "EasyCLIProxyAPI is running CLIProxyAPI on this computer at 127.0.0.1:8317, with 3 account files.",
      "stops CLIProxyAPI",
    ],
    [
      { ...CPA, accounts: 1 },
      "CLIProxyAPI is running on this computer at 127.0.0.1:8317, with 1 account file.",
      "stops CLIProxyAPI",
    ],
  ];
  for (const [found, headline, explain] of cases) {
    const m = await switching(found, () => undefined).mount(<SetupPage />);
    expect(line(m.root).textContent).toContain(headline);
    expect(line(m.root).textContent).toContain(explain);
    restoreDom();
    Object.defineProperty(globalThis, "location", { configurable: true, value: place });
  }
});

test("Preview switch changes nothing, lists the steps in plain words with the import report, and Cancel leaves it", async () => {
  const w = switching(CPA, (_, dry) => ({ status: 200, body: plan(dry) }));
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  expect(w.sent("POST", "/setup/switch")[0]?.body).toEqual({
    config: "~/.cli-proxy-api/config.yaml",
    auth_dir: "~/.cli-proxy-api/auths",
    dry_run: true,
  });
  const l = line(m.root);
  expect(attribute(l, "data-state")).toBe("switch-plan");
  expect(l.textContent).toContain("Switching to pluxy would do this. Nothing has changed yet.");
  expect(stepTexts(m.root).map(([status]) => status)).toEqual(["would", "would", "would", "would"]);
  const [first, second, third, fourth] = stepRows(m.root).map((li) => li.textContent);
  expect(first).toContain("Bring across CLIProxyAPI's accounts, keys and settings");
  expect(first).toContain("Importing would bring across 1, set 1 differently in pluxy and leave out 1.");
  expect(first).not.toContain("1 brought, 1 set differently");
  expect(all(l, "summary").map((s) => s.textContent)).toEqual([
    "Will import (1)",
    "Set differently in pluxy (1)",
    "Left out (1)",
  ]);
  expect(second).toContain("Add Claude");
  expect(second).toContain("1 account needs it");
  expect(third).toContain("Stop CLIProxyAPI");
  expect(third).toContain("cli-proxy-api (PID 4242)");
  expect(fourth).toContain("Answer on 127.0.0.1:8317");
  expect(l.textContent).toContain("pluxy stops when this computer restarts.");
  expect(hasButton(l, "Switch to pluxy")).toBe(true);
  await press(buttonIn(l, "Cancel"));
  expect(attribute(line(m.root), "data-state")).toBe("found");
  expect(sentTo(w, "/setup/switch").map((b) => b.dry_run)).toEqual([true]);
  expect(w.sent("POST", "/setup/import")).toHaveLength(0);
});

test("Switch to pluxy sends the previewed setup, says where pluxy answers, reloads setup, and Close shows the switched line", async () => {
  const w = switching(CPA, (_, dry) => {
    if (!dry) w.state.setup.found.imports = [SWITCHED];
    return { status: 200, body: plan(dry) };
  });
  const m = await w.mount(<SetupPage />);
  const loadsBefore = w.sent("GET", "/setup").length;
  await press(buttonIn(line(m.root), "Preview switch"));
  await press(buttonIn(line(m.root), "Switch to pluxy"));
  const [preview, done] = w.sent("POST", "/setup/switch").map((c) => c.body);
  expect(done).toEqual({ ...(preview as object), dry_run: false });
  const l = line(m.root);
  expect(attribute(l, "data-state")).toBe("switch-result");
  expect(l.textContent).toContain(
    "Switched. pluxy answers at 127.0.0.1:8317, so tools set up for CLIProxyAPI now reach pluxy with no change.",
  );
  expect(stepTexts(m.root).map(([status]) => status)).toEqual(["done", "done", "done", "done"]);
  expect(stepRows(m.root)[0]?.textContent).toContain(
    "Brought across 1, set 1 differently in pluxy and left out 1.",
  );
  expect(all(l, "summary")[0]?.textContent).toBe("Imported (1)");
  expect(w.sent("GET", "/setup").length).toBeGreaterThan(loadsBefore);
  expect(w.changed.times).toBe(1);
  await press(buttonIn(l, "Close"));
  expect(attribute(line(m.root), "data-state")).toBe("switched");
  expect(line(m.root).textContent).toContain("pluxy answers at 127.0.0.1:8317 in CLIProxyAPI's place, since");
  expect(hasButton(line(m.root), "Switch back")).toBe(true);
  expect(hasButton(line(m.root), "Only import")).toBe(false);
  expect(hasButton(line(m.root), "Import again")).toBe(false);
});

test("a failed switch names the step, says CLIProxyAPI was started again and that the import stays, and offers Try again", async () => {
  const failed: SwitchReport = {
    ...plan(false),
    done: false,
    steps: [
      { what: "import", status: "done", detail: "1 brought, 1 set differently, 1 left out" },
      { what: "stop CLIProxyAPI", status: "done", detail: "cli-proxy-api (PID 4242)" },
      {
        what: "answer on 127.0.0.1:8317",
        status: "failed",
        detail: "taking 127.0.0.1:8317: address already in use",
      },
      { what: "start CLIProxyAPI again", status: "undone", detail: "/usr/bin/cli-proxy-api in /home/u" },
    ],
    advice: [],
  };
  const w = switching(CPA, (_, dry) => ({ status: 200, body: dry ? plan(true) : failed }));
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  await press(buttonIn(line(m.root), "Switch to pluxy"));
  const l = line(m.root);
  expect(attribute(l, "data-state")).toBe("switch-failed");
  expect(l.textContent).toContain("The switch did not finish: “Answer on 127.0.0.1:8317” failed.");
  expect(l.textContent).toContain("taking 127.0.0.1:8317: address already in use");
  expect(l.textContent).toContain("CLIProxyAPI was started again, so tools reach it as before.");
  expect(l.textContent).toContain("The accounts and settings it brought across stay in pluxy.");
  expect(l.textContent).not.toContain("Switched.");
  expect(stepTexts(m.root)[2]?.[1]).toContain("Failed");
  expect(stepTexts(m.root)[3]?.[1]).toContain("Put back");
  await press(buttonIn(l, "Try again"));
  expect(sentTo(w, "/setup/switch").map((b) => b.dry_run)).toEqual([true, false, true]);
  expect(attribute(line(m.root), "data-state")).toBe("switch-plan");
});

test("a failed restart after a failed switch tells the person to start CLIProxyAPI", async () => {
  const failed: SwitchReport = {
    ...plan(false),
    done: false,
    steps: [
      { what: "stop CLIProxyAPI", status: "done", detail: "cli-proxy-api (PID 4242)" },
      { what: "answer on 127.0.0.1:8317", status: "failed", detail: "pluxy does not answer" },
      { what: "start CLIProxyAPI again", status: "failed", detail: "exec: no such file." },
    ],
  };
  const w = switching(CPA, (_, dry) => ({ status: 200, body: dry ? plan(true) : failed }));
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  await press(buttonIn(line(m.root), "Switch to pluxy"));
  expect(line(m.root).textContent).toContain(
    "pluxy could not start CLIProxyAPI again: exec: no such file. Start it yourself so tools reach it.",
  );
  expect(line(m.root).textContent).not.toContain("stay in pluxy");
});

test("a refusal shows core's own words, and Check again looks at the computer again before previewing", async () => {
  const message =
    "CLIProxyAPI runs as the system service cliproxyapi.service, which only an administrator can stop: run sudo systemctl disable --now cliproxyapi.service, then switch again";
  let fixed = false;
  const w = switching(CPA, (_, dry) =>
    fixed ? { status: 200, body: plan(dry) } : { status: 409, error: { code: "conflict", message } },
  );
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  const l = line(m.root);
  expect(attribute(l, "data-state")).toBe("switch-refused");
  expect(all(l, "p").find((p) => attribute(p, "role") === "alert")?.textContent).toBe(
    `${message}. Nothing changed.`,
  );
  fixed = true;
  const scans = w.sent("POST", "/setup/scan").length;
  await press(buttonIn(l, "Check again"));
  expect(w.sent("POST", "/setup/scan").length).toBe(scans + 1);
  expect(attribute(line(m.root), "data-state")).toBe("switch-plan");
  expect(sentTo(w, "/setup/switch").map((b) => b.dry_run)).toEqual([true, true]);
});

test("a refusal to an already switched setup is cleared once Check again finds it switched", async () => {
  const w = switching(CPA, () => {
    w.state.setup.found.imports = [SWITCHED];
    return {
      status: 409,
      error: {
        code: "conflict",
        message: "pluxy already took over the CLIProxyAPI setup c.yaml on 127.0.0.1:8317; switch back first",
      },
    };
  });
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  expect(line(m.root).textContent).toContain(
    "pluxy already took over the CLIProxyAPI setup c.yaml on 127.0.0.1:8317; switch back first. Nothing changed.",
  );
  await press(buttonIn(line(m.root), "Check again"));
  expect(attribute(line(m.root), "data-state")).toBe("switched");
});

test("an older core without the switch says so and leaves Only import", async () => {
  const w = switching(CPA, () => ({ status: 404, error: { code: "not_found", message: "no such call" } }));
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  expect(line(m.root).textContent).toContain(
    "This pluxy is too old to switch from here. Only import still works.",
  );
  expect(hasButton(line(m.root), "Check again")).toBe(false);
  await press(buttonIn(line(m.root), "Cancel"));
  expect(hasButton(line(m.root), "Only import")).toBe(true);
});

test("a lost reply to Switch to pluxy says it is not known whether it ran, and Refresh shows what core has", async () => {
  const w = switching(CPA, (_, dry) => {
    if (dry) return { status: 200, body: plan(true) };
    w.state.setup.found.imports = [SWITCHED];
    return { status: 0 };
  });
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  await press(buttonIn(line(m.root), "Switch to pluxy"));
  expect(line(m.root).textContent).toContain(
    "pluxy did not answer, so it is not known whether the switch ran. Press Refresh to see.",
  );
  await press(buttonIn(line(m.root), "Refresh"));
  expect(attribute(line(m.root), "data-state")).toBe("switched");
});

test("an open preview stays through a scan that finds nothing new, and is cleared when CLIProxyAPI stops", async () => {
  let scans = 0;
  const w = world({
    address: PAGE,
    imports: [CPA],
    reply: (c) => {
      if (c.path === "/setup/scan") {
        scans++;
        w.state.setup.scanned_at = `2026-11-20T10:0${scans}:00Z`;
        return { status: 200, body: structuredClone(w.state.setup) };
      }
      if (c.path === "/setup/switch") return { status: 200, body: plan(true) };
      return undefined;
    },
  });
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Preview switch"));
  fakeWindow().dispatch("focus");
  await flush();
  expect(attribute(line(m.root), "data-state")).toBe("switch-plan");
  w.state.setup.found.imports = [{ ...CPA, running: undefined }];
  fakeWindow().dispatch("focus");
  await flush();
  expect(attribute(line(m.root), "data-state")).toBe("switch-dropped");
  expect(line(m.root).textContent).toContain(
    "Something changed on this computer, so the preview was cleared. Preview again before switching.",
  );
  expect(hasButton(line(m.root), "Switch to pluxy")).toBe(false);
});

test("Only import previews the import, warns that a running CLIProxyAPI and pluxy sign each other out, and sends no switch", async () => {
  const w = switching(CPA, () => undefined);
  const m = await w.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Only import"));
  expect(sentTo(w, "/setup/import").map((b) => b.dry_run)).toEqual([true]);
  expect(line(m.root).textContent).toContain(
    "Only importing leaves CLIProxyAPI running. Where both use the same sign-in, both renew it, and one signs the other out.",
  );
  expect(hasButton(line(m.root), "Import now")).toBe(true);
  expect(hasButton(line(m.root), "Preview switch")).toBe(false);
  await press(buttonIn(line(m.root), "Cancel"));
  expect(hasButton(line(m.root), "Preview switch")).toBe(true);
  expect(w.sent("POST", "/setup/switch")).toHaveLength(0);
});

test("after an earlier import, the line says so and still offers the switch, with Import again beside it", async () => {
  const m = await switching(
    { ...CPA, last_import: { at: "2026-11-20T10:30:00Z", brought: 1, changed: 1, not_brought: 1 } },
    () => undefined,
  ).mount(<SetupPage />);
  const l = line(m.root);
  expect(attribute(l, "data-state")).toBe("imported");
  expect(l.textContent).toContain("Imported a CLIProxyAPI setup");
  expect(l.textContent).toContain("CLIProxyAPI still runs at 127.0.0.1:8317.");
  expect(all(l, "button").map((b) => b.textContent)).toEqual(["Preview switch", "Import again"]);
});

test("Switch back asks first with the steps it would take, then says where pluxy answers", async () => {
  const w = switching(SWITCHED, (_, dry) => {
    if (!dry) w.state.setup.found.imports = [{ ...SWITCHED, switched: undefined }];
    return { status: 200, body: backPlan(dry) };
  });
  const m = await w.mount(<SetupPage />);
  expect(line(m.root).textContent).toContain(
    "Tools set up for CLIProxyAPI reach pluxy there. Switching back gives the address and the sign-ins back to CLIProxyAPI.",
  );
  await press(buttonIn(line(m.root), "Switch back"));
  expect(sentTo(w, "/setup/switch/back")).toEqual([{ dry_run: true }]);
  const l = line(m.root);
  expect(attribute(l, "data-state")).toBe("back-plan");
  expect(l.textContent).toContain("Switching back would do this. Nothing has changed yet.");
  expect(stepRows(m.root).map((li) => li.textContent.split("and leave")[0])).toContain(
    "Answer on 127.0.0.1:8330 again",
  );
  expect(l.textContent).toContain("Turn off the accounts that share a sign-in with CLIProxyAPI");
  expect(l.textContent).not.toContain("This page is open at");
  await press(buttonIn(l, "Switch back now"));
  expect(sentTo(w, "/setup/switch/back")).toEqual([{ dry_run: true }, { dry_run: false }]);
  expect(attribute(line(m.root), "data-state")).toBe("back-result");
  expect(line(m.root).textContent).toContain(
    "Switched back. pluxy answers at 127.0.0.1:8330, and 127.0.0.1:8317 is CLIProxyAPI's again.",
  );
  await press(buttonIn(line(m.root), "Close"));
  expect(attribute(line(m.root), "data-state")).toBe("found");
});

test("a page open at CLIProxyAPI's address is told before and after switching back where pluxy answers, as a link", async () => {
  const lost = switching(
    SWITCHED,
    (_, dry) => (dry ? { status: 200, body: backPlan(true) } : { status: 0 }),
    {
      address: "http://127.0.0.1:8317",
    },
  );
  const m = await lost.mount(<SetupPage />);
  await press(buttonIn(line(m.root), "Switch back"));
  expect(line(m.root).textContent).toContain(
    "This page is open at 127.0.0.1:8317. Once pluxy leaves it, open pluxy at http://127.0.0.1:8330/panel/.",
  );
  await press(buttonIn(line(m.root), "Switch back now"));
  const l = line(m.root);
  expect(l.textContent).toContain(
    "pluxy no longer answers at this page's address: switching back gave 127.0.0.1:8317 to CLIProxyAPI. Open pluxy at http://127.0.0.1:8330/panel/.",
  );
  expect(all(l, "a").map((a) => attribute(a, "href"))).toEqual(["http://127.0.0.1:8330/panel/"]);
  expect(l.textContent).not.toContain("not known");
  restoreDom();
  Object.defineProperty(globalThis, "location", { configurable: true, value: place });

  const moved = switching(SWITCHED, (_, dry) => ({ status: 200, body: backPlan(dry, "127.0.0.1:40001") }), {
    address: "http://localhost:8317",
  });
  const n = await moved.mount(<SetupPage />);
  await press(buttonIn(line(n.root), "Switch back"));
  await press(buttonIn(line(n.root), "Switch back now"));
  expect(line(n.root).textContent).toContain(
    "This page was open at 127.0.0.1:8317, where pluxy no longer answers. Open pluxy at http://127.0.0.1:40001/panel/.",
  );
});

test("with privacy on, the account names in the steps are masked", async () => {
  const w = switching(SWITCHED, () => ({ status: 200, body: backPlan(true) }));
  const m = await w.mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <SetupPage />
    </PrivacyContext.Provider>,
  );
  await press(buttonIn(line(m.root), "Switch back"));
  expect(line(m.root).textContent).toContain("Turn off the accounts that share a sign-in with CLIProxyAPI");
  expect(line(m.root).textContent).not.toContain("claude-work");
});

test("addresses read as people say them, and the page link follows the page's own scheme and host", () => {
  expect(addressWords(":8317")).toBe("port 8317 on every network address");
  expect(addressWords("0.0.0.0:8317")).toBe("port 8317 on every network address");
  expect(addressWords("127.0.0.1:8317")).toBe("127.0.0.1:8317");
  expect(addressWords("127.0.0.1:0")).toBe("the address it used before");
  expect(servesPage("http://localhost:8317", "127.0.0.1:8317")).toBe(true);
  expect(servesPage("http://192.168.1.4:8317", ":8317")).toBe(true);
  expect(servesPage("http://127.0.0.1:8330", "127.0.0.1:8317")).toBe(false);
  expect(servesPage("http://192.168.1.4:8317", "127.0.0.1:8317")).toBe(false);
  expect(panelAt("https://box.lan:8317", ":8330")).toBe("https://box.lan:8330/panel/");
  expect(panelAt("http://127.0.0.1:8317", "[::1]:8330")).toBe("http://[::1]:8330/panel/");
  expect(panelAt("http://127.0.0.1:8317", "127.0.0.1:0")).toBeUndefined();
});
