import { expect, test } from "bun:test";
import type { NetworkMethod } from "../kit/api/network";
import { reachStep } from "../kit/pages/reachGuide.rules";

const settings = { listen: "0.0.0.0:4321", management_allow_remote: false };
const local: NetworkMethod = {
  id: "local",
  label: "Local network",
  state: "reachable",
  peers: null,
  notes: null,
  detail: { listen: settings.listen },
  addresses: [
    { url: "http://100.77.1.2:4321", kind: "tailnet" },
    { url: "https://public.example", kind: "other" },
    { url: "http://192.168.1.2:4321", kind: "home" },
    { url: "http://[fd00::1]:4321", kind: "home" },
  ],
};
test("opening network access keeps the port, waits for a restart and discards stale addresses", () => {
  const listen = "[::1]:9420";
  expect(reachStep("local", "phone", { ...settings, listen }, { ...local, detail: { listen } })).toEqual({
    kind: "open",
    listen: "0.0.0.0:9420",
  });
  expect(reachStep("local", "phone", { ...settings, listen }, local).kind).toBe("checking");
  expect(reachStep("local", "phone", { ...settings, listen_after_restart: listen }, local).kind).toBe(
    "restart",
  );
});
test("only the phone requires remote management, and the home choice excludes other routes", () => {
  const origins = ["http://192.168.1.2:4321", "http://[fd00::1]:4321"];
  expect(reachStep("local", "computer", settings, local)).toEqual({ kind: "ready", origins });
  expect(reachStep("local", "phone", settings, local)).toEqual({ kind: "manage", origins });
  expect(reachStep("local", "phone", { ...settings, management_allow_remote: true }, local)).toEqual({
    kind: "ready",
    origins,
  });
  expect(reachStep("local", "phone", settings, { ...local, addresses: null }).kind).toBe("blocked");
});
test("only a live Tailscale share with a clean address leads to sign-in", () => {
  const method: NetworkMethod = { ...local, id: "tailscale", state: "running", share: { state: "off" } };
  expect(reachStep("tailscale", "phone", settings, method).kind).toBe("share");
  for (const state of ["stopped", "not_installed", "logged_out"])
    expect(reachStep("tailscale", "phone", settings, { ...method, state }).kind).toBe("blocked");
  const url = "https://a-long-machine-name.example.ts.net";
  const step = (address: string, state: "on" | "trouble" = "on") =>
    reachStep("tailscale", "phone", settings, { ...method, share: { state, url: address } });
  expect(step(url)).toEqual({ kind: "manage", origins: [url] });
  expect(step(url, "trouble").kind).toBe("blocked");
  for (const bad of [
    "http://localhost",
    "https://user@example.com",
    `${url}#sign-in=123`,
    `${url}?key=x`,
    "data:,foo",
    "bad",
  ])
    expect(step(bad).kind).toBe("blocked");
});
