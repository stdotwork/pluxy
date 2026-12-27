import { describe, expect, test } from "bun:test";
import type { Gate, Package, RegistryPackage } from "../kit/api";
import {
  canDo,
  catalog,
  type Entry,
  entryCan,
  gateCan,
  gateTrust,
  installedTrust,
  isKind,
  kindLabel,
  matches,
  nameOfSource,
  publisherOf,
  purposeGroups,
  purposeLabel,
  purposeOf,
  runsProgram,
  shownOn,
  slotLabel,
  sourceText,
  titleOf,
  trustAbout,
  trustLabel,
  updatesOf,
} from "../kit/extensions/catalog";
import { gate, listed, pkg, registry } from "./extensionsWorld";

const entry = (id: string, more: Partial<Entry> = {}): Entry => ({
  id,
  title: titleOf(id),
  summary: "",
  publisher: publisherOf(id),
  kinds: [],
  slots: [],
  permissions: [],
  categories: [],
  trust: { tier: "unverified" },
  ...more,
});

const find = (entries: Entry[], id: string) => {
  const found = entries.find((e) => e.id === id);
  if (!found) throw new Error(`no entry ${id}`);
  return found;
};

describe("catalog", () => {
  test("a listed extension becomes an entry with its title, kinds, places, permissions and what it offers", () => {
    const reg = registry("official", [
      listed("acme/sunset-themes", {
        title: "Sunset themes",
        summary: "Warm colours.",
        kinds: ["theme", "piece"],
        slots: ["home.card"],
        permissions: ["notify"],
        categories: ["look"],
        releases: [
          {
            version: "3.0.0",
            protocol: [0],
            platforms: ["linux/arm64"],
            runs_here: false,
            why_not: "built for arm64",
          },
          { version: "2.0.0", protocol: [0], platforms: ["linux/amd64"], runs_here: true },
          { version: "1.0.0", protocol: [0], platforms: ["linux/amd64"], runs_here: true },
        ],
      }),
    ]);
    const [e] = catalog([reg], []);
    expect(e).toMatchObject({
      id: "acme/sunset-themes",
      title: "Sunset themes",
      summary: "Warm colours.",
      publisher: "acme",
      kinds: ["theme", "piece"],
      slots: ["home.card"],
      permissions: ["notify"],
      categories: ["look"],
      trust: { tier: "unverified" },
    });
    expect(e?.installed).toBeUndefined();
    expect(e?.offer?.registry).toBe("official");
    expect(e?.offer?.bundled).toBe(false);
    expect(e?.offer?.releases.map((r) => [r.version, r.runsHere, r.whyNot])).toEqual([
      ["3.0.0", false, "built for arm64"],
      ["2.0.0", true, undefined],
      ["1.0.0", true, undefined],
    ]);
    expect(e?.offer?.newest?.version).toBe("2.0.0");
  });

  test("a release that says nothing about this computer runs here unless it was withdrawn", () => {
    const reg = registry("official", [
      listed("acme/a", {
        releases: [
          { version: "2.0.0", protocol: [0], platforms: [], revoked: "unsafe" },
          { version: "1.0.0", protocol: [0], platforms: [] },
        ],
      }),
    ]);
    const [e] = catalog([reg], []);
    expect(e?.offer?.releases.map((r) => [r.version, r.runsHere, r.revoked])).toEqual([
      ["2.0.0", false, "unsafe"],
      ["1.0.0", true, undefined],
    ]);
    expect(e?.offer?.newest?.version).toBe("1.0.0");
  });

  test("the title falls back to the ID's last part, spoken; one kind is read from kind when kinds is empty", () => {
    const reg = registry("official", [
      listed("jo/low-quota_ping", { kind: "listener", kinds: [] }),
      listed("jo/both", { kind: "hook", kinds: ["theme"] }),
    ]);
    const entries = catalog([reg], []);
    expect(find(entries, "jo/low-quota_ping")).toMatchObject({
      title: "Low quota ping",
      kinds: ["listener"],
    });
    expect(find(entries, "jo/both").kinds).toEqual(["theme"]);
  });

  test("the list's tier and signer decide the trust of an offer", () => {
    const entries = catalog(
      [
        registry("bundled", [listed("pluxy/own", { tier: "bundled" })], { bundled: true }),
        registry("official", [listed("pluxy/made", { tier: "verified", signer: "pluxy" })], {
          official: true,
        }),
        registry(
          "partners",
          [listed("acme/vouched", { tier: "verified", signer: "acme-co" }), listed("acme/plain")],
          { signer: "acme-co" },
        ),
        registry("keyed", [listed("jo/keyed")], { key_id: "ed25519:abcd" }),
        registry("none", [listed("jo/none")]),
      ],
      [],
    );
    expect(find(entries, "pluxy/own").trust).toEqual({ tier: "bundled" });
    expect(find(entries, "pluxy/own").offer?.bundled).toBe(true);
    expect(find(entries, "pluxy/made").trust).toEqual({ tier: "verified", signer: "pluxy", official: true });
    expect(find(entries, "acme/vouched").trust).toEqual({
      tier: "verified",
      signer: "acme-co",
      official: undefined,
    });
    expect(find(entries, "acme/plain").trust).toEqual({ tier: "unverified", signedBy: "acme-co" });
    expect(find(entries, "jo/keyed").trust).toEqual({ tier: "unverified", keyId: "ed25519:abcd" });
    expect(find(entries, "jo/none").trust).toEqual({ tier: "unverified" });
  });

  test("the same extension in two lists is one entry: the one that runs here, then the more trusted, wins", () => {
    const blocked: RegistryPackage = listed("acme/x", {
      releases: [{ version: "1.0.0", protocol: [0], platforms: [], runs_here: false }],
      tier: "bundled",
    });
    const runs: RegistryPackage = listed("acme/x");
    const first = catalog([registry("a", [blocked]), registry("b", [runs])], []);
    expect(first).toHaveLength(1);
    expect(first[0]?.offer?.registry).toBe("b");

    const second = catalog(
      [
        registry("loose", [listed("acme/y")]),
        registry("official", [listed("acme/y", { tier: "verified", signer: "pluxy" })], { official: true }),
      ],
      [],
    );
    expect(second[0]?.offer?.registry).toBe("official");
    expect(second[0]?.trust.tier).toBe("verified");

    const kept = catalog(
      [
        registry("official", [listed("acme/y", { tier: "verified", signer: "pluxy" })]),
        registry("loose", [listed("acme/y")]),
      ],
      [],
    );
    expect(kept[0]?.offer?.registry).toBe("official");
  });

  test("a blocked verified listing never replaces the only runnable offer", () => {
    const blocked = registry("partners", [
      listed("acme/x", {
        tier: "verified",
        signer: "acme-co",
        releases: [{ version: "2.0.0", protocol: [0], platforms: ["linux/arm64"], runs_here: false }],
      }),
    ]);
    const runs = registry("community", [listed("acme/x")]);
    for (const lists of [
      [blocked, runs],
      [runs, blocked],
    ]) {
      const [available] = catalog(lists, []);
      expect(available?.offer?.registry).toBe("community");
      expect(available?.trust).toEqual({ tier: "unverified" });
      const [installed] = catalog(lists, [pkg("acme/x", { registry: "partners" })]);
      expect(installed?.offer?.registry).toBe("partners");
      expect(installed?.offer?.newest).toBeUndefined();
    }
  });

  test("an installed extension whose own permissions are unknown keeps the ones its list names", () => {
    const [e] = catalog(
      [registry("community", [listed("jo/ping", { permissions: ["accounts.read", "usage.read"] })])],
      [pkg("jo/ping", { registry: "community", kinds: [], permissions: [] })],
    );
    expect(e?.permissions).toEqual(["accounts.read", "usage.read"]);
    expect(entryCan(e as Entry)).toContain("Sees your accounts' names and e-mail addresses.");
  });

  test("an installed extension is shown as it is installed, with the offer of the list it came from", () => {
    const installed: Package = pkg("acme/sunset-themes", {
      title: "Sunset themes (mine)",
      kinds: ["theme"],
      tier: "verified",
      signer: "acme-co",
      version: "1.0.0",
      registry: "partners",
      reads_prompt: false,
      permissions: ["notify"],
    });
    const entries = catalog(
      [
        registry("official", [
          listed("acme/sunset-themes", { title: "Sunset", slots: ["home.card"], categories: ["look"] }),
        ]),
        registry("partners", [
          listed("acme/sunset-themes", {
            title: "Sunset",
            releases: [{ version: "1.1.0", protocol: [0], platforms: [] }],
          }),
        ]),
      ],
      [installed],
    );
    expect(entries).toHaveLength(1);
    const [e] = entries;
    expect(e?.installed).toBe(installed);
    expect(e?.title).toBe("Sunset themes (mine)");
    expect(e?.trust).toEqual({ tier: "verified", signer: "acme-co" });
    expect(e?.kinds).toEqual(["theme"]);
    expect(e?.permissions).toEqual(["notify"]);
    expect(e?.readsPrompt).toBe(false);
    expect(e?.offer?.registry).toBe("partners");
    expect(e?.offer?.newest?.version).toBe("1.1.0");
    expect(e?.slots).toEqual(["home.card"]);
    expect(e?.categories).toEqual(["look"]);
  });

  test("an installed extension takes what its own record lacks from the list, and needs no list at all", () => {
    const bare = pkg("acme/bare", { registry: "gone" });
    const [withList] = catalog(
      [
        registry("official", [
          listed("acme/bare", {
            title: "Bare one",
            summary: "From the list.",
            kinds: ["hook"],
            permissions: ["usage.read"],
            slots: ["home.card"],
          }),
        ]),
      ],
      [bare],
    );
    expect(withList).toMatchObject({
      title: "Bare one",
      summary: "From the list.",
      kinds: ["hook"],
      permissions: ["usage.read"],
      slots: ["home.card"],
    });
    expect(withList?.offer?.registry).toBe("official");

    const [alone] = catalog([], [bare]);
    expect(alone).toMatchObject({ id: "acme/bare", title: "Bare", kinds: [], permissions: [] });
    expect(alone?.offer).toBeUndefined();
  });

  test("a withdrawn install is untrusted whatever else it says", () => {
    expect(installedTrust(pkg("a/b", { revoked: "leaked keys", tier: "bundled" }))).toEqual({
      tier: "revoked",
      reason: "leaked keys",
    });
    expect(installedTrust(pkg("a/b", { tier: "bundled" }))).toEqual({ tier: "bundled" });
    expect(installedTrust(pkg("a/b", { tier: "verified", signer: "k" }))).toEqual({
      tier: "verified",
      signer: "k",
    });
    expect(installedTrust(pkg("a/b", { tier: "unverified" }))).toEqual({ tier: "unverified" });
    expect(installedTrust(pkg("a/b"))).toEqual({ tier: "unverified" });
  });
});

