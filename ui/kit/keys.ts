export function isApple(nav: { platform?: string; userAgent?: string } = navigator): boolean {
  return /Mac|iPhone|iPad/i.test(nav.platform || nav.userAgent || "");
}

export function openKeys(apple = isApple()): string[] {
  return apple ? ["⌘", "K"] : ["Ctrl", "K"];
}

export function opensMenu(
  e: { key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean; shiftKey: boolean },
  apple = isApple(),
): boolean {
  if (e.key.toLowerCase() !== "k" || e.altKey || e.shiftKey) return false;
  return apple ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
}

export const REFRESH_KEY = "R";

export const refreshesPage = (e: {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}) => e.key.toUpperCase() === REFRESH_KEY && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey;

export const SHORTCUTS_KEY = "?";

export const opensShortcuts = (e: { key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean }) =>
  e.key === SHORTCUTS_KEY && !e.ctrlKey && !e.metaKey && !e.altKey;
