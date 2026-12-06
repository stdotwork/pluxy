import { expect, test } from "bun:test";
import type { CoreSettings, SettingsChange } from "../kit/api/settings";
import type { Reply } from "../kit/host";
import { changeSettingGuarded, settingsAfterSave } from "../kit/pages/settingsWrite.rules";

const ELSEWHERE = "changed elsewhere";
const WORDS = { changedElsewhere: ELSEWHERE };

function fakeCore(start: { strategy: string; affinity: boolean }) {
  let state = { ...start, hash: "sha256:1" };
  const sent: SettingsChange[] = [];
  const view = () =>
    ({
      hash: state.hash,
      routing: { strategy: state.strategy, "session-affinity": state.affinity },
    }) as unknown as CoreSettings;
  const bump = () => {
    state = { ...state, hash: `sha256:${Number(state.hash.slice(7)) + 1}` };
  };
  return {
    sent,
    view,
    otherWriter(change: Partial<typeof start>) {
      state = { ...state, ...change };
      bump();
    },
    api: {
      coreSettings: async (): Promise<Reply<CoreSettings>> => ({ status: 200, body: view() }),
      changeCoreSettings: async (change: SettingsChange): Promise<Reply<CoreSettings>> => {
        sent.push(change);
        if (change.base_hash && change.base_hash !== state.hash) {
          return { status: 409, error: { code: "conflict", message: "the config file changed" } };
        }
        const routing = (change as { routing?: { strategy?: string; "session-affinity"?: boolean } }).routing;
        if (routing?.strategy !== undefined) state.strategy = routing.strategy;
        if (routing?.["session-affinity"] !== undefined) state.affinity = routing["session-affinity"];
        bump();
        return { status: 200, body: view() };
      },
    },
  };
}

test("a save sends the version of the settings it was made from", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const seen = core.view();
  const { reply } = await changeSettingGuarded(core.api, seen, "routing.strategy", "fill-first", WORDS);
  expect(reply.status).toBe(200);
  expect(core.sent).toEqual([
    { routing: { strategy: "fill-first" }, base_hash: "sha256:1" } as SettingsChange,
  ]);
});

test("a stale save of the same setting is refused and brings the other writer's value", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const seen = core.view();
  core.otherWriter({ strategy: "fill-first" });
  const { reply, fresh } = await changeSettingGuarded(
    core.api,
    seen,
    "routing.strategy",
    "sequential",
    WORDS,
  );
  expect(reply).toEqual({ status: 409, error: { code: "conflict", message: ELSEWHERE } });
  expect(fresh?.routing).toMatchObject({ strategy: "fill-first" });
  expect(core.sent.length).toBe(1);
});

test("a stale save of another setting goes through on the new version", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const seen = core.view();
  core.otherWriter({ affinity: false });
  const { reply, fresh } = await changeSettingGuarded(
    core.api,
    seen,
    "routing.strategy",
    "fill-first",
    WORDS,
  );
  expect(reply.status).toBe(200);
  expect(core.sent.map((c) => c.base_hash)).toEqual(["sha256:1", "sha256:2"]);
  expect(fresh?.routing).toMatchObject({ "session-affinity": false });
  expect((core.view().routing as { strategy: string }).strategy).toBe("fill-first");
});

test("a refusal whose version did not move passes on core's own words, not retried for ever", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const seen = { ...core.view(), hash: "sha256:loaded-before" } as CoreSettings;
  const api = {
    ...core.api,
    coreSettings: async (): Promise<Reply<CoreSettings>> => ({ status: 200, body: seen }),
  };
  const { reply } = await changeSettingGuarded(api, seen, "routing.strategy", "fill-first", WORDS);
  expect(reply).toEqual({ status: 409, error: { code: "conflict", message: "the config file changed" } });
  expect(core.sent.length).toBe(1);
});

test("a second change of the same setting starts from the version the first one saved", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  let seen = core.view();
  const first = await changeSettingGuarded(core.api, seen, "routing.strategy", "fill-first", WORDS);
  expect(first.reply.status).toBe(200);
  seen = settingsAfterSave(seen, "routing.strategy", first.reply.body as CoreSettings, first.fresh);
  const second = await changeSettingGuarded(core.api, seen, "routing.strategy", "sequential", WORDS);
  expect(second.reply.status).toBe(200);
  expect((core.view().routing as { strategy: string }).strategy).toBe("sequential");
  expect(core.sent.map((c) => c.base_hash)).toEqual(["sha256:1", "sha256:2"]);
});

test("a save whose reply was lost counts as saved when core holds the value", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const seen = core.view();
  const api = {
    ...core.api,
    changeCoreSettings: async (change: SettingsChange): Promise<Reply<CoreSettings>> => {
      await core.api.changeCoreSettings(change);
      return { status: 0, error: { code: "unreachable", message: "" } };
    },
  };
  const { reply } = await changeSettingGuarded(api, seen, "routing.strategy", "fill-first", WORDS);
  expect(reply.status).toBe(200);
  expect(reply.body?.hash).toBe("sha256:2");
});

test("a save whose reply was lost and did not land is reported as lost", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const seen = core.view();
  const lost: Reply<CoreSettings> = { status: 0, error: { code: "unreachable", message: "" } };
  const api = { ...core.api, changeCoreSettings: async (): Promise<Reply<CoreSettings>> => lost };
  const { reply } = await changeSettingGuarded(api, seen, "routing.strategy", "fill-first", WORDS);
  expect(reply).toEqual(lost);
});

test("a setting another writer set to the same value counts as saved", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const seen = core.view();
  core.otherWriter({ strategy: "fill-first" });
  const { reply } = await changeSettingGuarded(core.api, seen, "routing.strategy", "fill-first", WORDS);
  expect(reply.status).toBe(200);
  expect(core.sent.length).toBe(1);
});

test("settings read without a version save as before", async () => {
  const core = fakeCore({ strategy: "round-robin", affinity: true });
  const { reply } = await changeSettingGuarded(core.api, undefined, "routing.strategy", "fill-first", WORDS);
  expect(reply.status).toBe(200);
  expect(core.sent).toEqual([{ routing: { strategy: "fill-first" } } as SettingsChange]);
});