describe("trust words", () => {
  test("each tier has its label, and who it is verified by only when that is not pluxy's own key", () => {
    expect(trustLabel({ tier: "bundled" })).toBe("Comes with pluxy");
    expect(trustLabel({ tier: "verified" })).toBe("Verified");
    expect(trustLabel({ tier: "verified", signer: "acme-co" })).toBe("Verified by acme-co");
    expect(trustLabel({ tier: "verified", signer: "pluxy", official: true })).toBe("Verified");
    expect(trustLabel({ tier: "unverified", signedBy: "acme-co" })).toBe("Unverified");
    expect(trustLabel({ tier: "revoked", reason: "x" })).toBe("Withdrawn");
  });

  test("each tier explains itself, naming the key where there is one", () => {
    expect(trustAbout({ tier: "bundled" })).toBe(
      "Made by pluxy and shipped with this copy of pluxy, so it is as trusted as pluxy itself.",
    );
    expect(trustAbout({ tier: "verified", signer: "acme-co" })).toBe(
      "The key acme-co, which this pluxy trusts, vouches for it.",
    );
    expect(trustAbout({ tier: "verified", signer: "pluxy", official: true })).toBe(
      "pluxy's own key vouches for it.",
    );
    expect(trustAbout({ tier: "verified" })).toBe("pluxy's own key vouches for it.");
    expect(trustAbout({ tier: "unverified" })).toBe("No one pluxy trusts has checked this extension.");
    expect(trustAbout({ tier: "unverified", signedBy: "acme-co" })).toBe(
      "No one pluxy trusts has checked this extension. Its list is signed by acme-co, a key pluxy trusts, but acme-co does not vouch for this extension.",
    );
    expect(trustAbout({ tier: "unverified", keyId: "ed25519:abcd" })).toBe(
      "No one pluxy trusts has checked this extension. Its list is signed by a key pluxy does not trust (ed25519:abcd).",
    );
    expect(trustAbout({ tier: "unverified" }, "add-on")).toBe("No one pluxy trusts has checked this add-on.");
    expect(trustAbout({ tier: "unverified", signedBy: "acme-co" }, "add-on")).toBe(
      "No one pluxy trusts has checked this add-on. Its list is signed by acme-co, a key pluxy trusts, but acme-co does not vouch for this add-on.",
    );
    expect(trustAbout({ tier: "revoked", reason: "leaked keys" })).toBe(
      "Its publisher withdrew it: leaked keys",
    );
  });

  test("what core's gate says about the key becomes the trust shown", () => {
    expect(gateTrust(gate("a/b", { signed_by: "acme-co" }))).toEqual({
      tier: "unverified",
      signedBy: "acme-co",
    });
    expect(gateTrust(gate("a/b", { key_id: "ed25519:abcd" }))).toEqual({
      tier: "unverified",
      keyId: "ed25519:abcd",
    });
    expect(gateTrust(gate("a/b"))).toEqual({ tier: "unverified" });
  });
});

