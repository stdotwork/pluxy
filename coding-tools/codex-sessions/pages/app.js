import { connect } from "./pluxy-page.js";

const PAGE_SIZE = 50;
const t = {
  title: "Codex Session Management",
  description:
    "Codex's local sessions on this computer, read-only. Showing a session's messages, exporting one, or opening its file in another app, asks you each time.",
  refresh: "Refresh",
  total: "Total sessions",
  active: "Active",
  archived: "Archived",
  database: "Database source",
  databaseMissing: "No session database found",
  loadFailed: "Failed to load Codex sessions: {error}",
  localSessions: "Local sessions",
  pageDescription: "Page {page} · up to {size} items per page",
  loading: "Scanning local sessions…",
  empty: "No Codex sessions were found.",
  untitled: "Untitled session",
  noProject: "No project path",
  noProvider: "Unknown provider",
  noTime: "Unknown update time",
  previousPage: "Previous page",
  nextPage: "Next page",
  warnings: "Warnings",
  codexHome: "Codex home",
  codexHomeCustom: "set here",
  codexHomeDefault: "the default",
  codexHomeSave: "Use this folder",
  codexHomeReset: "Use the default",
  settingsFailed: "Failed to save the Codex home: {error}",
  backToList: "Back to Sessions",
  metadata: "Session Metadata",
  sessionTitle: "Session Title",
  workspace: "Workspace (CWD)",
  model: "Model",
  provider: "Model Provider",
  archivedStatus: "Archived Status",
  isArchived: "Archived",
  isNotArchived: "Active (Not Archived)",
  rolloutPath: "Rollout File",
  dbPath: "SQLite Database",
  totalLines: "Total Lines",
  messagesCount: "Messages",
  userTurns: "User Turns",
  assistantTurns: "Assistant Turns",
  toolExecutions: "Tool Calls",
  reasoningTurns: "Reasoning Blocks",
  fileSize: "File Size",
  filterAll: "All Roles",
  userRole: "User",
  assistantRole: "Assistant",
  toolRole: "Tool",
  reasoningRole: "Reasoning",
  lineNumber: "#Line {line}",
  truncated: "Cut here: the message is longer than 8 KiB.",
  loadMore: "Show more messages",
  loadingMore: "Loading messages…",
  detailFailed: "Failed to load session context: {error}",
  emptyMessages: "No conversational messages found in this session.",
  exportJsonl: "Export JSONL",
  exporting: "Choose where to save the file…",
  exportSaved: "Saved the session's JSONL ({size}).",
  exportCancelled: "Nothing was saved: the save dialog was cancelled.",
  exportFailed: "Failed to export the session: {error}",
  openLocal: "Open in local app",
  opening: "Waiting for your confirmation to open the file…",
  opened:
    "Asked your desktop to open the session's rollout file. Which app shows it is your desktop's choice for JSON Lines files.",
  openFailed: "The session's file was not opened: {error}",
};

const fill = (s, vars) => s.replace(/\{(\w+)\}/g, (_, k) => String(vars[k] ?? ""));

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "onclick") e.addEventListener("click", v);
    else if (v !== undefined && v !== false) e.setAttribute(k, v === true ? "" : String(v));
  }
  for (const c of children.flat()) {
    if (c === null || c === undefined || c === false) continue;
    e.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return e;
}

