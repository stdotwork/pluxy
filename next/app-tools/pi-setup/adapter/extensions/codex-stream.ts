import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, realpathSync, statSync, writeFileSync } from "node:fs";
import { createRequire, isBuiltin } from "node:module";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import type { Api, AssistantMessageEventStream, Context, Model, SimpleStreamOptions } from "@earendil-works/pi-ai";
import { getPackageDir } from "@earendil-works/pi-coding-agent";

export const PLUXY_CODEX_API = "pluxy-codex-responses" as const;

export type PluxyCodexStreamSimple = (
	model: Model<Api>,
	context: Context,
	options?: SimpleStreamOptions,
) => AssistantMessageEventStream;

export type CloseCodexWebSocketSessions = (sessionId?: string) => void;

export type PluxyCodexStreams = {
	streamSimple: PluxyCodexStreamSimple;
	stream: PluxyCodexStreamSimple;
	rawStreamSimple: PluxyCodexStreamSimple;
	rawStream: PluxyCodexStreamSimple;
	api: typeof PLUXY_CODEX_API;
	closeOpenAICodexWebSocketSessions: CloseCodexWebSocketSessions;
};

export interface PluxyCodexStreamOptions {
	shouldUseFast?: (model: Model<Api>) => boolean;
}

type PayloadHook = NonNullable<SimpleStreamOptions["onPayload"]>;

interface TranscriptMessage {
	role?: string;
	content?: unknown;
	sections?: Record<string, string | null | undefined>;
	toolsAdded?: unknown[];
	toolsRemoved?: Array<{ name: string }>;
	[key: string]: unknown;
}

function extractContentText(content: unknown): string {
	if (typeof content === "string") return content.trim();
	if (Array.isArray(content)) {
		return content
			.filter((b) => b && typeof b === "object" && b.type === "text" && typeof b.text === "string")
			.map((b) => b.text.trim())
			.filter(Boolean)
			.join("\n");
	}
	return "";
}

export function adaptTranscriptContext(context: Context | { messages?: unknown[]; [key: string]: unknown }): Context {
	if (!context || !Array.isArray(context.messages)) {
		return context as Context;
	}

	const rawMessages = context.messages as TranscriptMessage[];
	const hasSystemMessage = rawMessages.some((m) => m && m.role === "system");

	if (!hasSystemMessage) {
		return context as Context;
	}

	let leadingText = "";
	const sections = new Map<string, string>();
	const toolsMap = new Map<string, unknown>();

	if (Array.isArray(context.tools)) {
		for (const tool of context.tools) {
			if (tool && typeof tool === "object" && "name" in tool && typeof tool.name === "string") {
				toolsMap.set(tool.name, tool);
			}
		}
	}

	const nonSystemMessages: unknown[] = [];

	for (const msg of rawMessages) {
		if (!msg || typeof msg !== "object") continue;

		if (msg.role === "system") {
			const text = extractContentText(msg.content);
			if (text) {
				leadingText = leadingText ? `${leadingText}\n\n${text}` : text;
			}
			if (msg.sections && typeof msg.sections === "object") {
				for (const [name, sectionText] of Object.entries(msg.sections)) {
					if (sectionText === null || sectionText === undefined) {
						sections.delete(name);
					} else if (typeof sectionText === "string" && sectionText.trim()) {
						sections.set(name, sectionText.trim());
					}
				}
			}
			if (Array.isArray(msg.toolsRemoved)) {
				for (const tool of msg.toolsRemoved) {
					if (tool && typeof tool.name === "string") {
						toolsMap.delete(tool.name);
					}
				}
			}
			if (Array.isArray(msg.toolsAdded)) {
				for (const tool of msg.toolsAdded) {
					if (tool && typeof tool === "object" && "name" in tool && typeof tool.name === "string") {
						toolsMap.set(tool.name, tool);
					}
				}
			}
		} else {
			nonSystemMessages.push(msg);
		}
	}

	const sectionParts = [...sections.values()];
	const extractedSystemPrompt = [leadingText, ...sectionParts].filter(Boolean).join("\n\n");
	const finalSystemPrompt =
		extractedSystemPrompt || (typeof context.systemPrompt === "string" ? context.systemPrompt : undefined);
	const finalTools =
		toolsMap.size > 0
			? [...toolsMap.values()]
			: Array.isArray(context.tools) && context.tools.length > 0
				? context.tools
				: undefined;

	return {
		...(context as Record<string, unknown>),
		systemPrompt: finalSystemPrompt,
		tools: finalTools as Context["tools"],
		messages: nonSystemMessages as Context["messages"],
	};
}

export function ensureTranscriptContext(context: Context | { messages?: unknown[]; [key: string]: unknown }): Context {
	if (!context || !Array.isArray(context.messages)) return context as Context;
	const hasSystemMessage = (context.messages as Array<{ role?: string }>).some((m) => m && m.role === "system");
	if (hasSystemMessage) return context as Context;

	const hasSystemPrompt = typeof context.systemPrompt === "string" && context.systemPrompt.length > 0;
	const hasTools = Array.isArray(context.tools) && context.tools.length > 0;
	if (!hasSystemPrompt && !hasTools) return context as Context;

	return {
		...(context as Record<string, unknown>),
		messages: [
			{
				role: "system",
				content: context.systemPrompt ?? "",
				...(hasTools ? { toolsAdded: context.tools } : {}),
				timestamp: 0,
			},
			...context.messages,
		] as Context["messages"],
	};
}

export function supportsTranscriptSource(source: string): boolean {
	return source.includes("resolveTranscriptTools") || source.includes("resolveTranscript");
}

export function adaptContextForModule(
	context: Context | { messages?: unknown[]; [key: string]: unknown },
	supportsTranscript: boolean,
): Context {
	return supportsTranscript ? ensureTranscriptContext(context) : adaptTranscriptContext(context);
}

export function withPriorityServiceTier(payload: unknown): unknown {
	if (!payload || typeof payload !== "object" || Array.isArray(payload)) {
		return payload;
	}
	return {
		...(payload as Record<string, unknown>),
		service_tier: "priority",
	};
}