describe("what it can see and do", () => {
  const PROGRAM = "Runs as its own program on this computer, with your permissions.";
  const AS_YOU =
    "Runs as a program on this computer, as you. It could read your files, including pluxy's keys and every account's sign-in.";
  const verified = { tier: "verified" } as const;

  test("a verified program says it runs with your permissions; an unverified or withdrawn one says it runs as you", () => {
    expect(canDo({ kinds: ["listener"], permissions: [], trust: verified, known: true })).toEqual([
      PROGRAM,
      "Hears what happens in pluxy, such as requests finishing and accounts changing.",
    ]);
    expect(
      canDo({ kinds: ["listener"], permissions: [], trust: { tier: "unverified" }, known: true })[0],
    ).toBe(AS_YOU);
    expect(
      canDo({
        kinds: ["listener"],
        permissions: [],
        trust: { tier: "revoked", reason: "x" },
        known: true,
      })[0],
    ).toBe(AS_YOU);
    expect(canDo({ kinds: ["listener"], permissions: [], trust: { tier: "bundled" }, known: true })[0]).toBe(
      PROGRAM,
    );
  });

  test("cards may come from a program, so a card package keeps the program line", () => {
    expect(runsProgram(["piece"])).toBe(true);
    expect(canDo({ kinds: ["piece"], permissions: [], trust: { tier: "unverified" }, known: true })[0]).toBe(
      AS_YOU,
    );
  });

  test("themes and rules run nothing, so no program line", () => {
    for (const kind of ["theme", "rules"]) {
      expect(runsProgram([kind])).toBe(false);
      expect(
        canDo({ kinds: [kind], permissions: [], trust: { tier: "unverified" }, known: true }),
      ).toHaveLength(1);
    }
    expect(canDo({ kinds: ["theme"], permissions: [], trust: { tier: "unverified" }, known: true })).toEqual([
      "Adds themes. It runs nothing.",
    ]);
    expect(runsProgram([])).toBe(true);
    expect(runsProgram(["theme", "hook"])).toBe(true);
  });

  test("each kind says what it can do, in the order of the kinds", () => {
    const lines = canDo({
      kinds: [
        "client",
        "provider",
        "hook",
        "command",
        "strategy",
        "quota_reader",
        "rules",
        "piece",
        "virtual_model",
      ],
      permissions: [],
      trust: verified,
      known: true,
    });
    expect(lines).toEqual([
      PROGRAM,
      "Connects pluxy to a provider. It gets its own accounts' sign-ins and the requests sent to them.",
      "Reads quota for its own accounts. It gets those accounts' sign-ins.",
      "Chooses which of your accounts goes first. It sees your accounts' plans and quota, not your prompts.",
      "Adds a model that reads your prompts to choose which model answers them.",
      "Changes the text of your requests before they leave this computer.",
      "Reads your requests before they are sent, and can change or stop them.",
      "Adds cards to pluxy's pages.",
      "Adds commands you can run from the command palette or the terminal.",
      "Sets up a coding tool on this computer.",
    ]);
  });

  test("a model that says it does not read prompts is said to choose without reading them", () => {
    const lines = canDo({
      kinds: ["virtual_model"],
      permissions: [],
      trust: verified,
      known: true,
      readsPrompt: false,
    });
    expect(lines).toContain("Adds a model that chooses which model answers, without reading your prompts.");
    expect(lines.join(" ")).not.toContain("reads your prompts");
  });

  test("each permission it asked for is told, and one pluxy has no words for is named", () => {
    const lines = canDo({
      kinds: ["listener"],
      permissions: [
        "accounts.read",
        "quota.read",
        "usage.read",
        "notify",
        "generate",
        "routing.write",
        "config.read",
        "config.write",
        "net.fetch",
      ],
      trust: verified,
      known: true,
    }).slice(2);
    expect(lines).toEqual([
      "Sees your accounts' names and e-mail addresses.",
      "Sees how much quota each account has left.",
      "Sees your usage: which models and accounts your requests used.",
      "Can show you notifications.",
      "Can send its own requests through your accounts, which uses their quota.",
      "Can change how pluxy routes, such as clearing an account's cooldown.",
      "Its page can read its own settings.",
      "Its page can change its own settings.",
      "Asks to net.fetch.",
    ]);
  });

  test("a line is never said twice", () => {
    const lines = canDo({
      kinds: ["listener"],
      permissions: ["notify", "notify"],
      trust: verified,
      known: true,
    });
    expect(new Set(lines).size).toBe(lines.length);
  });

  test("when pluxy cannot see what it adds yet, it says to treat it like any download", () => {
    expect(canDo({ kinds: [], permissions: ["notify"], trust: verified, known: false })).toEqual([
      "pluxy can't see what it adds until it is downloaded. Treat it like any program you download.",
      AS_YOU,
      "Can show you notifications.",
    ]);
  });

  test("an entry is known when it lists kinds or is installed", () => {
    expect(entryCan(entry("a/b"))[0]).toContain("can't see what it adds");
    expect(entryCan(entry("a/b", { kinds: ["theme"] }))).toEqual(["Adds themes. It runs nothing."]);
    expect(entryCan(entry("a/b", { installed: pkg("a/b") }))[0]).toBe(AS_YOU);
  });

  test("the gate's kinds and permissions are told the same way, as unverified", () => {
    const g: Gate = gate("a/b", { kinds: ["hook"], permissions: ["usage.read"] });
    expect(gateCan(g)).toEqual([
      AS_YOU,
      "Reads your requests before they are sent, and can change or stop them.",
      "Sees your usage: which models and accounts your requests used.",
    ]);
    expect(gateCan(gate("a/b", { kinds: undefined, permissions: undefined }))[0]).toContain(
      "can't see what it adds",
    );
  });

  test("the gate and registry listing say whether a virtual model reads prompts", () => {
    const blindGate = gateCan(gate("a/b", { kinds: ["virtual_model"], reads_prompt: false }));
    expect(blindGate).toContain(
      "Adds a model that chooses which model answers, without reading your prompts.",
    );
    expect(blindGate.join(" ")).not.toContain("reads your prompts");

    const readsGate = gateCan(gate("a/b", { kinds: ["virtual_model"], reads_prompt: true }));
    expect(readsGate).toContain("Adds a model that reads your prompts to choose which model answers them.");

    const reads = "Adds a model that reads your prompts to choose which model answers them.";
    expect(gateCan(gate("a/b", { kinds: ["provider"], reads_prompt: true }))).toContain(reads);
    expect(gateCan(gate("a/b", { kinds: undefined, reads_prompt: true }))).toContain(reads);

    const entries = catalog(
      [
        registry("official", [
          listed("a/blind", { kinds: ["virtual_model"], reads_prompt: false }),
          listed("a/reader", { kinds: ["virtual_model"], reads_prompt: true }),
        ]),
      ],
      [],
    );
    expect(entryCan(find(entries, "a/blind"))).toContain(
      "Adds a model that chooses which model answers, without reading your prompts.",
    );
    expect(entryCan(find(entries, "a/reader"))).toContain(
      "Adds a model that reads your prompts to choose which model answers them.",
    );
  });
});

