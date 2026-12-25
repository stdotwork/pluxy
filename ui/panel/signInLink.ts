export type SignInLink = { kind: "none" } | { kind: "code"; code: string } | { kind: "damaged" };

const PREFIX = "#sign-in=";
const CODE = /^[A-Za-z0-9]{16,64}$/;

export const DAMAGED_LINK =
  "This sign-in link is not whole. Open the panel from the pluxy app or with pluxy panel again, or sign in with the management key.";

export function readSignInLink(hash: string): SignInLink {
  if (!hash.startsWith(PREFIX)) return { kind: "none" };
  const code = hash.slice(PREFIX.length);
  return CODE.test(code) ? { kind: "code", code } : { kind: "damaged" };
}

export const UNUSABLE_LINK =
  "This sign-in link could not be used. Open the panel from the pluxy app or with pluxy panel again, or sign in with the management key.";

export async function signInReason(
  link: SignInLink,
  host: { signInWithCode(code: string): Promise<string | undefined> },
): Promise<string | undefined> {
  if (link.kind === "none") return undefined;
  if (link.kind === "damaged") return DAMAGED_LINK;
  try {
    return await host.signInWithCode(link.code);
  } catch {
    return UNUSABLE_LINK;
  }
}
