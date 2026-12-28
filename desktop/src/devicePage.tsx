import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { Info, StateChip } from "../../ui/kit/base";
import { canDo, type Trust, trustAbout } from "../../ui/kit/extensions/catalog";
import { TrustBadge } from "../../ui/kit/extensions/look";
import { Phases } from "../../ui/kit/parts";
import { usePageRefresh } from "../../ui/kit/refresh";
import type { PageDef } from "../../ui/kit/shell";
import { strings } from "../../ui/kit/strings";
import {
  Button,
  ConfirmButton,
  Empty,
  Facts,
  List,
  type Loaded,
  Notice,
  PageHead,
  useAction,
  useLoad,
  when,
} from "../../ui/kit/ui";
import { Section } from "./clientPage";
import {
  type AccessGrant,
  access,
  type DeviceCatalog,
  type DevicePackage,
  type DeviceRegistry,
  type DeviceRelease,
  type DeviceSigner,
  type DeviceTrust,
  device,
} from "./device";
import { askFirst } from "./pageBits";

const t = strings("addons", {
  title: "Add-ons",
  reading: "Reading add-ons…",
  readFailed: "Could not read the add-ons on this computer",
  about:
    "Add-ons add pages and coding-tool connections to this app. They run on this computer, apart from pluxy's own extensions.",
  installFile: "Install from file…",
  safeMode:
    "Safe mode is on: add-on pages and coding-tool add-ons are paused. Turn off or remove the one that caused trouble, then quit the app and open it again the usual way.",
  installed: "Installed",
  name: "Name",
  version: "Version",
  trust: "Trust",
  state: "State",
  off: "Turned off",
  none: "No add-ons installed on this computer.",
  close: "Close",
  toolKind: "Coding-tool add-on",
  toolKindAbout: "Runs as its own program on this computer, as you.",
  toolConfirmAbout: "Turning it on opens a confirmation window that says who made it and what it can do.",
  pageKind: "Page add-on",
  pageKindAbout: "Its pages get no settings, files or tools unless you allow them.",
  fromSource: "From {source}",
  fromFile: "Installed from a file",
  turnOn: "Turn on",
  turnOff: "Turn off",
  allowTools: "Allow tool access…",
  removeTools: "Remove tool access",
  toolsAbout: "Its pages ask to use coding-tool add-ons. pluxy blocks that until you allow it.",
  toolsAllowed: "Its pages may use coding-tool add-ons.",
  toolsBlocked: "Its pages ask to use coding-tool add-ons, but only verified add-ons may.",
  goBack: "Go back to {version}",
  remove: "Remove",
  files: "Files",
  approved: "Publisher approved",
  notApproved: "Publisher not approved",
  approve: "Approve publisher…",
  cannotGive: "Files cannot be given to this add-on: {why}",
  unsigned: "it is not signed.",
  signatureUnusable: "its signature cannot be used for files.",
  chooseFile: "Choose a file…",
  chooseFolder: "Choose a folder…",
  chooseAgain: "Choose again…",
  removeFile: "Remove",
  untilQuit: "Until the app quits",
  changed: "File changed",
  otherVersion: "Given to another version",
  sendWarning: "An add-on's pages can send what they read anywhere they can reach.",
  technical: "Technical details",
  digest: "Digest",
  installedOn: "Installed",
  formats: "Formats",
  formatsValue: "manifest {manifest}, app {app}, pages {ui}; host contract {host}",
  pages: "Pages",
  asksFiles: "Asks for files",
  signer: "Signer",
  signerValue: "{publisher} key {key}",
  signerKey: "Public key",
  signerSource: "Signer's source",
  operations: "Operations",
  imports: "Uses",
  importValue: "{package} (contract {contract}, {required}): {operations}",
  required: "required",
  optional: "optional",
  exports: "Offers",
  exportsValue: "contract {contract}: {operations}",
  lastGood: "Copy kept before",
  available: "Available to install",
  checking: "Checking add-on sources…",
  couldNotRead: "Could not read {source}: {reason}",
  noSources: "No add-on sources are set up.",
  allInstalled: "Everything these sources offer is installed.",
  install: "Install",
  update: "Update to {version}",
  updateFiles: "Update bundled files",
  blocked: "Blocked",
  source: "Source",
});

function sourceText(p: DevicePackage): string {
  if (p.source.kind === "local") return t("fromFile");
  return t("fromSource", { source: p.source.index ? `${p.source.name} (${p.source.index})` : p.source.name });
}

export function kitTrust(trust: DeviceTrust, signer?: DeviceSigner | null): Trust {
  if (trust === "bundled") return { tier: "bundled" };
  if (trust === "verified")
    return { tier: "verified", signer: signer?.publisher, official: signer?.publisher === "pluxy" };
  return { tier: "unverified" };
}

