import { useEffect, useRef, useState } from "preact/hooks";
import type { LinkRequest } from "../api/devices";

export interface ApprovalDraft {
  revision: string;
  picked?: string[] | null;
  previous?: string[];
}

export function useApprovals(requests?: readonly LinkRequest[]) {
  const drafts = useRef(new Map<string, ApprovalDraft>()).current;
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
