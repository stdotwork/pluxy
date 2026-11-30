import type { Host } from "../kit/host";
import type { CoreStatus } from "../kit/sidebar";

export type Reach = "unknown" | "running" | "down";

const ASK_EVERY_MS = 15_000;

export class ReachWatch {
  private last: Reach = "unknown";
  private readonly watchers = new Set<(reach: Reach) => void>();

  readonly heard = (answered: boolean) => {
    const next: Reach = answered ? "running" : "down";
    if (next === this.last) return;
    this.last = next;
    for (const tell of this.watchers) tell(next);
  };

  watch(host: Host, tell: (reach: Reach) => void): () => void {
    this.watchers.add(tell);
    tell(this.last);
    const timer = setInterval(() => {
      if (!document.hidden && host.signedIn()) void host.call("GET", "/status");
    }, ASK_EVERY_MS);
    return () => {
      clearInterval(timer);
      this.watchers.delete(tell);
    };
  }
}

const WORDS: Record<Reach, string> = { unknown: "Checking", running: "Running", down: "Not answering" };

export function panelStatus(reach: Reach, at: { host: string; origin: string }): CoreStatus {
  return {
    state: reach,
    word: WORDS[reach],
    where: at.host,
    address: at.origin,
    href: "#/settings/remote-access",
  };
}
