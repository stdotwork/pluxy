import { useEffect, useRef, useState } from "preact/hooks";
import type { Account } from "../api/accounts";
import type { LinkRequest } from "../api/devices";

export interface ApprovalDraft {
  revision: string;
  picked?: string[] | null;
  previous?: string[];
}

export function useApprovals(requests?: readonly LinkRequest[], accounts?: readonly Account[]) {
  const drafts = useRef(new Map<string, ApprovalDraft>()).current;
  // A new sign-in can reuse a removed ID, even while the personal choice is hidden.
  if (accounts) {
    for (const [id, draft] of drafts) {
      if (!draft.previous?.length) continue;
      const inherited = requests?.find((r) => r.id === id)?.limited_to;
      const previous = draft.previous.filter(
        (key) =>
          inherited?.includes(key) ||
          accounts.some((a) => a.id === key && a.source === "login" && !a.disabled),
      );
      if (previous.length !== draft.previous.length)
        drafts.set(id, { ...draft, previous, picked: draft.picked && previous });
    }
  }
  const [approved, setApproved] = useState<{ id: string; linked_at: string; request: string }[]>([]);
  useEffect(() => {
    for (const id of drafts.keys()) if (!requests?.some((r) => r.id === id)) drafts.delete(id);
    if (!requests?.length) return;
    setApproved((all) => {
      const kept = all.filter((a) => !requests.some((r) => r.core_id === a.id && r.id !== a.request));
      return kept.length === all.length ? all : kept;
    });
  }, [requests]);
  return { drafts, approved, setApproved };
}