export async function applyFastPayloadHook(
	payload: unknown,
	model: Model<Api>,
	onPayload?: PayloadHook,
): Promise<unknown> {
	const fastPayload = withPriorityServiceTier(payload);
	const nextPayload = await onPayload?.(fastPayload, model);
	return nextPayload === undefined ? fastPayload : nextPayload;
}

export function wrapStreamSimpleForFast(
	streamSimple: PluxyCodexStreamSimple,
	shouldUseFast?: (model: Model<Api>) => boolean,
): PluxyCodexStreamSimple {
	return (model, context, streamOptions) => {
		if (!shouldUseFast?.(model)) {
			return streamSimple(model, context, streamOptions);
		}
		return streamSimple(model, context, {
			...streamOptions,
			onPayload: (payload, payloadModel) => applyFastPayloadHook(payload, payloadModel, streamOptions?.onPayload),
		});
	};
}

const EXTRACT_ACCOUNT_ID_PATCH = `function extractAccountId(token) {
    // pluxy accepts plain API keys as well as ChatGPT JWTs.
    // Never throw: missing account id simply means no chatgpt-account-id header.
    try {
        const parts = token.split(".");
        if (parts.length !== 3)
            return "";
        const payload = JSON.parse(atob(parts[1]));
        const accountId = payload?.[JWT_CLAIM_PATH]?.chatgpt_account_id;
        return typeof accountId === "string" && accountId.trim() ? accountId : "";
    }
    catch {
        return "";
    }
}`;

export const MID_CONVO_BASELINE_EFFORT = "medium";

interface MidConvoModelLike {
	compat?: { supportsMidConvoEffort?: boolean };
	thinkingLevelMap?: Record<string, string | null | undefined>;
}

export function resolveConfigurationUpdateEffort(
	model: MidConvoModelLike,
	options?: { reasoningEffort?: string; reasoningSummary?: string },
): string | undefined {
	if (model.compat?.supportsMidConvoEffort !== true || !options?.reasoningEffort) {
		return undefined;
	}
	if (options.reasoningEffort === "none") {
		const offEffort = model.thinkingLevelMap?.off === undefined ? "none" : model.thinkingLevelMap.off;
		return offEffort ?? undefined;
	}
	return model.thinkingLevelMap?.[options.reasoningEffort] ?? options.reasoningEffort;
}

interface WireInputItemLike {
	type?: string;
	role?: string;
	reasoning?: { effort?: unknown };
}

// https://developers.openai.com/api/docs/guides/reasoning#change-reasoning-mid-conversation
export function reshapeConfigurationUpdates<T extends Record<string, unknown>>(body: T): T {
	const input = (body as { input?: unknown }).input;
	if (!Array.isArray(input)) {
		return body;
	}
	const items = input as WireInputItemLike[];
	const firstUpdate = items.find((item) => item?.type === "configuration_update");
	if (!firstUpdate) {
		return body;
	}
	const firstEffort = typeof firstUpdate.reasoning?.effort === "string" ? firstUpdate.reasoning.effort : undefined;

	const ASSISTANT_ITEM_TYPES = new Set([
		"reasoning",
		"message",
		"function_call",
		"custom_tool_call",
		"tool_search_call",
		"web_search_call",
		"programmatic_tool_calling",
	]);
	const isAssistantItem = (item: WireInputItemLike | undefined): boolean => {
		if (!item || item.type === undefined || !ASSISTANT_ITEM_TYPES.has(item.type)) {
			return false;
		}
		return item.type !== "message" || item.role === "assistant" || item.role === undefined;
	};
	const isTurnStart = (item: WireInputItemLike | undefined): boolean =>
		item?.role === "user" || item?.type === "function_call_output" || item?.type === "custom_tool_call_output";
	const isPertinent = (item: WireInputItemLike | undefined): boolean => isTurnStart(item) || isAssistantItem(item);
	const effortOf = (update: WireInputItemLike): string | undefined =>
		typeof update.reasoning?.effort === "string" ? update.reasoning.effort : undefined;

	interface TurnSegment {
		startIndex: number;
		update: WireInputItemLike | undefined;
		answered: boolean;
		toolContinuation: boolean;
		lastToolOutputIndex: number;
		promptBoundaryIndex: number;
	}
	const turns: TurnSegment[] = [];
	let seenFirstUpdate = false;
	let pendingForwardUpdate: WireInputItemLike | undefined;
	let trailingForwardUpdate: WireInputItemLike | undefined;
	let trailingForwardIsTrailing = false;
	const orphanUpdates: Array<{ update: WireInputItemLike; anchorIndex: number }> = [];
	for (let index = 0; index < items.length; index++) {
		const item = items[index];
		const previousPertinent = [...items.slice(0, index)].reverse().find((entry) => isPertinent(entry));
		if (isTurnStart(item) && !(previousPertinent && isTurnStart(previousPertinent))) {
			turns.push({
				startIndex: index,
				update: pendingForwardUpdate,
				answered: false,
				toolContinuation: item?.role !== "user",
				lastToolOutputIndex: -1,
				promptBoundaryIndex: -1,
			});
			pendingForwardUpdate = undefined;
		}
		const currentTurn = turns[turns.length - 1];
		if (currentTurn) {
			if (isAssistantItem(item)) {
				currentTurn.answered = true;
			} else if (currentTurn.toolContinuation && !currentTurn.answered && item?.type !== "configuration_update") {
				if (isTurnStart(item)) {
					currentTurn.lastToolOutputIndex = index;
				}
				currentTurn.promptBoundaryIndex = index;
			}
		}
		if (item?.type !== "configuration_update") {
			continue;
		}
		if (!seenFirstUpdate) {
			seenFirstUpdate = true;
			continue;
		}
		let nextPertinent: WireInputItemLike | undefined;
		for (let scan = index + 1; scan < items.length; scan++) {
			if (isPertinent(items[scan])) {
				nextPertinent = items[scan];
				break;
			}
		}
		if (nextPertinent && isAssistantItem(nextPertinent)) {
			if (currentTurn) {
				currentTurn.update ??= item;
			} else {
				orphanUpdates.push({ update: item, anchorIndex: index });
			}
		} else {
			pendingForwardUpdate = item;
			trailingForwardUpdate = item;
			trailingForwardIsTrailing = items.slice(index + 1).every((entry) => !isPertinent(entry));
		}
	}

	let trackedEffort = firstEffort ?? MID_CONVO_BASELINE_EFFORT;
	const orphanByAnchorIndex = new Map<number, WireInputItemLike>();
	for (const orphan of orphanUpdates) {
		const orphanEffort = effortOf(orphan.update);
		if (orphanEffort !== undefined) {
			trackedEffort = orphanEffort;
		}
		orphanByAnchorIndex.set(orphan.anchorIndex, orphan.update);
	}
	const announcementByIndex = new Map<number, WireInputItemLike>();
	const announcementAfterIndex = new Map<number, WireInputItemLike>();
	let currentEffort = trackedEffort;
	for (const turn of turns) {
		const effort = turn.update ? effortOf(turn.update) : undefined;
		if (effort !== undefined && effort !== currentEffort) {
			if (turn.toolContinuation) {
				const boundaryIndex =
					turn.promptBoundaryIndex !== -1
						? turn.promptBoundaryIndex
						: turn.lastToolOutputIndex !== -1
							? turn.lastToolOutputIndex
							: turn.startIndex;
				announcementAfterIndex.set(boundaryIndex, turn.update!);
			} else {
				announcementByIndex.set(turn.startIndex, turn.update!);
			}
			currentEffort = effort;
		}
	}
	const trailingTarget = [...turns].reverse().find((turn) => !turn.answered);
	let trailingAtEnd = false;
	if (trailingForwardUpdate && trailingForwardIsTrailing) {
		if (trailingTarget && announcementByIndex.get(trailingTarget.startIndex) === trailingForwardUpdate) {
			announcementByIndex.delete(trailingTarget.startIndex);
			let effortBefore = firstEffort ?? MID_CONVO_BASELINE_EFFORT;
			for (const turn of turns) {
				if (turn === trailingTarget) {
					break;
				}
				const announced = announcementByIndex.get(turn.startIndex);
				const announcedEffort = announced ? effortOf(announced) : undefined;
				if (announcedEffort !== undefined) {
					effortBefore = announcedEffort;
				}
			}
			currentEffort = effortBefore;
		}
		const effort = effortOf(trailingForwardUpdate);
		if (effort === undefined || effort !== currentEffort) {
			if (trailingTarget && items[trailingTarget.startIndex]?.role === "user") {
				announcementByIndex.set(trailingTarget.startIndex, trailingForwardUpdate);
			} else {
				trailingAtEnd = true;
			}
		}
	}

	const reshaped: WireInputItemLike[] = [];
	for (let index = 0; index < items.length; index++) {
		const item = items[index];
		if (item?.type === "configuration_update") {
			const orphan = orphanByAnchorIndex.get(index);
			if (orphan) {
				reshaped.push(orphan);
			}
			continue;
		}
		const announced = announcementByIndex.get(index);
		if (announced) {
			reshaped.push(announced);
		}
		reshaped.push(item);
		const announcedAfter = announcementAfterIndex.get(index);
		if (announcedAfter) {
			reshaped.push(announcedAfter);
		}
	}
	if (trailingAtEnd && trailingForwardUpdate) {
		reshaped.push(trailingForwardUpdate);
	}

	const reasoning = (body as { reasoning?: { effort?: unknown } }).reasoning;
	const nextReasoning =
		reasoning && typeof reasoning === "object"
			? { ...reasoning, effort: firstEffort ?? MID_CONVO_BASELINE_EFFORT }
			: { effort: firstEffort ?? MID_CONVO_BASELINE_EFFORT, summary: "auto" };
	return { ...body, input: reshaped, reasoning: nextReasoning };
}