describe("words for kinds, places and sources", () => {
  test("kinds and groups have plain labels, and a kind pluxy has not met is spoken from its name", () => {
    expect(kindLabel("provider")).toBe("Provider");
    expect(kindLabel("virtual_model")).toBe("Model");
    expect(kindLabel("quota_reader")).toBe("Quota reader");
    expect(kindLabel("some_new-kind")).toBe("some new kind");
    expect(purposeLabel("tools")).toBe("Set up coding tools");
    expect(isKind("hook")).toBe(true);
    expect(isKind("services")).toBe(false);
  });

  test("places have labels, and one pluxy has not met is shown as it is", () => {
    expect(slotLabel("home.card")).toBe("Overview");
    expect(slotLabel("slot.palette".slice(5))).toBe("Command palette");
    expect(slotLabel("extension.detail")).toBe("Its details");
    expect(slotLabel("mystery.place")).toBe("mystery.place");
  });

  test("the publisher is the part of the ID before the slash", () => {
    expect(publisherOf("acme/sunset-themes")).toBe("acme");
    expect(publisherOf("loner")).toBe("loner");
    expect(publisherOf("/odd")).toBe("/odd");
  });

  test("a title is the given one, trimmed, or the ID's last part with a capital", () => {
    expect(titleOf("a/b", "  Given  ")).toBe("Given");
    expect(titleOf("a/b", "   ")).toBe("B");
    expect(titleOf("acme/sunset-themes")).toBe("Sunset themes");
    expect(titleOf("acme/")).toBe("acme/");
  });

  test("a source is told in words", () => {
    expect(sourceText(undefined)).toBe("");
    expect(sourceText({ kind: "registry", registry: "official" })).toBe("the official list");
    expect(sourceText({ kind: "registry", registry: "bundled" })).toBe("the list that comes with pluxy");
    expect(sourceText({ kind: "url", url: "https://example.invalid/x.zip" })).toBe(
      "the list at https://example.invalid/x.zip",
    );
    expect(sourceText({ kind: "github", repo: "jo/notes" })).toBe("GitHub jo/notes");
    expect(sourceText({ kind: "github", repo: "jo/notes", tag: "v1.2" })).toBe("GitHub jo/notes@v1.2");
    expect(sourceText({ kind: "git", url: "https://example.invalid/n.git" })).toBe(
      "https://example.invalid/n.git",
    );
    expect(sourceText({ kind: "git", url: "https://example.invalid/n.git", ref: "main" })).toBe(
      "https://example.invalid/n.git#main",
    );
    expect(sourceText({ kind: "folder", path: "/home/you/notes" })).toBe("the folder /home/you/notes");
    expect(sourceText({ kind: "file" })).toBe("a package file");
    expect(sourceText({ kind: "ftp" })).toBe("ftp");
  });

  test("a source with a name of its own is named by its last part, without .git", () => {
    expect(nameOfSource({ kind: "github", repo: "jo/notes" })).toBe("notes");
    expect(nameOfSource({ kind: "git", url: "https://example.invalid/jo/notes.git" })).toBe("notes");
    expect(nameOfSource({ kind: "git", url: "https://example.invalid/jo/notes/" })).toBe("notes");
    expect(nameOfSource({ kind: "folder", path: "/home/you/notes/" })).toBe("notes");
    expect(nameOfSource({ kind: "folder", path: "C:\\Users\\you\\notes" })).toBe("notes");
    expect(nameOfSource({ kind: "file" })).toBe("");
    expect(nameOfSource({ kind: "registry", id: "a/b", registry: "official" })).toBe("");
  });
});

