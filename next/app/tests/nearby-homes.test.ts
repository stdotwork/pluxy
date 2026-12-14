import { expect, test } from "bun:test";
import type { TailscaleDiscovery } from "../src/host";
import { nearbyHomes } from "../src/nearbyHomes";

const found = (over: Partial<TailscaleDiscovery> = {}): TailscaleDiscovery => ({
  state: "running",
  message: "2 machines on your tailnet run pluxy.",
  machines: [
    {
      name: "server",
      os: "linux",
      ways: [
        { url: "https://server.tail1234.ts.net", reach: "serve", remote_management: true },
        { url: "http://100.90.1.3:7589", reach: "direct", remote_management: true },
      ],
    },
    {
      name: "attic",
      os: "linux",
      ways: [{ url: "http://100.90.1.9:7589", reach: "direct", remote_management: false }],
    },
    { name: "nowhere", os: "linux", ways: [] },
  ],
  checked: 3,
  online: 3,
  complete: true,
  ...over,
});

test("each pluxy found on the tailnet is offered at its first way, by name", () => {
  expect(nearbyHomes(found())).toEqual([
    { name: "attic", address: "http://100.90.1.9:7589" },
    { name: "server", address: "https://server.tail1234.ts.net" },
  ]);
});

test("nothing is offered while Tailscale is not running", () => {
  expect(nearbyHomes(found({ state: "logged_out" }))).toEqual([]);
});