const MID_CONVO_RESOLVER_SNIPPET = `/** Effort to send in configuration_update items, or undefined to send it as reasoning.effort. */
function cpaGetConfigurationUpdateEffort(model, options) {
    if (model.compat?.supportsMidConvoEffort !== true ||
        !options?.reasoningEffort) {
        return undefined;
    }
    if (options.reasoningEffort === "none") {
        // Mirror the Codex adapter: "none" resolves through the off mapping.
        const offEffort = model.thinkingLevelMap?.off === undefined ? "none" : model.thinkingLevelMap.off;
        return offEffort ?? undefined;
    }
    return model.thinkingLevelMap?.[options.reasoningEffort] ?? options.reasoningEffort;
}
// Documented mid-conversation semantics: the first turn's effort becomes the
// fixed request-level reasoning.effort; later changes ride as configuration_update
// items placed immediately before the user message they apply to. The shared
// converter emits one update right before the assistant turn it governed plus
// a trailing one for the current turn, so map each update back to the start
// of its prompt chain (user message or preceding tool outputs), pull a
// trailing update back before the last user message, and drop repeats.
const CPA_CONFIGURATION_UPDATE_REQUEST_EFFORT = ${JSON.stringify(MID_CONVO_BASELINE_EFFORT)};
function cpaReshapeConfigurationUpdates(input) {
    if (!Array.isArray(input)) {
        return { input, firstEffort: undefined };
    }
    const firstUpdate = input.find((item) => item?.type === "configuration_update");
    if (!firstUpdate) {
        return { input, firstEffort: undefined };
    }
    const firstEffort = typeof firstUpdate.reasoning?.effort === "string" ? firstUpdate.reasoning.effort : undefined;
    const ASSISTANT_ITEM_TYPES = new Set(["reasoning", "message", "function_call", "custom_tool_call", "tool_search_call", "web_search_call", "programmatic_tool_calling"]);
    const isAssistantItem = (item) => {
        if (!item || item.type === undefined || !ASSISTANT_ITEM_TYPES.has(item.type)) {
            return false;
        }
        return item.type !== "message" || item.role === "assistant" || item.role === undefined;
    };
    const isTurnStart = (item) => item?.role === "user" || item?.type === "function_call_output" || item?.type === "custom_tool_call_output";
    const isPertinent = (item) => isTurnStart(item) || isAssistantItem(item);
    const effortOf = (update) => typeof update.reasoning?.effort === "string" ? update.reasoning.effort : undefined;
    const turns = [];
    let seenFirstUpdate = false;
    let pendingForwardUpdate;
    let trailingForwardUpdate;
    let trailingForwardIsTrailing = false;
    const orphanUpdates = [];
    for (let index = 0; index < input.length; index++) {
        const item = input[index];
        const previousPertinent = [...input.slice(0, index)].reverse().find((entry) => isPertinent(entry));
        if (isTurnStart(item) && !(previousPertinent && isTurnStart(previousPertinent))) {
            turns.push({ startIndex: index, update: pendingForwardUpdate, answered: false, toolContinuation: item?.role !== "user", lastToolOutputIndex: -1, promptBoundaryIndex: -1 });
            pendingForwardUpdate = undefined;
        }
        const currentTurn = turns[turns.length - 1];
        if (currentTurn) {
            if (isAssistantItem(item)) {
                currentTurn.answered = true;
            }
            else if (currentTurn.toolContinuation && !currentTurn.answered && item?.type !== "configuration_update") {
                if (isTurnStart(item)) {
                    currentTurn.lastToolOutputIndex = index;
                }
                currentTurn.promptBoundaryIndex = index;
            }
        }
        if (item?.type !== "configuration_update") {
            continue;
        }
        if (!seenFirstUpdate) {
            seenFirstUpdate = true;
            continue;
        }
        let nextPertinent;
        for (let scan = index + 1; scan < input.length; scan++) {
            if (isPertinent(input[scan])) {
                nextPertinent = input[scan];
                break;
            }
        }
        if (nextPertinent && isAssistantItem(nextPertinent)) {
            if (currentTurn) {
                currentTurn.update ??= item;
            }
            else {
                orphanUpdates.push({ update: item, anchorIndex: index });
            }
        }
        else {
            pendingForwardUpdate = item;
            trailingForwardUpdate = item;
            trailingForwardIsTrailing = input.slice(index + 1).every((entry) => !isPertinent(entry));
        }
    }
    let trackedEffort = firstEffort ?? CPA_CONFIGURATION_UPDATE_REQUEST_EFFORT;
    const orphanByAnchorIndex = new Map();
    for (const orphan of orphanUpdates) {
        const orphanEffort = effortOf(orphan.update);
        if (orphanEffort !== undefined) {
            trackedEffort = orphanEffort;
        }
        orphanByAnchorIndex.set(orphan.anchorIndex, orphan.update);
    }
    const announcementByIndex = new Map();
    const announcementAfterIndex = new Map();
    let currentEffort = trackedEffort;
    for (const turn of turns) {
        const effort = turn.update ? effortOf(turn.update) : undefined;
        if (effort !== undefined && effort !== currentEffort) {
            if (turn.toolContinuation) {
                const boundaryIndex = turn.promptBoundaryIndex !== -1 ? turn.promptBoundaryIndex : turn.lastToolOutputIndex !== -1 ? turn.lastToolOutputIndex : turn.startIndex;
                announcementAfterIndex.set(boundaryIndex, turn.update);
            }
            else {
                announcementByIndex.set(turn.startIndex, turn.update);
            }
            currentEffort = effort;
        }
    }
    const trailingTarget = [...turns].reverse().find((turn) => !turn.answered);
    let trailingAtEnd = false;
    if (trailingForwardUpdate && trailingForwardIsTrailing) {
        if (trailingTarget && announcementByIndex.get(trailingTarget.startIndex) === trailingForwardUpdate) {
            announcementByIndex.delete(trailingTarget.startIndex);
            let effortBefore = firstEffort ?? CPA_CONFIGURATION_UPDATE_REQUEST_EFFORT;
            for (const turn of turns) {
                if (turn === trailingTarget) {
                    break;
                }
                const announced = announcementByIndex.get(turn.startIndex);
                const announcedEffort = announced ? effortOf(announced) : undefined;
                if (announcedEffort !== undefined) {
                    effortBefore = announcedEffort;
                }
            }
            currentEffort = effortBefore;
        }
        const effort = effortOf(trailingForwardUpdate);
        if (effort === undefined || effort !== currentEffort) {
            if (trailingTarget && input[trailingTarget.startIndex]?.role === "user") {
                announcementByIndex.set(trailingTarget.startIndex, trailingForwardUpdate);
            }
            else {
                trailingAtEnd = true;
            }
        }
    }
    const reshaped = [];
    for (let index = 0; index < input.length; index++) {
        const item = input[index];
        if (item?.type === "configuration_update") {
            const orphan = orphanByAnchorIndex.get(index);
            if (orphan) {
                reshaped.push(orphan);
            }
            continue;
        }
        const announced = announcementByIndex.get(index);
        if (announced) {
            reshaped.push(announced);
        }
        reshaped.push(item);
        const announcedAfter = announcementAfterIndex.get(index);
        if (announcedAfter) {
            reshaped.push(announcedAfter);
        }
    }
    if (trailingAtEnd && trailingForwardUpdate) {
        reshaped.push(trailingForwardUpdate);
    }
    return { input: reshaped, firstEffort };
}`;

