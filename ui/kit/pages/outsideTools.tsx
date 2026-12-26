import { useId, useRef, useState } from "preact/hooks";
import { type ClientKey, problem, type QuotaSourceTool } from "../api";
import { Button, StateChip } from "../base";
import { Icon } from "../icons";
import { Phases } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useCopy, useKit, useLoad } from "../ui";
import { agentToolsProblemText } from "./agentTools";
import { Fold } from "./fold";
import { ToolMark } from "./toolMark";
import { FreshKey, type MadeKey, NoteLine, type RowNote } from "./tools";

const t = strings("outsideTools", {
  about: "For an app that can read quota, such as T3 Code",
  fromHome: "From your home",
  title: "Show quota in another app",
  connected: "Shows pluxy's quota",
  installed: "Installed on the computer pluxy runs on",
  missing: "Not found on the computer pluxy runs on",
  connect: "Connect",
  connectAgain: "Connect again",
  disconnect: "Disconnect",
  connectedNote:
    "Connected. {tool} picks up the change by itself: its Usage page shows pluxy's quota under Limits.",
  disconnectedNote: "Disconnected. {tool} no longer reads pluxy's quota.",
  keyRemoved: "Its quota key is removed.",
  agentLabel: "Agent tools",
  agentHint: "{tool}'s agents can ask pluxy about quota, models, routes and failed requests.",
  agentOn: "Agent tools are on. Start a new {tool} session so its agent reads the change.",
  agentOff: "Agent tools are off.",
  agentFailedOn: "Could not turn on agent tools for {tool}. {reason}",
  agentFailedOff: "Could not turn off agent tools for {tool}. {reason}",
  connectFailed: "Could not connect {tool}. {reason}",
  disconnectFailed: "Could not disconnect {tool}. {reason}",
  other: "Another app",
  otherHint: "A quota key lets an app read limits and today's usage totals at this address.",
  otherWhere: "In T3 Code on another computer: Settings, Providers, Usage providers, Add HTTP source.",
  address: "Address",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy. Select the text and copy it yourself.",
  newKey: "New quota key",
  name: "Name",
  namePlaceholder: "e.g. T3 Code on my laptop",
  makeKey: "Make key",
  cancel: "Cancel",
  makeFailed: "Could not make the key. {reason}",
  keys: "Quota keys",
  loadingKeys: "Loading quota keys…",
  keysFailed: "Could not read the quota keys.",
  noKeys: "No quota keys yet.",
  unnamed: "Quota key",
  show: "Show key",
  showFailed: "Could not show the key. {reason}",
  delete: "Delete",
  confirmDelete: "Yes, delete",
  ask: "{name} stops reading pluxy's quota.",
  deleteFailed: "Could not delete the key. {reason}",
  sourceFailed: "Could not read the address outside tools use.",
});

function toolStatus(tool: QuotaSourceTool): { text: string; tone: string } {
  if (tool.connected) return { text: t("connected"), tone: "ok" };
  if (tool.installed) return { text: t("installed"), tone: "muted" };
  return { text: t("missing"), tone: "muted" };
}

