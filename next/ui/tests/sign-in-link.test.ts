import { expect, test } from "bun:test";
import { readSignInLink } from "../panel/signInLink";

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