export function sharedSupportsConfigurationUpdate(sharedSource: string): boolean {
	return (
		sharedSource.includes('type: "configuration_update"') &&
		sharedSource.includes("options?.configurationUpdateEffort")
	);
}

export function hasNativeMidConvoEffort(source: string): boolean {
	return (
		source.includes("function getConfigurationUpdateEffort(") &&
		source.includes("const configurationUpdateEffort = getConfigurationUpdateEffort(")
	);
}

function patchMidConvoEffort(source: string): string {
	const ANCHORS: Array<[string, string, string]> = [
		[
			"request build",
			"let body = buildRequestBody(model, normalizedContext, options, codexSessionId, grammarToolInputProperties);",
			"let body = buildRequestBody(model, normalizedContext, options, codexSessionId, grammarToolInputProperties, cpaConfigurationUpdateEffort);",
		],
		[
			"buildRequestBody signature",
			"model.compat?.supportsOpenAIGrammarTools ?? false)) {",
			"model.compat?.supportsOpenAIGrammarTools ?? false), cpaConfigurationUpdateEffort) {",
		],
		[
			"message conversion",
			"        toolOptions: { strict: null, supportsStrictMode, supportsOpenAIGrammarTools },\n    });",
			"        toolOptions: { strict: null, supportsStrictMode, supportsOpenAIGrammarTools },\n        configurationUpdateEffort: cpaConfigurationUpdateEffort,\n    });",
		],
		[
			"body input field",
			"        input: messages,",
			"        input: cpaReshapeConfigurationUpdates(messages).input,",
		],
		[
			"reasoning block",
			`        if (effort !== null) {\n            body.reasoning = {\n                effort,`,
			`        if (effort !== null) {\n            body.reasoning = {\n                effort: cpaConfigurationUpdateEffort === undefined ? effort : (cpaReshapeConfigurationUpdates(messages).firstEffort ?? CPA_CONFIGURATION_UPDATE_REQUEST_EFFORT),`,
		],
	];

	for (const [name, anchor] of ANCHORS) {
		if (!source.includes(anchor)) {
			throw new Error(`openai-codex-responses source no longer supports the mid-convo effort patch (${name})`);
		}
	}

	let src = `${source}\n${MID_CONVO_RESOLVER_SNIPPET}\n`;
	const iifeIndex = src.indexOf("    (async () => {");
	const roleIndex = iifeIndex === -1 ? -1 : src.indexOf('role: "assistant"', iifeIndex);
	const roleLineEnd = roleIndex === -1 ? -1 : src.indexOf("\n", roleIndex);
	if (iifeIndex === -1 || roleIndex === -1 || roleLineEnd === -1) {
		throw new Error("openai-codex-responses source no longer supports the mid-convo effort patch (output role)");
	}
	src =
		src.slice(0, iifeIndex) +
		"    const cpaConfigurationUpdateEffort = cpaGetConfigurationUpdateEffort(model, options);\n" +
		src.slice(iifeIndex, roleLineEnd) +
		"\n            ...(cpaConfigurationUpdateEffort === undefined ? {} : { providerThinkingLevel: cpaConfigurationUpdateEffort })," +
		src.slice(roleLineEnd);
	for (const [, anchor, replacement] of ANCHORS) {
		src = src.replace(anchor, replacement);
	}
	return src;
}

