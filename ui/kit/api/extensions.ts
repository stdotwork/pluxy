import type { Host } from "../host";
import { seg } from "./path";

export interface UIPage {
  id: string;
  title: string;
  short: string;
  url: string;
}

export interface UIExtension {
  id: string;
  version: string;
  permissions: string[];
  pages: UIPage[];
  config: boolean;
}

export interface UI {
  pages_origin?: string;
  pages_error?: string;
  extensions: UIExtension[];
}

export interface SettingField {
  type: "string" | "integer" | "number" | "boolean";
  title?: string;
  description?: string;
  default?: unknown;
  enum?: string[];
  minLength?: number;
  maxLength?: number;
  minimum?: number;
  maximum?: number;
  writeOnly?: boolean;
}

export interface SettingsSchema {
  type: "object";
  properties: Record<string, SettingField>;
  required?: string[];
}

export interface SettingsValues {
  values: Record<string, unknown>;
  set: string[];
}

export interface Settings extends SettingsValues {
  schema: SettingsSchema;
}

export interface Command {
  name: string;
  summary: string;
  usage?: string;
  package: string;
  package_title: string;
  timeout_seconds: number;
}

export interface CommandsReply {
  commands: Command[];
}

export interface CommandRunRequest {
  package?: string;
  command: string;
  args: string[];
  tty?: boolean;
}

export interface CommandFailure {
  code: string;
  message: string;
}

export interface CommandResult {
  package: string;
  command: string;
  exit_code: number;
  out: string;
  err: string;
  truncated?: boolean;
  failed?: CommandFailure;
}

export type CommandOutput =
  | { type: "start"; package?: string; command?: string }
  | { type: "out" | "err"; text?: string }
  | { type: "exit"; code?: number }
  | { type: "error"; error: CommandFailure };

export function isCommandOutput(value: unknown): value is CommandOutput {
  if (typeof value !== "object" || value === null || !("type" in value)) return false;
  const { type } = value;
  if (type === "start")
    return (
      (!("package" in value) || typeof value.package === "string") &&
      (!("command" in value) || typeof value.command === "string")
    );
  if (type === "out" || type === "err") return !("text" in value) || typeof value.text === "string";
  if (type === "exit") return !("code" in value) || typeof value.code === "number";
  if (type === "error")
    return (
      "error" in value &&
      typeof value.error === "object" &&
      value.error !== null &&
      "code" in value.error &&
      typeof value.error.code === "string" &&
      "message" in value.error &&
      typeof value.error.message === "string"
    );
  return false;
}

const RUN_COMMAND = "/extensions/commands/run";

export const extensionsApi = (host: Host) => {
  const stream = host.stream?.bind(host);
  return {
    ui: () => host.call<UI>("GET", "/ui"),
    commands: () => host.call<CommandsReply>("GET", "/extensions/commands"),
    runCommand: (request: CommandRunRequest) =>
      host.call<CommandResult>("POST", RUN_COMMAND, { ...request, stream: false }),
    streamCommand:
      stream &&
      ((request: CommandRunRequest, on: (line: CommandOutput) => void, signal: AbortSignal) =>
        stream(
          RUN_COMMAND,
          { ...request, stream: true },
          (line) => {
            if (isCommandOutput(line)) on(line);
          },
          signal,
        )),
    settings: (id: string) => host.call<Settings>("GET", `/extensions/${seg(id)}/config`),
    changeSettings: (id: string, values: Record<string, unknown>) =>
      host.call<Settings>("PATCH", `/extensions/${seg(id)}/config`, { values }),
  };
};
