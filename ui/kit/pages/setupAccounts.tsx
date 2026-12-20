import { useState } from "preact/hooks";
import type { Account } from "../api";
import { Button } from "../base";
import {
  accountCondition,
  conditionWord,
  knownProvider,
  ProviderMark,
  providerAccount,
  providerId,
  providerName,
  providerPools,
  useNaming,
} from "../parts";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { AddAccountPage } from "./addAccount";
import { servingKind } from "./routing.helpers";
import { canServe, joinNames, onComputer, runningKinds, type SetupFacts } from "./setup.helpers";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";

const t = strings("setupAccounts", {
  title: "Sign in to your accounts",
  lead: "Add each account you pay for. Two or more of one kind make a pool: pluxy shares the work between them and moves on when one runs out.",
  nothing: "There is nothing to sign in with yet. Install at least one kind of AI account first.",
  toInstall: "Go to Install",
  signIn: "Sign in",
  addAnother: "Add another",
  close: "Done adding",
  cancel: "Cancel",
  none: "No account yet.",
  found: "{label}: sign in with the same account.",
  movable:
    "{label}. pluxy can take that sign-in over and point Codex at pluxy, so only pluxy keeps it signed in.",
  use: "Use this Codex sign-in in pluxy",
  using: "Taking the sign-in…",
  useFailed: "pluxy could not take the sign-in: {error}",
  moved: "pluxy took the sign-in and Codex now goes through pluxy.",
  one: "Add another {account} and pluxy pools them: it shares the work and moves on when one runs out.",
  addKey: "Add",
  pooled: "Pooled: pluxy shares {provider} requests between {names}, and moves on when one runs out.",
  poolCount: { one: "{count} account", other: "{count} accounts, pooled" },
  asideCount: "{count} kept aside",
  apiKey: "API key, paid per use",
  subscription: "Subscription",
  keptAside:
    "Kept aside: {provider} requests use your {serving}. It is used only if you add it to a fallback in Routing: a list of what to try once your {serving} are out.",
  subscriptionsWord: "subscriptions",
  keysWord: "API keys",
  othersWord: "other accounts",
  servingNone: "None of these can take requests yet.",
  next: "Continue to coding tools",
});

interface PoolView {
  kind: string;
  accounts: Account[];
}

function poolsOf(extension: string, facts: Pick<SetupFacts, "setup" | "accounts">): PoolView[] {
  const mine = facts.accounts.filter((a) => a.extension === extension);
  const byId = new Map(mine.map((a) => [a.id, a]));
  const pools: PoolView[] = facts.setup.pools
    .filter((p) => p.provider === extension)
    .map((p) => ({
      kind: p.kind,
      accounts: p.accounts.flatMap((id) => {
        const a = byId.get(id);
        return a ? [a] : [];
      }),
    }))
    .filter((p) => p.accounts.length > 0);
  const placed = new Set(pools.flatMap((p) => p.accounts.map((a) => a.id)));
  const loose = mine.filter((a) => !placed.has(a.id));
  for (const a of loose) {
    const kind = a.kind ?? "oauth";
    const pool = pools.find((p) => p.kind === kind);
    if (pool) pool.accounts.push(a);
    else pools.push({ kind, accounts: [a] });
  }
  const serving = servingKind(mine);
  return pools.sort((a, b) => Number(b.kind === serving) - Number(a.kind === serving));
}

const servingWord = (kind: string | null | undefined) =>
  t(kind === "oauth" ? "subscriptionsWord" : kind === "api_key" ? "keysWord" : "othersWord");