const IMPORT_FROM_SPECIFIER = /from\s+(["'])([^"']+)\1/g;

function stripSourceMappingUrl(source: string): string {
	return source.replace(/^\/\/# sourceMappingURL=.*$/gm, "");
}

const CODEX_MODULE_RELATIVE = join(
	"node_modules",
	"@earendil-works",
	"pi-ai",
	"dist",
	"api",
	"openai-codex-responses.js",
);

const CODEX_MODULE_FLAT_RELATIVE = join(
	"node_modules",
	"@earendil-works",
	"pi-ai",
	"dist",
	"openai-codex-responses.js",
);

const CODEX_DIST_SUBPATHS = [
	join("dist", "api", "openai-codex-responses.js"),
	join("dist", "openai-codex-responses.js"),
] as const;

export function wellKnownCodexModuleCandidates(homeDirectory: string): string[] {
	return [
		join(homeDirectory, ".omp", "plugins", CODEX_MODULE_RELATIVE),
		join(
			homeDirectory,
			".omp",
			"plugins",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_RELATIVE,
		),
		join(homeDirectory, ".pi", "agent", "npm", CODEX_MODULE_RELATIVE),
		join(
			homeDirectory,
			".pi",
			"agent",
			"npm",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_RELATIVE,
		),
		join(homeDirectory, ".pi", "runtime", CODEX_MODULE_RELATIVE),
		join(homeDirectory, ".pi", "runtime", CODEX_MODULE_FLAT_RELATIVE),
		join(
			homeDirectory,
			".pi",
			"runtime",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_RELATIVE,
		),
		join(
			homeDirectory,
			".pi",
			"runtime",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_FLAT_RELATIVE,
		),
		join(homeDirectory, ".bun", "install", "global", CODEX_MODULE_RELATIVE),
		join(
			homeDirectory,
			".bun",
			"install",
			"global",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_RELATIVE,
		),
		join(homeDirectory, ".npm-global", CODEX_MODULE_RELATIVE),
		join(homeDirectory, ".npm-global", "lib", CODEX_MODULE_RELATIVE),
		join(
			homeDirectory,
			".npm-global",
			"lib",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_RELATIVE,
		),
		join(homeDirectory, "Library", "pnpm", "global", "5", CODEX_MODULE_RELATIVE),
		join(
			homeDirectory,
			"Library",
			"pnpm",
			"global",
			"5",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_RELATIVE,
		),
		join(homeDirectory, ".local", "share", "pnpm", "global", "5", CODEX_MODULE_RELATIVE),
		join(
			homeDirectory,
			".local",
			"share",
			"pnpm",
			"global",
			"5",
			"node_modules",
			"@earendil-works",
			"pi-coding-agent",
			CODEX_MODULE_RELATIVE,
		),
		join("/usr", "local", "lib", CODEX_MODULE_RELATIVE),
		join("/usr", "local", "lib", "node_modules", "@earendil-works", "pi-coding-agent", CODEX_MODULE_RELATIVE),
		join("/opt", "homebrew", "lib", CODEX_MODULE_RELATIVE),
		join("/opt", "homebrew", "lib", "node_modules", "@earendil-works", "pi-coding-agent", CODEX_MODULE_RELATIVE),
	];
}

export function rewritePatchedModuleImports(source: string, originalPath: string): string {
	const requireFromOriginal = createRequire(pathToFileURL(originalPath));
	const originalDir = dirname(originalPath);
	return stripSourceMappingUrl(
		source.replace(IMPORT_FROM_SPECIFIER, (full, _quote: string, specifier: string) => {
			if (specifier.startsWith("node:") || isBuiltin(specifier)) {
				return full;
			}
			if (specifier.startsWith(".")) {
				return `from ${JSON.stringify(pathToFileURL(join(originalDir, specifier)).href)}`;
			}
			const resolved = requireFromOriginal.resolve(specifier);
			return `from ${JSON.stringify(pathToFileURL(resolved).href)}`;
		}),
	);
}

export function writePatchedModuleCache(outputPath: string, source: string, originalPath: string): void {
	mkdirSync(dirname(outputPath), { recursive: true });
	const rewritten = rewritePatchedModuleImports(source, originalPath);
	writeFileSync(outputPath, rewritten, "utf8");
}

function patchWebSocketTransport(source: string): string {
	const sessionIdExpression = String.raw`(?:options\?\.sessionId|cacheSessionId)`;
	const retryVariables = /let retriedWebSocketConnectionLimit\s*=\s*false;/;
	const connectionLimitRetry =
		/if \(!aborted && connectionLimitBeforeStart && !retriedWebSocketConnectionLimit\) \{\s*retriedWebSocketConnectionLimit = true;\s*continue;\s*\}/;
	const websocketFailureHandling = new RegExp(
		String.raw`if \(aborted \|\| \(isCodexNonTransportError\(error\) && !connectionLimitBeforeStart\)\) \{[\s\S]*?recordWebSocketFailure\((${sessionIdExpression}), error\);[\s\S]*?recordWebSocketSseFallback\(\1\);\s*break;`,
	);
	const idleTtlDefinition = "const SESSION_WEBSOCKET_CACHE_TTL_MS = 5 * 60 * 1000;";
	const transportDefinition = 'const transport = options?.transport || "auto";';

	if (!source.includes(idleTtlDefinition)) {
		throw new Error("openai-codex-responses source no longer defines SESSION_WEBSOCKET_CACHE_TTL_MS");
	}
	if (!source.includes(transportDefinition)) {
		throw new Error("openai-codex-responses source no longer defines transport");
	}
	for (const pattern of [retryVariables, connectionLimitRetry, websocketFailureHandling]) {
		if (!pattern.test(source)) {
			throw new Error("openai-codex-responses source no longer supports the WebSocket transport patch");
		}
	}

	return source
		.replace(
			transportDefinition,
			'const transport = (process.env.PLUXY_PI_TRANSPORT || options?.transport || "auto");\n            options = options ? { ...options, transport } : { transport };',
		)
		.replace(
			retryVariables,
			`let websocketRetries = 0;
                const maxWebSocketRetries = Number.isFinite(options?.maxRetries)
                    ? Math.min(Math.max(0, Math.floor(options.maxRetries)), 5)
                    : 3;`,
		)
		.replace(connectionLimitRetry, "")
		.replace(
			websocketFailureHandling,
			(
				_match,
				activeSessionId: string,
			) => `if (aborted || (isCodexNonTransportError(error) && !connectionLimitBeforeStart)) {
                            throw error;
                        }
                        if (!websocketStarted && websocketRetries < maxWebSocketRetries) {
                            websocketRetries++;
                            continue;
                        }
                        appendAssistantMessageDiagnostic(output, createAssistantMessageDiagnostic("provider_transport_failure", error, {
                            configuredTransport: transport,
                            fallbackTransport: websocketStarted ? undefined : "sse",
                            eventsEmitted: websocketStarted,
                            phase: websocketStarted ? "after_message_stream_start" : "before_message_stream_start",
                            requestBytes: new TextEncoder().encode(bodyJson).byteLength,
                        }));
                        recordWebSocketFailure(${activeSessionId}, error);
                        if (websocketStarted) {
                            throw error;
                        }
                        recordWebSocketSseFallback(${activeSessionId});
                        break;`,
		)
		.replace(
			idleTtlDefinition,
			'const SESSION_WEBSOCKET_CACHE_TTL_MS = (() => { const raw = Number.parseInt(process.env.PLUXY_PI_WS_IDLE_TTL_MS || "", 10); return Number.isFinite(raw) && raw > 0 && raw <= 2147483647 ? raw : 30 * 60 * 1000; })();',
		);
}

export interface PatchCodexSourceOptions {
	supportsConfigurationUpdate?: boolean;
}

export function patchCodexSource(source: string, providerIds: string[], options: PatchCodexSourceOptions = {}): string {
	let src = source;

	if (!/function extractAccountId\(token\) \{/.test(src)) {
		throw new Error("openai-codex-responses source no longer contains extractAccountId(token)");
	}
	src = src.replace(/function extractAccountId\(token\) \{[\s\S]*?\n\}/, EXTRACT_ACCOUNT_ID_PATCH);

	if (!src.includes(`headers.set("chatgpt-account-id", accountId);`)) {
		throw new Error("openai-codex-responses source no longer sets chatgpt-account-id");
	}
	src = src.replace(
		`headers.set("chatgpt-account-id", accountId);`,
		`if (accountId) {\n        headers.set("chatgpt-account-id", accountId);\n    }`,
	);

	const providersMatch = src.match(/const CODEX_TOOL_CALL_PROVIDERS = new Set\(\[([^\]]*)\]\);/);
	if (!providersMatch) {
		throw new Error("openai-codex-responses source no longer defines CODEX_TOOL_CALL_PROVIDERS");
	}
	const existing = providersMatch[1];
	const extras = providerIds
		.filter((id) => id.trim())
		.map((id) => JSON.stringify(id.trim()))
		.join(", ");
	src = src.replace(
		/const CODEX_TOOL_CALL_PROVIDERS = new Set\(\[([^\]]*)\]\);/,
		`const CODEX_TOOL_CALL_PROVIDERS = new Set([${existing}${extras ? `, ${extras}` : ""}]);`,
	);

	src = src.replaceAll(`api: "openai-codex-responses"`, `api: ${JSON.stringify(PLUXY_CODEX_API)}`);

	if (options.supportsConfigurationUpdate === true && !hasNativeMidConvoEffort(source)) {
		src = patchMidConvoEffort(src);
	}

	src = patchWebSocketTransport(src);

	src = src.replace(/^\/\/# sourceMappingURL=.*$/gm, "");

	return src;
}

export function resolveCodexModuleFromNodeEntry(entryPath: string): string | undefined {
	const visited = new Set<string>();
	const queue = [entryPath];

	while (queue.length > 0) {
		const current = queue.shift();
		if (!current || visited.has(current)) continue;
		visited.add(current);

		try {
			if (!existsSync(current)) continue;
			const real = realpathSync(current);
			const require = createRequire(pathToFileURL(real));
			for (const nodeModulesDir of require.resolve.paths("@earendil-works/pi-ai") ?? []) {
				for (const distSubpath of CODEX_DIST_SUBPATHS) {
					const directCandidate = join(nodeModulesDir, "@earendil-works", "pi-ai", distSubpath);
					if (existsSync(directCandidate)) {
						return directCandidate;
					}
					const nestedCandidate = join(
						nodeModulesDir,
						"@earendil-works",
						"pi-coding-agent",
						"node_modules",
						"@earendil-works",
						"pi-ai",
						distSubpath,
					);
					if (existsSync(nestedCandidate)) {
						return nestedCandidate;
					}
				}
			}

			const managedInstallDir = join(dirname(dirname(real)), "install");
			const managedCurrentVersionPath = join(managedInstallDir, "current-version");
			if (existsSync(managedCurrentVersionPath)) {
				const currentVersion = readFileSync(managedCurrentVersionPath, "utf8").trim();
				if (currentVersion) {
					queue.push(join(managedInstallDir, "releases", currentVersion, "package.json"));
				}
			}

			if (statSync(real).size < 8192) {
				const content = readFileSync(real, "utf8");
				const pathMatches = content.matchAll(/["'`]((\/|[A-Za-z]:[\\/]|\.{1,2}[\\/])[^"'`\r\n]+)["'`]/g);
				for (const match of pathMatches) {
					const ref = match[1]?.trim();
					if (ref) {
						queue.push(resolve(dirname(real), ref));
					}
				}
				const defaultHome = process.env.HOME || process.env.USERPROFILE || homedir();
				for (const homeJoinMatch of content.matchAll(
					/join\s*\(\s*(homedir\(\)|process\.env\.HOME\b|process\.env\.USERPROFILE\b)\s*,([^)]*)\)/g,
				)) {
					const baseExpr = homeJoinMatch[1] ?? "";
					const baseHomes =
						baseExpr === "process.env.USERPROFILE"
							? [process.env.USERPROFILE || defaultHome]
							: baseExpr === "process.env.HOME"
								? [process.env.HOME || defaultHome]
								: Array.from(new Set([homedir(), defaultHome].filter(Boolean)));
					const argsText = homeJoinMatch[2] ?? "";
					const segments = [...argsText.matchAll(/["'`]([^"'`\r\n]+)["'`]/g)]
						.map((m) => m[1]?.trim())
						.filter((s): s is string => Boolean(s));
					if (segments.length > 0) {
						for (const baseHome of baseHomes) {
							queue.push(join(baseHome, ...segments));
						}
					}
				}
				for (const shellHomeMatch of content.matchAll(/["'`]?(?:~|\$HOME|\$\{HOME\})([\\/][^"'`\s\r\n]+)["'`]?/g)) {
					const rel = shellHomeMatch[1]?.trim();
					if (rel) {
						queue.push(join(defaultHome, rel.replace(/^[\\/]+/, "")));
					}
				}
			}
		} catch {
		}
	}
	return undefined;
}

function resolveManagedInstallCandidates(homeDirectory: string): string[] {
	const installDirs = [join(homeDirectory, ".pi", "agent", "install")];
	const candidates: string[] = [];
	for (const installDir of installDirs) {
		try {
			const currentVersionPath = join(installDir, "current-version");
			if (!existsSync(currentVersionPath)) continue;
			const currentVersion = readFileSync(currentVersionPath, "utf8").trim();
			if (!currentVersion) continue;
			const releaseDir = join(installDir, "releases", currentVersion);
			candidates.push(
				join(releaseDir, CODEX_MODULE_RELATIVE),
				join(releaseDir, CODEX_MODULE_FLAT_RELATIVE),
				join(releaseDir, "node_modules", "@earendil-works", "pi-coding-agent", CODEX_MODULE_RELATIVE),
				join(releaseDir, "node_modules", "@earendil-works", "pi-coding-agent", CODEX_MODULE_FLAT_RELATIVE),
			);
		} catch {
		}
	}
	return candidates;
}

function expandCodexCandidateVariants(candidate: string): string[] {
	const apiSuffix = join("dist", "api", "openai-codex-responses.js");
	if (candidate.endsWith(apiSuffix)) {
		const flatCandidate = `${candidate.slice(0, -apiSuffix.length)}${join("dist", "openai-codex-responses.js")}`;
		return [candidate, flatCandidate];
	}
	return [candidate];
}

export function computePatchedModuleCachePath(
	originalPath: string,
	patchedSource: string,
	cacheDir: string = join(dirname(fileURLToPath(import.meta.url)), "..", ".cache"),
): string {
	const hash = createHash("sha1")
		.update("resolved-imports-v2\n")
		.update(originalPath)
		.update("\n")
		.update(patchedSource)
		.digest("hex")
		.slice(0, 16);
	return join(cacheDir, `openai-codex-responses-cpa-${hash}.mjs`);
}

export interface ResolveOriginalCodexModulePathOptions {
	resolveSpecifier?: (specifier: string) => string;
	nodeEntry?: string | undefined;
	homeDirectory?: string | undefined;
}

export function resolveOriginalCodexModulePath(options: ResolveOriginalCodexModulePathOptions = {}): {
	path: string;
	dir: string;
} {
	const resolveSpecifier = options.resolveSpecifier ?? ((specifier: string) => import.meta.resolve(specifier));
	const nodeEntry = "nodeEntry" in options ? options.nodeEntry : process.argv[1];
	const homeDirectory =
		"homeDirectory" in options ? options.homeDirectory : process.env.HOME || process.env.USERPROFILE;
	const candidates: string[] = [];

	if (nodeEntry) {
		const bundledHostModule = resolveCodexModuleFromNodeEntry(nodeEntry);
		if (bundledHostModule && existsSync(bundledHostModule)) {
			return { path: bundledHostModule, dir: dirname(bundledHostModule) };
		}
	}

	if (!("nodeEntry" in options) && !("resolveSpecifier" in options)) {
		try {
			if (typeof getPackageDir === "function") {
				const packageDir = getPackageDir();
				if (packageDir) {
					const bundledHostModule = resolveCodexModuleFromNodeEntry(join(packageDir, "package.json"));
					if (bundledHostModule && existsSync(bundledHostModule)) {
						return { path: bundledHostModule, dir: dirname(bundledHostModule) };
					}
				}
			}
		} catch {
		}
	}

	if (!("nodeEntry" in options) && homeDirectory) {
		const wellKnownEntries = [
			join(homeDirectory, ".pi", "bin", "pi"),
			join(homeDirectory, ".pi", "agent", "bin", "pi"),
			join(homeDirectory, ".pi", "runtime", "bin", "pi"),
			join(homeDirectory, ".pi", "runtime", "node_modules", ".bin", "pi"),
			join(homeDirectory, ".bun", "bin", "pi"),
			join(homeDirectory, ".local", "bin", "pi"),
			join(homeDirectory, ".npm-global", "bin", "pi"),
			"/usr/local/bin/pi",
			"/opt/homebrew/bin/pi",
		];
		for (const entry of wellKnownEntries) {
			if (entry !== nodeEntry && existsSync(entry)) {
				const bundledHostModule = resolveCodexModuleFromNodeEntry(entry);
				if (bundledHostModule && existsSync(bundledHostModule)) {
					return { path: bundledHostModule, dir: dirname(bundledHostModule) };
				}
			}
		}
	}

	try {
		const subpath = resolveSpecifier("@earendil-works/pi-ai/api/openai-codex-responses");
		candidates.push(fileURLToPath(subpath));
	} catch {
	}

	try {
		const main = fileURLToPath(resolveSpecifier("@earendil-works/pi-ai"));
		const distDir = dirname(main);
		const directCandidates = [
			join(distDir, "api/openai-codex-responses.js"),
			join(distDir, "openai-codex-responses.js"),
		];
		candidates.push(...directCandidates);
		if (!directCandidates.some((candidate) => existsSync(candidate))) {
			const hostModule = resolveCodexModuleFromNodeEntry(main);
			if (hostModule) {
				candidates.push(hostModule);
			}
		}
	} catch {
	}

	if (!candidates.some((candidate) => candidate && existsSync(candidate))) {
		try {
			const hostEntry = fileURLToPath(resolveSpecifier("@earendil-works/pi-coding-agent"));
			const hostModule = resolveCodexModuleFromNodeEntry(hostEntry);
			if (hostModule) {
				candidates.push(hostModule);
			}
		} catch {
		}
	}

	if (homeDirectory) {
		candidates.push(...resolveManagedInstallCandidates(homeDirectory));
		candidates.push(...wellKnownCodexModuleCandidates(homeDirectory));
	}

	for (const candidate of candidates) {
		for (const path of expandCodexCandidateVariants(candidate)) {
			if (path && existsSync(path)) {
				return { path, dir: dirname(path) };
			}
		}
	}

	throw new Error(`Cannot resolve openai-codex-responses.js (tried: ${candidates.join(", ") || "none"})`);
}

export async function loadPluxyCodexStreams(
	providerIds: string[] = ["pluxy"],
	options: PluxyCodexStreamOptions = {},
): Promise<PluxyCodexStreams> {
	const { path: originalPath } = resolveOriginalCodexModulePath();
	const originalSource = readFileSync(originalPath, "utf8");

	const sharedSource = (() => {
		for (const candidate of [
			join(dirname(originalPath), "openai-responses-shared.js"),
			join(dirname(originalPath), "api", "openai-responses-shared.js"),
		]) {
			try {
				if (existsSync(candidate)) {
					return readFileSync(candidate, "utf8");
				}
			} catch {
			}
		}
		return "";
	})();
	const supportsConfigurationUpdate = sharedSupportsConfigurationUpdate(sharedSource);
	const patched = patchCodexSource(originalSource, providerIds, { supportsConfigurationUpdate });

	const outPath = computePatchedModuleCachePath(originalPath, patched);
	const cacheDir = dirname(outPath);
	mkdirSync(cacheDir, { recursive: true, mode: 0o700 });
	if (!existsSync(outPath)) {
		writePatchedModuleCache(outPath, patched, originalPath);
	}

	const mod = (await import(pathToFileURL(outPath).href)) as {
		streamSimple: PluxyCodexStreamSimple;
		stream: PluxyCodexStreamSimple;
		closeOpenAICodexWebSocketSessions?: CloseCodexWebSocketSessions;
	};

	if (typeof mod.streamSimple !== "function" || typeof mod.stream !== "function") {
		throw new Error("patched openai-codex-responses module missing streamSimple/stream exports");
	}

	const closeOpenAICodexWebSocketSessions =
		typeof mod.closeOpenAICodexWebSocketSessions === "function"
			? mod.closeOpenAICodexWebSocketSessions
			: () => {
					console.warn(
						"[pluxy-pi-provider] patched openai-codex-responses module is missing closeOpenAICodexWebSocketSessions export",
					);
				};

	const supportsTranscript = supportsTranscriptSource(originalSource);
	const adaptContext = (context: Context): Context => adaptContextForModule(context, supportsTranscript);

	const adaptModel = (model: Model<Api>): Model<Api> => {
		const compat = model.compat as unknown as { supportsMidConvoEffort?: boolean } | undefined;
		if (supportsConfigurationUpdate || compat?.supportsMidConvoEffort !== true) {
			return model;
		}
		return { ...model, compat: { ...compat, supportsMidConvoEffort: false } } as Model<Api>;
	};

	const nativeMidConvoEffort = hasNativeMidConvoEffort(originalSource);
	const adaptOptions = (streamOptions?: SimpleStreamOptions): SimpleStreamOptions | undefined => {
		if (!nativeMidConvoEffort) {
			return streamOptions;
		}
		return {
			...streamOptions,
			onPayload: async (payload, payloadModel) => {
				const nextPayload = await streamOptions?.onPayload?.(payload, payloadModel);
				const effective = (nextPayload === undefined ? payload : nextPayload) as Record<string, unknown>;
				return effective && typeof effective === "object" ? reshapeConfigurationUpdates(effective) : effective;
			},
		};
	};

	const adaptedStreamSimple: PluxyCodexStreamSimple = (model, context, streamOptions) => {
		return mod.streamSimple(adaptModel(model), adaptContext(context), adaptOptions(streamOptions));
	};
	const adaptedStream: PluxyCodexStreamSimple = (model, context, streamOptions) => {
		return mod.stream(adaptModel(model), adaptContext(context), adaptOptions(streamOptions));
	};

	const streamSimple = wrapStreamSimpleForFast(adaptedStreamSimple, options.shouldUseFast);
	const stream = wrapStreamSimpleForFast(adaptedStream, options.shouldUseFast);

	return {
		api: PLUXY_CODEX_API,
		streamSimple,
		stream,
		rawStreamSimple: adaptedStreamSimple,
		rawStream: adaptedStream,
		closeOpenAICodexWebSocketSessions,
	};
}
