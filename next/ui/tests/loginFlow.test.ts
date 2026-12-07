import { expect, test } from "bun:test";
import { browserView, optionalInput, signInRunning } from "../kit/loginFlow";

test("a sign-in again may leave a stored input empty, a new account may not", () => {
  const baseURL = { name: "base_url", label: "Base URL" };
  expect(optionalInput(baseURL, [])).toBe(false);
  expect(optionalInput({ ...baseURL, optional: true }, [])).toBe(true);
  expect(optionalInput(baseURL, ["base_url"])).toBe(true);
  expect(optionalInput({ name: "api_key", label: "API key", secret: true }, ["api_key"])).toBe(false);
});

test("a browser prompt is pasted from another computer, finishes by itself when every input is optional, else is pasted", () => {
  const paste = { name: "redirect_url", label: "Address" };
  const optional = { ...paste, optional: true };
  expect(browserView({ fromThisComputer: false, inputs: [optional] })).toBe("remote");
  expect(browserView({ fromThisComputer: false, inputs: [paste] })).toBe("remote");
  expect(browserView({ fromThisComputer: true, inputs: [optional] })).toBe("finishes-itself");
  expect(browserView({ inputs: [optional] })).toBe("finishes-itself");
  expect(browserView({ fromThisComputer: true, inputs: [paste] })).toBe("paste");
  expect(browserView({ inputs: [paste] })).toBe("paste");
  expect(browserView({ fromThisComputer: true, inputs: [optional, paste] })).toBe("paste");
  expect(browserView({ fromThisComputer: false, inputs: [] })).toBe("paste");
});

test("only a conflict about a running sign-in is told as one", () => {
  const conflict = (message: string) => ({ status: 409, error: { code: "conflict", message } });
  expect(signInRunning(conflict('conflict: a login for account "a" is already running (login-3)'))).toBe(
    true,
  );
  expect(signInRunning(conflict('account "a" belongs to extension x'))).toBe(false);
  expect(signInRunning({ status: 502, error: { code: "conflict", message: "already running" } })).toBe(false);
  expect(signInRunning({ status: 201 })).toBe(false);
});