const unverifiedProgramAbout = () =>
  canDo({ kinds: [], permissions: [], trust: { tier: "unverified" }, known: true })[0];

const isOn = (p: DevicePackage) => p.enabled && (p.tier !== "native" || p.authorized);

const stateChip = (p: DevicePackage) => (isOn(p) ? "" : <StateChip tone="muted">{t("off")}</StateChip>);

const trustCell = (trust: Trust) => (trust.tier === "bundled" ? "" : <TrustBadge trust={trust} />);

function technicalFacts(r: DeviceRelease, p: DevicePackage): [string, ComponentChildren][] {
  return [
    [t("version"), <span class="mono">{r.version}</span>],
    [t("digest"), <span class="mono">{r.sha256.slice(0, 16)}</span>],
    [t("installedOn"), when(r.installed_at)],
    [
      t("formats"),
      t("formatsValue", {
        manifest: r.manifest_version,
        app: r.app_version,
        ui: r.ui_version ?? "-",
        host: r.host_versions.join(", "),
      }),
    ],
    [t("pages"), r.pages.map((x) => x.title).join(", ") || undefined],
    [t("asksFiles"), r.resources.join(", ") || undefined],
    [
      t("signer"),
      r.signer ? t("signerValue", { publisher: r.signer.publisher, key: r.signer.key_id }) : undefined,
    ],
    [t("signerKey"), r.signer && <span class="mono">{r.signer.public_key}</span>],
    [t("signerSource"), r.signer && <span class="mono">{r.signer.source}</span>],
    [
      t("operations"),
      r.operations.map(([id, what, effect]) => `${id}: ${what} (${effect})`).join("; ") || undefined,
    ],
    [
      t("imports"),
      r.imports
        .map((i) =>
          t("importValue", {
            package: i.package,
            contract: i.contract.join(", "),
            required: t(i.required ? "required" : "optional"),
            operations: i.operations.join(", "),
          }),
        )
        .join("; ") || undefined,
    ],
    [
      t("exports"),
      r.exports
        ? t("exportsValue", { contract: r.exports.contract, operations: r.exports.operations.join(", ") })
        : undefined,
    ],
    [t("lastGood"), p.last_good && <span class="mono">{p.last_good.version}</span>],
  ];
}

function Files(props: { p: DevicePackage }) {
  const { p } = props;
  const grants = useLoad("appAccess", access.list);
  const act = useAction(grants.reload);
  const signer = p.active.signer?.access ? p.active.signer : null;
  if (p.active.declared.length === 0) return null;
  const mine = (grants.data?.grants ?? []).filter((g) => g.package === p.id);
  const rows = p.active.declared
    .map((r) => ({ r, g: mine.find((x) => x.resource === r.id) }))
    .filter(({ g }) => signer?.approved || g);
  return (
    <div class="addon-block">
      <h4>{t("files")}</h4>
      {signer ? (
        <p class="addon-line">
          <StateChip tone={signer.approved ? "good" : "warn"}>
            {signer.approved ? t("approved") : t("notApproved")}
          </StateChip>
          <span class="muted">{t("signerValue", { publisher: signer.publisher, key: signer.key_id })}</span>
          {!signer.approved && (
            <Button disabled={act.busy} onClick={() => act.run(askFirst(() => access.approveSigner(p.id)))}>
              {t("approve")}
            </Button>
          )}
        </p>
      ) : (
        <p class="muted">{t("cannotGive", { why: t(p.active.signer ? "signatureUnusable" : "unsigned") })}</p>
      )}
      {rows.length > 0 && (
        <ul class="addon-grants">
          {rows.map(({ r, g }) => (
            <li key={r.id}>
              <span class="mono">{r.id}</span>
              {g && (
                <span class="mono addon-path">
                  {g.selected === g.target ? g.selected : `${g.selected} → ${g.target}`}
                </span>
              )}
              {g?.changed ? (
                <StateChip tone="bad">{t("changed")}</StateChip>
              ) : g && g.sha256 !== p.active.sha256 ? (
                <StateChip tone="warn">{t("otherVersion")}</StateChip>
              ) : (
                g?.session_only && <StateChip tone="muted">{t("untilQuit")}</StateChip>
              )}
              <span class="actions">
                {signer?.approved && (
                  <Button
                    disabled={act.busy}
                    onClick={() => act.run(askFirst(() => access.grant(p.id, r.id)))}
                  >
                    {g ? t("chooseAgain") : t(r.kind === "file" ? "chooseFile" : "chooseFolder")}
                  </Button>
                )}
                {g && (
                  <Button
                    variant="quiet"
                    disabled={act.busy}
                    label={`${t("removeFile")} ${r.id}`}
                    onClick={() => act.run(() => access.revoke((g as AccessGrant).id))}
                  >
                    {t("removeFile")}
                  </Button>
                )}
              </span>
            </li>
          ))}
        </ul>
      )}
      {signer?.approved && <p class="muted">{t("sendWarning")}</p>}
      {(grants.error ?? act.error) && <Notice tone="danger">{grants.error ?? act.error}</Notice>}
      {grants.data?.warning && <Notice tone="warn">{grants.data.warning}</Notice>}
    </div>
  );
}