function OutsideToolRow(props: { tool: QuotaSourceTool; onChanged: () => void }) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const statusId = useId();
  const tool = props.tool;
  const [busy, setBusy] = useState<"connect" | "disconnect">();
  const [note, setNote] = useState<RowNote>();
  const [asked, setAsked] = useState<boolean>();
  const agentLabelId = useId();
  const agentHintId = useId();
  const agentOn = asked ?? tool.agent_tools === "on";
  const status = toolStatus(tool);
  const run = async (verb: "connect" | "disconnect") => {
    if (busy) return;
    setBusy(verb);
    setNote(undefined);
    const reply =
      verb === "connect" ? await api.connectQuotaSource(tool.id) : await api.disconnectQuotaSource(tool.id);
    const keyRemoved = reply.body?.key_removed === true;
    const toolsProblem = verb === "connect" ? reply.body?.agent_tools_problem : undefined;
    setBusy(undefined);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) {
      const reason = p.text(why);
      setNote({
        tone: "danger",
        text: t(verb === "connect" ? "connectFailed" : "disconnectFailed", { tool: tool.name, reason }),
        reason,
        verb,
      });
    } else {
      setNote({
        tone: toolsProblem ? "warn" : "ok",
        text:
          verb === "connect"
            ? [
                t("connectedNote", { tool: tool.name }),
                ...(toolsProblem ? [agentToolsProblemText(p.text(toolsProblem))] : []),
              ].join(" ")
            : [t("disconnectedNote", { tool: tool.name }), keyRemoved ? t("keyRemoved") : ""]
                .join(" ")
                .trim(),
        verb,
      });
    }
    props.onChanged();
  };
  const turnAgentTools = async (on: boolean) => {
    if (asked !== undefined) return;
    setAsked(on);
    setNote(undefined);
    const reply = await api.setQuotaSourceAgentTools(tool.id, on);
    setAsked(undefined);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) {
      const reason = p.text(why);
      setNote({
        tone: "danger",
        text: t(on ? "agentFailedOn" : "agentFailedOff", { tool: tool.name, reason }),
        reason,
      });
    } else {
      setNote({ tone: "ok", text: t(on ? "agentOn" : "agentOff", { tool: tool.name }) });
    }
    props.onChanged();
  };
  return (
    <div
      class="tool-row"
      data-part="tool-row"
      data-tool={tool.id}
      data-open={note || tool.problem ? "" : undefined}
    >
      <div class="tools-row-line">
        <div class="tools-row-link" data-static="" aria-describedby={statusId}>
          <ToolMark id={tool.id} name={tool.name} />
          <div class="tools-row-main">
            <div class="tools-row-top">
              <span class="tool-name">{tool.name}</span>
            </div>
            <div id={statusId} class="tools-row-status">
              <span class="tools-status-dot" data-tone={status.tone} aria-hidden="true" />
              <span>{status.text}</span>
              {tool.connected && tool.settings && <span class="mono">{p.text(tool.settings)}</span>}
            </div>
          </div>
        </div>
        <span class="tool-action">
          {tool.installed && !tool.connected && (
            <Button size="small" variant="primary" busy={busy === "connect"} onClick={() => run("connect")}>
              {t("connect")}
            </Button>
          )}
          {tool.connected && (
            <Button size="small" busy={busy === "connect"} onClick={() => run("connect")}>
              {t("connectAgain")}
            </Button>
          )}
          {(tool.connected || tool.key) && (
            <Button size="small" busy={busy === "disconnect"} onClick={() => run("disconnect")}>
              {t("disconnect")}
            </Button>
          )}
        </span>
      </div>
      {tool.installed && (
        <div class="tools-row-extra">
          <div class="tool-agent" data-part="tool-agent" data-state={agentOn ? "on" : "off"}>
            <label class="field switch tool-agent-control" data-part="field">
              <input
                type="checkbox"
                role="switch"
                aria-labelledby={agentLabelId}
                aria-describedby={agentHintId}
                aria-checked={agentOn}
                aria-busy={asked !== undefined ? "true" : undefined}
                checked={agentOn}
                disabled={asked !== undefined}
                onChange={(e) => void turnAgentTools(e.currentTarget.checked)}
              />
              <span class="track" data-slot="switch" aria-hidden="true" />
              <span class="tool-agent-text">
                <span id={agentLabelId} class="tool-agent-label">
                  {t("agentLabel")}
                </span>
                <span id={agentHintId} class="tool-agent-hint">
                  {t("agentHint", { tool: tool.name })}
                </span>
              </span>
            </label>
          </div>
        </div>
      )}
      {note && (
        <div class="tool-more">
          <NoteLine note={note} />
        </div>
      )}
      {!note && tool.problem && (
        <div class="tool-more">
          <Notice tone="warn">{p.text(tool.problem)}</Notice>
        </div>
      )}
    </div>
  );
}

function Address(props: { url: string }) {
  const { state, copy } = useCopy(props.url);
  return (
    <div class="tools-outside-address">
      <span class="label">{t("address")}</span>
      <span class="tools-fresh-key">
        <code class="mono" data-part="quota-url">
          {props.url}
        </code>
        <Button size="small" onClick={copy}>
          {state === "copied" ? t("copied") : t("copy")}
        </Button>
      </span>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </div>
  );
}

function NewQuotaKey(props: { onMade: (key: MadeKey) => void; onCancel: () => void }) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [name, setName] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(undefined);
    const reply = await api.addQuotaKey(name.trim());
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) return setError(t("makeFailed", { reason: why }));
    if (reply.body)
      props.onMade({ id: reply.body.key.id, value: reply.body.value, label: reply.body.key.label });
  };
  return (
    <form class="tools-new" onSubmit={submit}>
      <label class="tools-new-name">
        <span class="label">{t("name")}</span>
        <input
          type="text"
          value={name}
          maxLength={64}
          placeholder={t("namePlaceholder")}
          onInput={(e) => setName(e.currentTarget.value)}
        />
      </label>
      <div class="actions">
        <Button size="small" variant="primary" type="submit" busy={busy}>
          {t("makeKey")}
        </Button>
        <Button size="small" onClick={props.onCancel}>
          {t("cancel")}
        </Button>
      </div>
      {error && <Notice tone="danger">{p.text(error)}</Notice>}
    </form>
  );
}

