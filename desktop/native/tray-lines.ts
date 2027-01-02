export const TRAY_PIECE_TITLE = "Tray test";
export const CORE_FLAGS = ["-pool", "-tray"];
export const BONE = "#f2ead8";
export const INK = "#111010";
export const LIVE_MS = 150_000;

interface Glance {
  needs_you: number;
  pools: {
    title: string;
    accounts: number;
    limits: {
      id: string;
      label?: string;
      left_percent: number;
      reporting_accounts: number;
      model_group_accounts?: number;
    }[];
  }[];
}
interface Pieces {
  pieces: { title: string; shape: string; data?: { value?: number; unit?: string } }[];
}

export interface Expected {
  status: string;
  needs: string;
  needsYou: number;
  pools: string[];
  piece?: string;
  glance: string;
}

export async function expected(base: string, key: string, ca?: string): Promise<Expected> {
  const get = async (path: string) => {
    const r = await fetch(`${base}/v0/management${path}`, {
      headers: { Authorization: `Bearer ${key}` },
      ...(ca ? { tls: { ca } } : {}),
    } as RequestInit);
    if (r.status !== 200) throw new Error(`GET ${path}: ${r.status} ${await r.text()}`);
    return r.json();
  };
  const glance = (await get("/glance")) as Glance;
  const pieces = (await get("/pieces?slot=tray")) as Pieces;
  const n = glance.needs_you;
  const piece = pieces.pieces.find((p) => p.title === TRAY_PIECE_TITLE && p.shape === "stat");
  return {
    status: `pluxy: Signed in to ${new URL(base).host}`,
    needsYou: n,
    needs: n === 0 ? "Nothing needs you" : n === 1 ? "1 account needs you" : `${n} accounts need you`,
    pools: glance.pools.slice(0, 4).flatMap((p) => {
      const tightest = p.limits[0];
      if (!tightest) return [];
      const { reporting_accounts: count, model_group_accounts: grouped = 0 } = tightest;
      const label = tightest.label || tightest.id;
      const notes = [grouped ? label.replace(/ limit$/, "") : label];
      if (grouped) notes.push(grouped === count ? "lowest model group" : "includes model groups");
      if (count < p.accounts) notes.push(`${count} of ${p.accounts}${grouped ? "" : " accounts"}`);
      return [`${p.title}: ${count > 1 ? "avg " : ""}${tightest.left_percent}% left (${notes.join(", ")})`];
    }),
    piece:
      typeof piece?.data?.value === "number" && !piece.data.unit
        ? `${piece.title}: ${piece.data.value}`
        : undefined,
    glance: JSON.stringify(glance),
  };
}

export function coreProblems(want: Expected): string[] {
  const out: string[] = [];
  if (want.needsYou <= 0) out.push(`the test core's /glance has nothing that needs you: ${want.glance}`);
  if (want.pools.length === 0)
    out.push(`the test core's /glance has no pool with a quota reading: ${want.glance}`);
  if (!want.piece) out.push(`the test core serves no stat tray piece titled ${TRAY_PIECE_TITLE}`);
  return out;
}

export function liveProblems(want: Expected, tooltip: string, lines: string[]): string[] {
  const out = coreProblems(want);
  const tip = tooltip.split("\n");
  if (tip[0] !== want.status)
    out.push(`the tooltip starts ${JSON.stringify(tip[0])}, not ${JSON.stringify(want.status)}`);
  if (!tip.includes(want.needs))
    out.push(`the tooltip ${JSON.stringify(tooltip)} has no ${JSON.stringify(want.needs)}`);
  if (want.pools[0] && !tip.includes(want.pools[0]))
    out.push(`the tooltip ${JSON.stringify(tooltip)} has no ${JSON.stringify(want.pools[0])}`);
  if (lines[0] !== want.needs)
    out.push(`the first live line is ${JSON.stringify(lines[0])}, not ${JSON.stringify(want.needs)}`);
  const missing = want.pools.filter((pool) => !lines.includes(pool));
  if (missing.length > 0)
    out.push(`no tray line ${missing.map((p) => JSON.stringify(p)).join(", ")} (/glance: ${want.glance})`);
  if (want.piece && !lines.includes(want.piece))
    out.push(`no tray line ${JSON.stringify(want.piece)} for the tray piece`);
  return out;
}