function PoolBar(props: { accounts: Account[]; running?: ReadonlySet<string> }) {
  const naming = useNaming(props.accounts);
  return (
    <ol class="setup-pool-bar" data-part="setup-pool" data-count={props.accounts.length}>
      {props.accounts.map((a) => {
        const condition = accountCondition(a, props.running);
        return (
          <li key={a.id} class="setup-pool-seg" data-group={condition.group} data-kind={condition.kind}>
            <span class="setup-pool-name">{naming.of(a)}</span>
            <span class="setup-pool-state">
              <span class="setup-pool-dot" aria-hidden="true" />
              {conditionWord(condition)}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function Provider(props: {
  kind: { id: string; title?: string; account?: string };
  open: boolean;
  onOpen: (open: boolean) => void;
}) {
  const s = useSetupState();
  const naming = useNaming(s.accounts);
  const { id } = props.kind;
  const provider = props.kind.title ?? providerName(id);
  const pooling = providerPools(id);
  const pools = poolsOf(id, s);
  const count = pools.reduce((n, p) => n + p.accounts.length, 0);
  const first = pools[0];
  const live = first ? first.accounts.filter((a) => !a.disabled && !a.quota_only).length : 0;
  const aside = pools.slice(1).reduce((n, p) => n + p.accounts.filter((a) => !a.disabled).length, 0);
  const servingNow = servingKind(s.accounts.filter((a) => a.extension === id));
  const found = s.setup.found.sign_ins.find((x) => x.provider === id);
  const signIn = found?.movable || count === 0 ? found : undefined;
  const { api, unauthorized } = useKit();
  const [using, setUsing] = useState(false);
  const [usedNote, setUsedNote] = useState<{ tone: "ok" | "danger"; text: string }>();
  const take = async (from: string) => {
    setUsing(true);
    setUsedNote(undefined);
    const r = await api.useSignIn(from);
    setUsing(false);
    if (r.status === 401) return unauthorized();
    if (!r.body)
      return setUsedNote({
        tone: "danger",
        text: t("useFailed", { error: r.error?.message ?? String(r.status) }),
      });
    setUsedNote(r.body.problem ? { tone: "danger", text: r.body.problem } : { tone: "ok", text: t("moved") });
    s.setAdded(r.body.account);
    s.reload();
  };
  const serving = first ? first.accounts.filter((a) => canServe(a, s.running)) : [];
  return (
    <li
      class="setup-provider"
      data-part="setup-provider"
      data-provider={providerId(id)}
      data-open={props.open ? "" : undefined}
    >
      <div class="setup-provider-head">
        <span class="setup-mark-tile" aria-hidden="true">
          <ProviderMark extension={id} size="medium" />
        </span>
        <h3>{provider}</h3>
        <span class="setup-provider-count">
          {count === 0
            ? t("none")
            : [
                live > 0 ? t("poolCount", { count: live }) : "",
                aside > 0 ? t("asideCount", { count: aside }) : "",
              ]
                .filter(Boolean)
                .join(" · ")}
        </span>
        {props.open ? (
          <Button size="small" variant="ghost" onClick={() => props.onOpen(false)}>
            {count === 0 ? t("cancel") : t("close")}
          </Button>
        ) : (
          <Button
            size="small"
            variant={count === 0 ? "primary" : "secondary"}
            onClick={() => props.onOpen(true)}
          >
            {count === 0 ? t(knownProvider(id)?.keyOnly ? "addKey" : "signIn") : t("addAnother")}
          </Button>
        )}
      </div>
      {signIn && !signIn.movable && (
        <p class="setup-provider-note">{t("found", { label: onComputer(signIn.label, s.remote) })}</p>
      )}
      {signIn?.movable && (
        <div class="setup-provider-note" data-part="setup-found-sign-in">
          <p>{t("movable", { label: onComputer(signIn.label, s.remote) })}</p>
          <Button size="small" variant="primary" disabled={using} onClick={() => take(signIn.from)}>
            {using ? t("using") : t("use")}
          </Button>
        </div>
      )}
      {usedNote && <Notice tone={usedNote.tone}>{usedNote.text}</Notice>}
      {pools.map((pool, i) => (
        <div key={pool.kind} class="setup-provider-pool" data-kept={i > 0 ? "" : undefined}>
          {i > 0 && (
            <p class="setup-provider-label">{t(pool.kind === "api_key" ? "apiKey" : "subscription")}</p>
          )}
          <PoolBar accounts={pool.accounts} running={s.running} />
          {i === 0 && pooling && serving.length >= 2 && (
            <p class="setup-provider-note" data-part="setup-pooled">
              {t("pooled", {
                provider,
                names: joinNames(serving.map(naming.of)),
              })}
            </p>
          )}
          {i === 0 && pooling && serving.length === 1 && pool.accounts.length === 1 && (
            <p class="setup-provider-note">
              {t("one", { account: props.kind.account ?? providerAccount(id) })}
            </p>
          )}
          {i === 0 && serving.length === 0 && <p class="setup-provider-note">{t("servingNone")}</p>}
          {i > 0 && (
            <p class="setup-provider-note">
              {t("keptAside", { provider, serving: servingWord(servingNow) })}
            </p>
          )}
        </div>
      ))}
      {props.open && (
        <div class="setup-embed">
          <AddAccountPage embedded providers={[props.kind]} onSuccess={(account) => s.setAdded(account)} />
        </div>
      )}
    </li>
  );
}

export function AccountsStep(props: { nav: SetupNav }) {
  const s = useSetupState();
  const kinds = runningKinds(s.setup, s.results, s.packages);
  const [open, setOpen] = useState<string | undefined>(
    s.accounts.length === 0 && kinds.length === 1 ? kinds[0]?.id : undefined,
  );
  const done = s.accounts.some((a) => canServe(a, s.running));
  const addedHere = open !== undefined && s.accounts.some((a) => a.id === s.added && a.extension === open);
  const primary = !done ? null : open === undefined ? undefined : addedHere ? (
    <Button size="small" variant="primary" onClick={props.nav.next}>
      {t("next")}
    </Button>
  ) : null;
  return (
    <StepScreen
      step="accounts"
      title={t("title")}
      lead={t("lead")}
      nav={props.nav}
      skip={!done}
      primary={primary}
    >
      {kinds.length === 0 ? (
        <div class="setup-empty">
          <p>{t("nothing")}</p>
          <Button size="small" onClick={() => props.nav.go("install")}>
            {t("toInstall")}
          </Button>
        </div>
      ) : (
        <ul class="setup-providers">
          {kinds.map((kind) => (
            <Provider
              key={kind.id}
              kind={kind}
              open={open === kind.id}
              onOpen={(on) => setOpen(on ? kind.id : undefined)}
            />
          ))}
        </ul>
      )}
    </StepScreen>
  );
}
