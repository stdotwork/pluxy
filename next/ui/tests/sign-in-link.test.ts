import { expect, test } from "bun:test";
import {
  DAMAGED_LINK,
  readSignInLink,
  type SignInLink,
  signInReason,
  UNUSABLE_LINK,
} from "../panel/signInLink";

test("a sign-in link names its code in the fragment, and anything else is not one", () => {
  expect(readSignInLink("#sign-in=ABCDEFGHIJKLMNOPQRSTUVWXYZ")).toEqual({
    kind: "code",
    code: "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
  });
  expect(readSignInLink("")).toEqual({ kind: "none" });
  expect(readSignInLink("#/settings/network")).toEqual({ kind: "none" });
  expect(readSignInLink("#sign-in=")).toEqual({ kind: "damaged" });
  expect(readSignInLink("#sign-in=ABCDEFGH")).toEqual({ kind: "damaged" });
  expect(readSignInLink("#sign-in=ABCDEFGHIJKLMNOPQRSTUVWXYZ&next=/x")).toEqual({ kind: "damaged" });
});

test("the panel always has a reason to draw with, whatever happens to the sign-in call", async () => {
  const asked: string[] = [];
  const reasonFor = (link: SignInLink, result: () => Promise<string | undefined>) =>
    signInReason(link, {
      signInWithCode: (code) => {
        asked.push(code);
        return result();
      },
    });
  const code: SignInLink = { kind: "code", code: "ABCDEFGHIJKLMNOPQRSTUVWXYZ" };
  expect(await reasonFor({ kind: "none" }, async () => "unused")).toBeUndefined();
  expect(await reasonFor({ kind: "damaged" }, async () => "unused")).toBe(DAMAGED_LINK);
  expect(asked).toEqual([]);
  expect(await reasonFor(code, async () => undefined)).toBeUndefined();
  expect(await reasonFor(code, async () => "refused")).toBe("refused");
  expect(await reasonFor(code, () => Promise.reject(new Error("boom")))).toBe(UNUSABLE_LINK);
  expect(asked).toHaveLength(3);
});
