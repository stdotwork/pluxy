import { useEffect, useId, useRef, useState } from "preact/hooks";
import { Info } from "../../ui/kit/base";
import type { Reply } from "../../ui/kit/host";
import { strings } from "../../ui/kit/strings";
import { Button, Choices, Notice, useAction, useKit, useLoad } from "../../ui/kit/ui";
import {
  type Distro,
  type EnvRecord,
  encodeSelection,
  linuxBuildMissing,
  linuxPath,
  linuxPlatform,
  parseSelection,
  prefKey,
  recordOf,
  type Selection,
  sameSelection,
  usersInOrder,
  WSL_PACKAGE,
  type WslUser,
} from "./environment";
import { nativeReply, useShown } from "./toolWords";

const t = strings("environment", {
  title: "Where {tool} runs",
  where: "Runs on",
  windows: "Windows",
  wsl: "WSL",
  distribution: "Distribution",
  user: "User",
  root: "root (administrator of this distribution)",
  default: "default",
  version: "WSL {version}",
  startsDistro: "Reading users starts this distribution.",
  detect: "Detect again",
  detecting: "Detecting available environments…",
  empty: "No WSL distributions found. Install and start WSL, then detect again.",
  installLinux: "Install the Linux build for WSL",
  converted: "Converted the WSL path to {path}.",
  outside: "This path is outside the chosen distribution; choose Windows for Windows files.",
});

export interface Environment {
  available: boolean;
  error?: string;
  records: EnvRecord[];
  reload: () => void;
  mode: "local" | "wsl";
  setMode: (m: "local" | "wsl") => void;
  selection: Selection;
  record?: EnvRecord;
  choose: (s: Selection) => void;
  pending: boolean;
}

export function useEnvironment(pkg: string, onChange: () => void): Environment {
  const { host } = useKit();
  const known = useLoad("environments", () =>
    nativeReply<{ available: boolean; environments: EnvRecord[] }>("environments_get"),
  );
  const [chosen, setChosen] = useState<Selection>(() => parseSelection(host.prefs.get(prefKey(pkg))));
  const [mode, setModeState] = useState<"local" | "wsl">(chosen ? "wsl" : "local");
  const available = known.data?.available === true;
  const selection = available ? chosen : null;
  const records = known.data?.environments ?? [];
  const choose = (s: Selection) => {
    if (!sameSelection(s, chosen)) onChange();
    setChosen(s);
    host.prefs.set(prefKey(pkg), encodeSelection(s));
  };
  const setMode = (m: "local" | "wsl") => {
    setModeState(m);
    choose(null);
  };
  return {
    available,
    error: known.error,
    records,
    reload: known.reload,
    mode,
    setMode,
    selection,
    record: recordOf(records, selection),
    choose,
    pending: known.loading || (available && mode === "wsl" && !selection),
  };
}

const join = (...notes: (string | false | undefined)[]) => notes.filter(Boolean).join(" · ") || undefined;

