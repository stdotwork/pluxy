export type SignInLink = { kind: "none" } | { kind: "code"; code: string } | { kind: "damaged" };

const PREFIX = "#sign-in=";
const CODE = /^[A-Za-z0-9]{16,64}$/;

export const DAMAGED_LINK =
  "This sign-in link is not whole. Open the panel from the pluxy app again, or sign in with the management key.";

export function readSignInLink(hash: string): SignInLink {
  if (!hash.startsWith(PREFIX)) return { kind: "none" };
  const code = hash.slice(PREFIX.length);
  return CODE.test(code) ? { kind: "code", code } : { kind: "damaged" };
}
