import { expect, test } from "bun:test";
import { browserView, differentAccount, optionalInput, runningLogin, signInRunning } from "../kit/loginFlow";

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

test("only a login_running conflict is told as a running sign-in, and its id comes from error.login", () => {
  const conflict = (message: string) => ({ status: 409, error: { code: "conflict", message } });
  const running = { status: 409, error: { code: "login_running", message: "other words", login: "login-3" } };
  expect(signInRunning(running)).toBe(true);
  expect(runningLogin(running)).toBe("login-3");
  expect(signInRunning({ status: 409, error: { code: "login_running", message: "busy" } })).toBe(true);
  expect(
    runningLogin({ status: 409, error: { code: "login_running", message: "already running (login-3)" } }),
  ).toBeUndefined();
  expect(signInRunning(conflict('conflict: a login for account "a" is already running (login-3)'))).toBe(
    false,
  );
  expect(
    runningLogin(conflict('conflict: a login for account "a" is already running (login-3)')),
  ).toBeUndefined();
  expect(signInRunning(conflict('account "a" belongs to extension x'))).toBe(false);
  expect(
    signInRunning({
      status: 502,
      error: { code: "login_running", message: "already running", login: "login-3" },
    }),
  ).toBe(false);
  expect(signInRunning({ status: 201 })).toBe(false);
});

test("differentAccount reads the error code, not its message", () => {
  expect(differentAccount({ code: "different_account", message: "other words" })).toBe(true);
  expect(
    differentAccount({ code: "invalid_request", message: "the login signed in to a different account" }),
  ).toBe(false);
  expect(differentAccount(undefined)).toBe(false);
});