describe("finding and grouping", () => {
  const entries: Entry[] = [
    entry("pluxy/gemini", {
      title: "Gemini",
      summary: "Google models.",
      kinds: ["provider"],
      slots: [],
      trust: { tier: "bundled" },
    }),
    entry("acme/home-clock", {
      title: "Home clock",
      summary: "A clock.",
      kinds: ["piece"],
      slots: ["home.card"],
      categories: ["time"],
    }),
    entry("acme/sunset-themes", {
      title: "Sunset themes",
      kinds: ["theme", "piece"],
      slots: ["home.card", "usage.chart"],
    }),
  ];

  test("a search needs every word, in the title, summary, publisher, ID, kind or category, in any case", () => {
    const ids = (query: string) => entries.filter((e) => matches(e, { query })).map((e) => e.id);
    expect(ids("")).toHaveLength(3);
    expect(ids("   ")).toHaveLength(3);
    expect(ids("GEMINI")).toEqual(["pluxy/gemini"]);
    expect(ids("acme")).toEqual(["acme/home-clock", "acme/sunset-themes"]);
    expect(ids("acme clock")).toEqual(["acme/home-clock"]);
    expect(ids("google")).toEqual(["pluxy/gemini"]);
    expect(ids("provider")).toEqual(["pluxy/gemini"]);
    expect(ids("cards")).toEqual(["acme/home-clock", "acme/sunset-themes"]);
    expect(ids("time")).toEqual(["acme/home-clock"]);
    expect(ids("clock gemini")).toEqual([]);
  });

  test("a purpose and a place narrow it further", () => {
    expect(entries.filter((e) => matches(e, { query: "", purpose: "providers" })).map((e) => e.id)).toEqual([
      "pluxy/gemini",
    ]);
    expect(entries.filter((e) => matches(e, { query: "", slot: "usage.chart" })).map((e) => e.id)).toEqual([
      "acme/sunset-themes",
    ]);
    expect(entries.filter((e) => matches(e, { query: "clock", slot: "usage.chart" }))).toEqual([]);
  });

  test("an extension is grouped by what it does for a person, whatever kinds it is made of", () => {
    const purpose = (more: Partial<Entry>, id = "acme/x") => purposeOf(entry(id, more));
    expect(purpose({ kinds: ["provider", "quota_reader"] })).toBe("providers");
    expect(purpose({ kinds: ["provider"] }, "pluxy/zai-quota")).toBe("quota");
    expect(purpose({ kinds: ["client"] })).toBe("tools");
    expect(purpose({ kinds: ["strategy", "piece"] })).toBe("choose");
    expect(purpose({ kinds: ["rules"] })).toBe("requests");
    expect(purpose({ kinds: ["listener"], permissions: ["quota.read"] })).toBe("quota");
    expect(purpose({ kinds: ["listener"], permissions: ["generate"] })).toBe("jobs");
    expect(purpose({ kinds: ["theme"] })).toBe("look");
    expect(purpose({ kinds: [] })).toBe("other");
  });

  test("where an extension shows is said once per place, with a link to it", () => {
    expect(
      shownOn(
        entry("a/b", { kinds: ["quota_reader"], slots: ["account.detail", "account.glance", "home.card"] }),
      ),
    ).toEqual([
      { how: "on", label: "Accounts", href: "#/accounts" },
      { how: "on", label: "Overview", href: "#/" },
    ]);
    expect(shownOn(entry("a/b", { kinds: ["listener"], slots: [] }))).toEqual([
      { how: "works", label: "Works in the background", href: undefined },
    ]);
  });

  test("a group splits the installed from the on offer, by title, and the offer by trust then title", () => {
    const installed = (id: string, title: string, update?: string) =>
      entry(id, { title, installed: pkg(id, update ? { update } : {}) });
    const all: Entry[] = [
      installed("a/zed", "Zed", "2.0.0"),
      installed("a/able", "Able"),
      installed("a/mid", "Mid", "1.1.0"),
      entry("b/loose", { title: "Aardvark", trust: { tier: "unverified" } }),
      entry("b/own", { title: "Zebra", trust: { tier: "bundled" } }),
      entry("b/vouched", { title: "Mole", trust: { tier: "verified", signer: "k" } }),
      entry("b/loose2", { title: "Badger", trust: { tier: "unverified" } }),
    ];
    expect(updatesOf(all).map((e) => e.id)).toEqual(["a/mid", "a/zed"]);
    const [s] = purposeGroups(all);
    expect(s?.installed.map((e) => e.id)).toEqual(["a/able", "a/mid", "a/zed"]);
    expect(s?.available.map((e) => e.id)).toEqual(["b/own", "b/vouched", "b/loose", "b/loose2"]);
  });

  test("two entries with one title are told apart by ID", () => {
    const [s] = purposeGroups([entry("b/x", { title: "Same" }), entry("a/x", { title: "Same" })]);
    expect(s?.available.map((e) => e.id)).toEqual(["a/x", "b/x"]);
  });
});
