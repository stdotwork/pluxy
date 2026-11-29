export const trimText = (s: string) => s.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");

export const length = (s: string) => [...s].length;

export const hasControl = (s: string) => /\p{Cc}/u.test(s);

export const hasSpaceOrControl = (s: string) => /[\p{White_Space}\p{Cc}]/u.test(s);