function QuotaKeyRow(props: {
  item: ClientKey;
  onShown: (key: MadeKey) => void;
  onDeleted: (id: string) => void;
  onChanged: () => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const questionId = useId();
  const key = props.item;
  const name = key.label ? p.id(key.label) : t("unnamed");
  const [confirming, setConfirming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string>();
  const show = async () => {
    setError(undefined);
    const reply = await api.revealQuotaKey(key.id);
    if (reply.status === 401) return unauthorized();
    if (reply.status === 404) return props.onChanged();
    const why = problem(reply);
    if (why) return setError(t("showFailed", { reason: why }));
    if (reply.body)
      props.onShown({ id: reply.body.key.id, value: reply.body.value, label: reply.body.key.label });
  };
  const remove = async () => {
    if (deleting) return;
    setDeleting(true);
    setError(undefined);
    const reply = await api.deleteQuotaKey(key.id);
    setDeleting(false);
    setConfirming(false);
    if (reply.status === 401) return unauthorized();
    const why = reply.status === 404 ? undefined : problem(reply);
    if (why) return setError(t("deleteFailed", { reason: why }));
    props.onDeleted(key.id);
  };
  return (
    <li class="tool-key" data-part="quota-key">
      <span class="tool-key-icon" aria-hidden="true">
        <Icon name="key" size={14} />
      </span>
      <span class="tool-key-name">
        <span class="tool-key-label">{name}</span>
        <span class="mono muted tool-key-masked">{key.masked}</span>
      </span>
      {key.source === "home" && (
        <div class="tool-key-actions">
          <StateChip tone="info">{t("fromHome")}</StateChip>
        </div>
      )}
      {key.source !== "home" && !confirming && (
        <div class="tool-key-actions">
          <Button size="small" onClick={show}>
            {t("show")}
          </Button>
          <Button size="small" onClick={() => setConfirming(true)}>
            {t("delete")}
          </Button>
        </div>
      )}
      {confirming && (
        <div class="tool-key-confirm confirm">
          <span class="confirm-question" id={questionId}>
            {t("ask", { name })}
          </span>
          <Button size="small" variant="danger" busy={deleting} describedBy={questionId} onClick={remove}>
            {t("confirmDelete")}
          </Button>
          <Button size="small" describedBy={questionId} onClick={() => setConfirming(false)}>
            {t("cancel")}
          </Button>
        </div>
      )}
      {error && <Notice tone="danger">{p.text(error)}</Notice>}
    </li>
  );
}

export function OutsideTools() {
  const { api } = useKit();
  const p = usePrivacy();
  const status = useRef(0);
  const source = useLoad("quotaSource", async () => {
    const reply = await api.quotaSource();
    status.current = reply.status;
    return reply;
  });
  const keys = useLoad("quotaKeys", api.quotaKeys);
  const [adding, setAdding] = useState(false);
  const [made, setMade] = useState<MadeKey[]>([]);
  const changed = () => {
    source.reload();
    keys.reload();
  };
  if (!source.data && (source.phase !== "failed" || status.current === 404)) return null;
  const used =
    source.phase === "failed" ||
    source.data?.tools.some((tool) => tool.installed || tool.connected) ||
    (keys.data?.keys.length ?? 0) > 0;
  const addMade = (key: MadeKey) => setMade((list) => [...list.filter((k) => k.id !== key.id), key]);
  return (
    <Fold part="outside-tools" title={t("title")} about={t("about")} open={used}>
      <div class="tools-list tools-outside">
        <div class="tool-rows">
          {source.data?.tools.map((tool) => (
            <OutsideToolRow key={tool.id} tool={tool} onChanged={changed} />
          ))}
        </div>
        <div class="tools-card-body">
          <div class="tools-card-title">
            <h3 class="tools-heading">{t("other")}</h3>
            <p class="tools-subtitle muted" title={t("otherWhere")}>
              {t("otherHint")}
            </p>
          </div>
          {source.data && <Address url={source.data.url} />}
          {source.phase === "failed" && !source.data && <Notice tone="danger">{t("sourceFailed")}</Notice>}
          {made.map((key) => (
            <FreshKey
              key={key.id}
              value={key.value}
              name={key.label ? p.id(key.label) : undefined}
              onClose={() => setMade((all) => all.filter((k) => k.id !== key.id))}
            />
          ))}
          {adding ? (
            <NewQuotaKey
              onCancel={() => setAdding(false)}
              onMade={(key) => {
                addMade(key);
                setAdding(false);
                keys.reload();
              }}
            />
          ) : (
            <div class="actions">
              <Button size="small" onClick={() => setAdding(true)} icon="plus">
                {t("newKey")}
              </Button>
            </div>
          )}
        </div>
        <Phases
          load={keys}
          loading={t("loadingKeys")}
          failed={{ title: t("keysFailed") }}
          isEmpty={(data) => data.keys.length === 0}
          empty={<p class="tools-none">{t("noKeys")}</p>}
        >
          {(data) => (
            <ul class="tool-keys" aria-label={t("keys")}>
              {data.keys.map((item) => (
                <QuotaKeyRow
                  key={item.id}
                  item={item}
                  onShown={addMade}
                  onDeleted={(id) => {
                    setMade((all) => all.filter((k) => k.id !== id));
                    changed();
                  }}
                  onChanged={changed}
                />
              ))}
            </ul>
          )}
        </Phases>
      </div>
    </Fold>
  );
}