function AddonDetail(props: { p: DevicePackage; onClose: () => void; onChanged: () => void }) {
  const { p } = props;
  const ref = useRef<HTMLElement>(null);
  useLayoutEffect(() => ref.current?.focus(), [p.id]);
  const tool = p.tier === "native";
  const trust = kitTrust(p.trust, p.active.signer);
  const unchecked = tool && p.trust === "unverified";
  const usesTools = p.tier === "web" && p.active.imports.length > 0;
  const act = useAction(props.onChanged);
  const remove = useAction(() => {
    props.onClose();
    props.onChanged();
  });
  return (
    <section
      class="addon-detail"
      aria-label={p.id}
      tabIndex={-1}
      ref={ref}
      onKeyDown={(e) => {
        if (e.key === "Escape" && !e.defaultPrevented) props.onClose();
      }}
    >
      <header class="addon-detail-head">
        <h3 class="mono">{p.id}</h3>
        <Button variant="ghost" label={t("close")} onClick={props.onClose}>
          ✕
        </Button>
      </header>
      <div class="addon-block">
        <p class="addon-line">
          <strong>{t(tool ? "toolKind" : "pageKind")}</strong>
          {tool && p.trust !== "bundled" && !isOn(p) && (
            <Info label={t(tool ? "toolKind" : "pageKind")}>{t("toolConfirmAbout")}</Info>
          )}
        </p>
        {!unchecked && <p class="addon-about">{t(tool ? "toolKindAbout" : "pageKindAbout")}</p>}
        {unchecked && <p>{unverifiedProgramAbout()}</p>}
        <p class="addon-line">
          <TrustBadge trust={trust} />
          {p.trust === "unverified" ? null : <Info label={t("trust")}>{trustAbout(trust, "add-on")}</Info>}
        </p>
        {p.trust === "unverified" && <p>{trustAbout(trust, "add-on")}</p>}
        <p class="muted">{sourceText(p)}</p>
        {usesTools && (
          <p class="muted">
            {t(p.trust !== "verified" ? "toolsBlocked" : p.imports_allowed ? "toolsAllowed" : "toolsAbout")}
          </p>
        )}
      </div>
      {(act.error ?? remove.error) && <Notice tone="danger">{act.error ?? remove.error}</Notice>}
      <div class="actions">
        <Button
          variant={isOn(p) ? "quiet" : "primary"}
          disabled={act.busy}
          onClick={() => act.run(askFirst(() => device.setEnabled(p.id, !isOn(p))))}
        >
          {isOn(p) ? t("turnOff") : t("turnOn")}
        </Button>
        {usesTools && p.trust === "verified" && (
          <Button
            disabled={act.busy}
            onClick={() => act.run(askFirst(() => device.setImports(p.id, !p.imports_allowed)))}
          >
            {p.imports_allowed ? t("removeTools") : t("allowTools")}
          </Button>
        )}
        {p.last_good && (
          <Button disabled={act.busy} onClick={() => act.run(() => device.rollback(p.id))}>
            {t("goBack", { version: p.last_good.version })}
          </Button>
        )}
        <ConfirmButton
          disabled={act.busy || remove.busy}
          onConfirm={() => remove.run(() => device.remove(p.id))}
        >
          {t("remove")}
        </ConfirmButton>
      </div>
      {p.tier === "web" && <Files p={p} />}
      <details class="page-details">
        <summary>{t("technical")}</summary>
        <Facts rows={technicalFacts(p.active, p)} />
      </details>
    </section>
  );
}

interface Offer {
  id: string;
  version: string;
  registry: string;
  url: string;
  trust: DeviceTrust;
  refused?: string;
  action: string;
}

