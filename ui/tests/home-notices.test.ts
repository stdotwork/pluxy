import { expect, test } from "bun:test";
import type { Outage } from "../kit/api/outages";
import type { SetupClient, SetupClientState } from "../kit/api/setup";
import { brokenTools } from "../kit/pages/homeTools";
import { answeredAgain, offline } from "../kit/parts/outages";

const tool = (id: string, state: SetupClientState, more: Partial<SetupClient> = {}): SetupClient => ({
  id,
  name: id,
  installed: true,
  config: `~/.${id}`,
  state,
  connected_by_pluxy: true,
  ...more,
});

test("a tool is broken only when pluxy connected it and its settings no longer work", () => {
  const clients = [
    tool("works", "configured"),
    tool("unreadable", "refused"),
    tool("taken-out", "not-configured"),
    tool("elsewhere", "needs-update"),
    tool("told-already", "needs-update"),
    tool("not-looked-at", "unchecked"),
    tool("never-connected", "refused", { connected_by_pluxy: false }),
    tool("gone", "refused", { installed: false }),
  ];
  expect(brokenTools(clients, new Set(["told-already"])).map((c) => c.id)).toEqual([
    "unreadable",
    "taken-out",
    "elsewhere",
  ]);
});

const outage = (more: Partial<Outage>): Outage => ({
  provider: "pluxy/claude",
  since: "",
  last_failed: "",
  next_try: "",
  accounts: [],
  failed_requests: 1,
  others_work: false,
  ...more,
});

test("no connection and nothing else answering is this computer's network, not the provider", () => {
  expect(offline(outage({ unreached: true }))).toBe(true);
  expect(offline(outage({ unreached: true, others_work: true }))).toBe(false);
  expect(offline(outage({ status: 503 }))).toBe(false);
});

test("only a provider that answered is said to answer again", () => {
  expect(answeredAgain({ provider: "pluxy/claude", over: true, answered: true })).toBe("pluxy/claude");
  expect(answeredAgain({ provider: "pluxy/claude", over: true })).toBeUndefined();
  expect(answeredAgain(undefined)).toBeUndefined();
});
