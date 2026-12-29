import { useEffect, useRef } from "preact/hooks";
import type { LinkRequest } from "../api/devices";

export interface ApprovalDraft {
  revision: string;
  picked?: string[] | null;
  previous?: string[];
}

export function useApprovalDrafts(requests?: readonly LinkRequest[]) {
  const drafts = useRef(new Map<string, ApprovalDraft>()).current;
  useEffect(() => {
    for (const id of drafts.keys()) if (!requests?.some((r) => r.id === id)) drafts.delete(id);
  }, [requests]);
  return drafts;
}