function Available(props: {
  registries: Loaded<DeviceRegistry[]>;
  catalog: Loaded<DeviceCatalog>;
  onInstalled: () => void;
}) {
  const { registries, catalog } = props;
  const install = useAction(props.onInstalled);
  const fresh =
    catalog.phase === "ready" && !catalog.loading && registries.phase === "ready" && !registries.loading;
  const offers: Offer[] = [];
  for (const r of registries.data ?? []) {
    for (const p of r.packages) {
      const latest = p.versions[0];
      const installed = catalog.data?.packages.find((i) => i.id === p.id);
      const current = installed?.source.kind === "registry" && installed.source.index === r.url;
      if (!latest || (installed && !current)) continue;
      const sameVersion = installed?.active.version === latest;
      if (sameVersion) {
        if (!fresh || r.error || p.trust !== "bundled") continue;
        const sha = p.bundled_sha256;
        if (!sha || !installed.active.sha256 || installed.active.sha256 === sha) continue;
      }
      offers.push({
        id: p.id,
        version: latest,
        registry: r.name,
        url: r.url,
        trust: p.trust,
        refused: p.refused,
        action: sameVersion ? t("updateFiles") : installed ? t("update", { version: latest }) : t("install"),
      });
    }
  }
  const broken = (registries.data ?? []).filter((r) => r.error);
  return (
    <Section title={t("available")}>
      <div class="addon-section-body">
        {registries.phase === "loading" && (
          <p class="muted" role="status">
            {t("checking")}
          </p>
        )}
        {registries.error && <Notice tone="danger">{registries.error}</Notice>}
        {broken.map((r) => (
          <Notice key={r.name} tone="warn">
            {t("couldNotRead", { source: r.name, reason: r.error ?? "" })}
          </Notice>
        ))}
        {install.error && <Notice tone="danger">{install.error}</Notice>}
        {registries.data?.length === 0 ? (
          <p class="muted">{t("noSources")}</p>
        ) : fresh && registries.data && offers.length === 0 ? (
          broken.length === 0 && <p class="muted">{t("allInstalled")}</p>
        ) : (
          offers.length > 0 && (
            <List<Offer>
              label={t("available")}
              items={offers}
              id={(o) => `${o.registry}:${o.id}`}
              columns={[
                { label: t("name"), value: (o) => o.id, mono: true },
                { label: t("version"), value: (o) => o.version, mono: true },
                { label: t("trust"), value: (o) => trustCell(kitTrust(o.trust)) },
                { label: t("source"), value: (o) => o.registry },
                {
                  label: "",
                  value: (o) =>
                    o.refused ? (
                      <span class="addon-blocked">
                        <strong>{t("blocked")}</strong>
                        <span class="muted">{o.refused}</span>
                      </span>
                    ) : (
                      <Button
                        disabled={install.busy}
                        onClick={() => install.run(() => device.install(o.registry, o.id, o.version))}
                      >
                        {o.action}
                      </Button>
                    ),
                },
              ]}
            />
          )
        )}
      </div>
    </Section>
  );
}

export function DevicePage(props: { onChanged: () => void }) {
  usePageRefresh();
  const catalog = useLoad("appExtensions", device.list);
  const registries = useLoad("registries", device.registries);
  const [selected, setSelected] = useState<string>();
  const changed = () => {
    catalog.reload();
    registries.reload();
    props.onChanged();
  };
  const file = useAction(changed);
  const list = catalog.data?.packages ?? [];
  const chosen = list.find((p) => p.id === selected);
  return (
    <>
      <PageHead
        title={t("title")}
        actions={
          <Button
            variant="primary"
            disabled={file.busy}
            onClick={() => file.run(askFirst(device.installFile))}
          >
            {t("installFile")}
          </Button>
        }
      />
      <Phases
        load={catalog}
        loading={t("reading")}
        failed={{ title: t("readFailed") }}
        isEmpty={() => false}
        empty={null}
      >
        {(c) => (
          <div class="addons">
            {c.safe_mode && <Notice tone="warn">{t("safeMode")}</Notice>}
            {c.warning && <Notice tone="warn">{c.warning}</Notice>}
            {file.error && <Notice tone="danger">{file.error}</Notice>}
            <Section title={t("installed")} about={t("about")}>
              <div class="addon-section-body">
                {list.length === 0 ? (
                  <Empty>{t("none")}</Empty>
                ) : (
                  <List<DevicePackage>
                    label={t("installed")}
                    items={list}
                    id={(p) => p.id}
                    selected={selected}
                    onSelect={setSelected}
                    columns={[
                      { label: t("name"), value: (p) => p.id, mono: true },
                      { label: t("version"), value: (p) => p.active.version, mono: true },
                      { label: t("trust"), value: (p) => trustCell(kitTrust(p.trust)) },
                      { label: t("state"), value: stateChip },
                    ]}
                  />
                )}
                {chosen && (
                  <AddonDetail
                    key={`${chosen.id} ${chosen.active.sha256} ${chosen.enabled} ${chosen.authorized} ${chosen.imports_allowed} ${chosen.active.signer?.approved}`}
                    p={chosen}
                    onClose={() => setSelected(undefined)}
                    onChanged={changed}
                  />
                )}
              </div>
            </Section>
            <Available registries={registries} catalog={catalog} onInstalled={changed} />
          </div>
        )}
      </Phases>
    </>
  );
}

export const devicePage = (onChanged: () => void): PageDef => ({
  id: "device",
  title: t("title"),
  render: () => <DevicePage onChanged={onChanged} />,
});