const app = document.getElementById("app");
const show = (...nodes) => app.replaceChildren(...nodes.filter((node) => node !== null));
const errorText = (e) => (e && typeof e === "object" && "message" in e ? e.message : String(e));
function when(ms) {
  if (typeof ms !== "number") return t.noTime;
  const date = new Date(ms);
  return Number.isNaN(date.getTime()) ? t.noTime : date.toLocaleString();
}
const size = (n) =>
  n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KiB` : `${(n / (1 << 20)).toFixed(1)} MiB`;

let pluxy;
let offset = 0;
const earlier = [];

function go(n) {
  offset = n;
  return showList();
}

async function call(op, input) {
  return pluxy.call("native.call", { package: pluxy.extension, op, input });
}

async function showList() {
  show(el("p", { class: "muted" }, t.loading));
  let page;
  try {
    page = await call("list", { offset, limit: PAGE_SIZE });
  } catch (e) {
    show(header(), el("p", { class: "error" }, fill(t.loadFailed, { error: errorText(e) })));
    return;
  }
  const stat = (label, value, cls) => el("div", { class: "stat" }, label, el("b", { class: cls }, value));
  const sessions = page.sessions.map((s) =>
    el(
      "li",
      { class: s.archived ? "archived" : "active" },
      el(
        "button",
        { type: "button", onclick: () => showDetail(s.id, s.title || t.untitled) },
        el("strong", {}, s.title || t.untitled),
        " ",
        el("span", { class: "badge" }, s.archived ? t.archived : t.active),
        el("br"),
        el("span", { class: "muted private" }, s.cwd || t.noProject),
        el("br"),
        el("span", { class: "muted" }, `${s.provider || t.noProvider} · ${when(s.updated_ms)}`),
      ),
    ),
  );
  show(
    header(),
    el(
      "div",
      { class: "stats" },
      stat(t.total, page.total),
      stat(t.active, page.active),
      stat(t.archived, page.archived),
      stat(t.database, page.databases[0] ?? t.databaseMissing, "private"),
    ),
    page.warnings.length
      ? el(
          "div",
          { class: "panel warn" },
          el("strong", {}, t.warnings),
          el(
            "ul",
            {},
            page.warnings.map((w) => el("li", {}, w)),
          ),
        )
      : null,
    home(page.codex_home),
    el("h2", {}, t.localSessions),
    el(
      "p",
      { class: "muted" },
      fill(t.pageDescription, { page: earlier.length + 1, size: PAGE_SIZE }),
    ),
    sessions.length ? el("ul", { class: "sessions" }, sessions) : el("p", { class: "muted" }, t.empty),
    el(
      "div",
      { class: "row" },
      el(
        "button",
        {
          type: "button",
          disabled: offset === 0,
          onclick: () => go(earlier.pop() ?? 0),
        },
        t.previousPage,
      ),
      el(
        "button",
        { type: "button", disabled: !page.has_more, onclick: () => {
            earlier.push(offset);
            go(page.offset + page.sessions.length);
          },
        },
        t.nextPage,
      ),
    ),
  );
}

function header() {
  return el(
    "div",
    {},
    el(
      "div",
      { class: "row" },
      el("h1", {}, t.title),
      el("button", { type: "button", onclick: () => showList() }, t.refresh),
    ),
    el("p", { class: "muted" }, t.description),
  );
}

function home(current) {
  const input = el("input", { type: "text", size: 40, "aria-label": t.codexHome });
  input.value = current;
  const message = el("p", { class: "error" });
  const save = async (value) => {
    message.textContent = "";
    try {
      await call("settings", { codex_home: value });
      offset = 0;
      earlier.length = 0;
      await showList();
    } catch (e) {
      message.textContent = fill(t.settingsFailed, { error: errorText(e) });
    }
  };
  return el(
    "div",
    { class: "panel" },
    el("div", { class: "row" }, el("strong", {}, t.codexHome), input),
    el(
      "div",
      { class: "row" },
      el("button", { type: "button", onclick: () => save(input.value.trim()) }, t.codexHomeSave),
      el("button", { type: "button", onclick: () => save("") }, t.codexHomeReset),
    ),
    message,
  );
}

async function showDetail(id, title) {
  const back = el("button", { type: "button", onclick: () => showList() }, t.backToList);
  show(el("div", { class: "row" }, back), el("h1", {}, title), el("p", { class: "muted" }, t.loading));
  let d;
  try {
    d = await call("detail", { id });
  } catch (e) {
    if (!back.isConnected) return;
    show(
      el("div", { class: "row" }, back),
      el("h1", {}, title),
      el("p", { class: "error" }, fill(t.detailFailed, { error: errorText(e) })),
    );
    return;
  }
  if (!back.isConnected) return;
  const row = (label, value, cls) => [el("dt", {}, label), el("dd", { class: cls }, value ?? "")];
  const filter = el(
    "select",
    { "aria-label": t.filterAll },
    [
      ["", t.filterAll],
      ["user", t.userRole],
      ["assistant", t.assistantRole],
      ["tool", t.toolRole],
      ["reasoning", t.reasoningRole],
    ].map(([v, label]) => el("option", { value: v }, label)),
  );
  const list = el("div");
  const empty = el("p", { class: "muted" }, t.emptyMessages);
  const messages = d.messages;
  const appendMessages = (batch) => {
    const role = filter.value;
    for (const m of batch) {
      if (role && m.role !== role) continue;
      list.append(
        el(
          "div",
          { class: `message ${m.role}` },
          el(
            "span",
            { class: "muted" },
            `${m.role} · ${fill(t.lineNumber, { line: m.line })}${m.timestamp ? ` · ${m.timestamp}` : ""}`,
          ),
          el("pre", {}, m.content),
          m.truncated ? el("p", { class: "muted" }, t.truncated) : null,
        ),
      );
    }
    empty.hidden = list.childElementCount > 0;
  };
  let next = d.next_offset;
  const progress = el("span", { role: "status" });
  const more = el(
    "button",
    {
      type: "button",
      hidden: next === null,
      onclick: async () => {
        more.disabled = true;
        progress.className = "muted";
        progress.textContent = t.loadingMore;
        try {
          const page = await call("detail", { id: d.id, offset: next });
          messages.push(...page.messages);
          appendMessages(page.messages);
          next = page.next_offset;
          more.hidden = next === null;
          progress.textContent = "";
        } catch (e) {
          progress.className = "error";
          progress.textContent = fill(t.detailFailed, { error: errorText(e) });
        } finally {
          more.disabled = false;
        }
      },
    },
    t.loadMore,
  );
  const status = el("p", { class: "muted", role: "status" });
  const exportButton = el(
    "button",
    {
      type: "button",
      onclick: async () => {
        exportButton.disabled = true;
        status.setAttribute("class", "muted");
        status.textContent = t.exporting;
        try {
          const r = await call("export", { id: d.id });
          status.textContent =
            r.outcome === "saved" ? fill(t.exportSaved, { size: size(r.size) }) : t.exportCancelled;
        } catch (e) {
          status.setAttribute("class", "error");
          status.textContent = fill(t.exportFailed, { error: errorText(e) });
        } finally {
          exportButton.disabled = false;
        }
      },
    },
    t.exportJsonl,
  );
  const openButton = el(
    "button",
    {
      type: "button",
      onclick: async () => {
        openButton.disabled = true;
        status.setAttribute("class", "muted");
        status.textContent = t.opening;
        try {
          await call("open", { id: d.id });
          status.textContent = t.opened;
        } catch (e) {
          status.setAttribute("class", "error");
          status.textContent = fill(t.openFailed, { error: errorText(e) });
        } finally {
          openButton.disabled = false;
        }
      },
    },
    t.openLocal,
  );
  filter.addEventListener("change", () => {
    list.replaceChildren();
    appendMessages(messages);
  });
  appendMessages(messages);
  show(
    el("div", { class: "row" }, back, exportButton, openButton),
    status,
    el("h1", {}, d.title || t.untitled),
    el(
      "div",
      { class: "panel" },
      el("h2", {}, t.metadata),
      el(
        "dl",
        {},
        row(t.sessionTitle, d.title || t.untitled),
        row(t.workspace, d.cwd || t.noProject, "private"),
        row(t.model, d.model ?? ""),
        row(t.provider, d.provider || t.noProvider),
        row(t.archivedStatus, d.archived ? t.isArchived : t.isNotArchived),
        row(t.rolloutPath, d.rollout ?? "", "private"),
        row(t.dbPath, d.database ?? "", "private"),
      ),
    ),
    el(
      "div",
      { class: "stats" },
      [
        [t.totalLines, d.stats.lines],
        [t.messagesCount, d.stats.messages],
        [t.userTurns, d.stats.user],
        [t.assistantTurns, d.stats.assistant],
        [t.toolExecutions, d.stats.tool],
        [t.reasoningTurns, d.stats.reasoning],
        [t.fileSize, size(d.stats.size)],
      ].map(([label, value]) => el("div", { class: "stat" }, label, el("b", {}, value))),
    ),
    el("div", { class: "row" }, filter),
    list,
    empty,
    el("div", { class: "row" }, more, progress),
  );
}

connect()
  .then((p) => {
    pluxy = p;
    return showList();
  })
  .catch((e) => show(el("p", { class: "error" }, fill(t.loadFailed, { error: errorText(e) }))));