function Wsl(props: { env: Environment; disabled?: boolean }) {
  const { env } = props;
  const shown = useShown();
  const sel = env.selection?.wsl;
  const [distros, setDistros] = useState<{ distros: Distro[]; installed: boolean }>();
  const [distro, setDistro] = useState(sel?.distro);
  const [users, setUsers] = useState<WslUser[]>();
  const detect = useAction(() => {});
  const turn = useRef(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function run<T>(request: Promise<Reply<T>>, accept: (body: T) => void) {
    const current = ++turn.current;
    setBusy(true);
    setError(undefined);
    const r = await request;
    if (current !== turn.current) return;
    setBusy(false);
    if (r.body) accept(r.body);
    else setError(r.error?.message);
  }
  const readUsers = (d: string) => {
    if (sel && sel.distro !== d) env.choose(null);
    setDistro(d);
    setUsers(undefined);
    run(
      nativeReply<{ users: WslUser[] }>("program_call", {
        package: WSL_PACKAGE,
        op: "users",
        input: { distro: d },
      }),
      (body) => setUsers(body.users),
    );
  };
  const listDistros = () =>
    detect.run(async () => {
      const r = await nativeReply<{ distros: Distro[]; installed: boolean }>("program_call", {
        package: WSL_PACKAGE,
        op: "distros",
        input: {},
      });
      if (r.body) setDistros(r.body);
      return r;
    });
  useEffect(() => {
    listDistros();
    return () => {
      turn.current++;
    };
  }, []);
  const detectAll = () => {
    listDistros();
    if (distro) readUsers(distro);
  };

  const listed = distros?.distros ?? [];
  const names = [
    ...new Set([
      ...listed.map((d) => d.name),
      ...env.records.map((r) => r.distro),
      ...(sel ? [sel.distro] : []),
    ]),
  ];
  const got = users && usersInOrder(users);
  const knownUsers = env.records.filter((r) => r.distro === distro);
  const offered = got
    ? got.map((u) => ({
        value: u.name,
        label: u.root ? t("root") : shown.id(u.name),
        note: join(u.default && t("default")),
      }))
    : [
        ...knownUsers
          .filter((r) => r.uid !== 0)
          .map((r) => ({ value: r.user, label: shown.id(r.user), note: undefined as string | undefined })),
        ...(sel && sel.distro === distro && !knownUsers.some((r) => r.user === sel.user)
          ? [{ value: sel.user, label: shown.id(sel.user), note: undefined }]
          : []),
        ...knownUsers
          .filter((r) => r.uid === 0)
          .map((r) => ({ value: r.user, label: t("root"), note: undefined })),
      ];
  const pick = (user: string) => {
    if (!distro) return;
    if (!got) return env.choose({ wsl: { distro, user } });
    if (sel && sel.user !== user) env.choose(null);
    run(nativeReply<EnvRecord>("environment_add", { distro, user }), () => {
      env.choose({ wsl: { distro, user } });
      env.reload();
    });
  };
  const nothing = distros && !detect.busy && names.length === 0;

  return (
    <>
      {detect.busy && <p class="muted">{t("detecting")}</p>}
      {detect.error && <Notice tone="danger">{shown.text(detect.error)}</Notice>}
      {nothing && <Notice tone="warn">{t("empty")}</Notice>}
      {names.length > 0 && (
        <>
          <Choices
            label={t("distribution")}
            value={distro}
            choices={names.map((name) => {
              const d = listed.find((x) => x.name === name);
              return {
                value: name,
                label: name,
                note: join(
                  d?.default && t("default"),
                  d?.version != null && t("version", { version: d.version }),
                ),
              };
            })}
            onChange={readUsers}
            disabled={props.disabled}
          />
          <small class="hint">{t("startsDistro")}</small>
        </>
      )}
      {distro && offered.length > 0 && (
        <Choices
          label={t("user")}
          value={sel && sel.distro === distro ? sel.user : undefined}
          choices={offered}
          onChange={pick}
          disabled={props.disabled || busy}
        />
      )}
      {error && <Notice tone="danger">{shown.text(error)}</Notice>}
      <Button onClick={detectAll} disabled={props.disabled || detect.busy || busy}>
        {t("detect")}
      </Button>
    </>
  );
}

export function EnvironmentBlock(props: { env: Environment; tool: string; disabled?: boolean }) {
  const { env, tool } = props;
  const shown = useShown();
  if (env.error) return <Notice tone="danger">{shown.text(env.error)}</Notice>;
  if (!env.available) return null;
  return (
    <section class="tool-section tool-where" aria-label={t("title", { tool })}>
      <header class="tool-section-head">
        <h2>{t("title", { tool })}</h2>
      </header>
      <Choices
        label={t("where")}
        value={env.mode}
        choices={[
          { value: "local", label: t("windows") },
          { value: "wsl", label: t("wsl") },
        ]}
        onChange={env.setMode}
        disabled={props.disabled}
      />
      {env.mode === "wsl" && <Wsl env={env} disabled={props.disabled} />}
    </section>
  );
}

export function LinuxBuildOffer(props: {
  error?: string;
  pkg: string;
  record?: EnvRecord;
  onInstalled?: () => void;
}) {
  const install = useAction(props.onInstalled ?? (() => {}));
  const shown = useShown();
  const { record } = props;
  if (!record || !linuxBuildMissing(props.error)) return null;
  return (
    <>
      {install.error && <Notice tone="danger">{shown.text(install.error)}</Notice>}
      <Button
        disabled={install.busy}
        onClick={() =>
          install.run(() =>
            nativeReply("device_install_wsl", { package: props.pkg, platform: linuxPlatform(record) }),
          )
        }
      >
        {t("installLinux")}
      </Button>
    </>
  );
}

export const plainPath = (value: string, distro: string | undefined) => {
  if (!distro) return true;
  const c = linuxPath(value, distro);
  return "path" in c && !c.converted;
};

export function PathText(props: {
  label: string;
  hint?: string;
  value: string;
  onInput: (v: string) => void;
  distro?: string;
  list?: string;
  id?: string;
  bare?: boolean;
  placeholder?: string;
  disabled?: boolean;
}) {
  const own = useId();
  const shown = useShown();
  const id = props.id ?? own;
  const [converted, setConverted] = useState<string>();
  const { distro } = props;
  const convert = (v: string) => {
    if (!distro) return false;
    const c = linuxPath(v, distro);
    if (!("path" in c) || !c.converted) return false;
    setConverted(c.path);
    props.onInput(c.path);
    return true;
  };
  const refused = distro && "refused" in linuxPath(props.value, distro);
  const Wrap = props.bare ? "span" : "label";
  return (
    <Wrap
      class={props.bare ? "tool-path" : "field"}
      data-part={props.bare ? undefined : "field"}
      for={props.bare ? undefined : id}
    >
      {!props.bare && (
        <span class="label">
          {props.label}
          {props.hint && <Info label={props.label}>{props.hint}</Info>}
        </span>
      )}
      <input
        id={id}
        type="text"
        class={props.bare ? "mono" : undefined}
        aria-label={props.bare ? props.label : undefined}
        placeholder={props.placeholder}
        disabled={props.disabled}
        autocomplete="off"
        spellcheck={false}
        list={props.list}
        value={props.value}
        onInput={(e) => {
          const v = e.currentTarget.value;
          const pasted = (e as InputEvent).inputType?.startsWith("insertFrom");
          if (pasted && convert(v)) return;
          setConverted(undefined);
          props.onInput(v);
        }}
        onBlur={(e) => convert(e.currentTarget.value)}
      />
      {refused && <Notice tone="danger">{t("outside")}</Notice>}
      {!refused && converted !== undefined && converted === props.value && (
        <Notice tone="ok">{t("converted", { path: shown.path(converted) })}</Notice>
      )}
    </Wrap>
  );
}
