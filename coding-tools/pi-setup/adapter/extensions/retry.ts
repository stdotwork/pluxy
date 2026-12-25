import { type AssistantMessage, isRetryableAssistantError } from "@earendil-works/pi-ai";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const TRANSIENT_STREAM_ERROR_PATTERN =
	/\bclosed network connection\b|\bstream disconnected before completion: stream closed before response\.completed\b|\bupstream websocket disconnected\b|\bupstream stream ended before the reply finished\b|\binvalid SSE data JSON\b|\(code (?:upstream|unavailable|api_error), trace /i;
const SHORT_COOLDOWN_PATTERN = /; try again in \d+s\b.*\(code model_cooldown, trace /;
const CHATGPT_USAGE_LIMIT_PATTERN = /\bYou have hit your ChatGPT usage limit(?: \([^)]*\))?\./;
const NETWORK_ERROR_PREFIX = "network error:";
const RATE_LIMIT_PREFIX = "rate limit:";
const CODEX_ERROR_PREFIX = "Codex error: ";
const REFUSED = "Response incomplete: content_filter";

export function normalizeTransientNetworkError(message: AssistantMessage): AssistantMessage {
	if (message.stopReason !== "error" || !message.errorMessage) {
		return message;
	}
	if (isRetryableAssistantError(message)) {
		return message;
	}
	if (SHORT_COOLDOWN_PATTERN.test(message.errorMessage)) {
		return { ...message, errorMessage: `${RATE_LIMIT_PREFIX} ${message.errorMessage}` };
	}
	if (!TRANSIENT_STREAM_ERROR_PATTERN.test(message.errorMessage)) {
		return message;
	}
	return { ...message, errorMessage: `${NETWORK_ERROR_PREFIX} ${message.errorMessage}` };
}

export function nameProviderError(message: AssistantMessage): AssistantMessage {
	if (message.stopReason !== "error" || !message.errorMessage) {
		return message;
	}
	if (message.errorMessage === REFUSED) {
		return { ...message, errorMessage: "The model refused to complete the request" };
	}
	if (message.errorMessage.startsWith(CODEX_ERROR_PREFIX)) {
		return { ...message, errorMessage: message.errorMessage.slice(CODEX_ERROR_PREFIX.length) };
	}
	return message;
}

export function namePluxyUsageLimit(message: AssistantMessage): AssistantMessage {
	if (message.stopReason !== "error" || !message.errorMessage || !CHATGPT_USAGE_LIMIT_PATTERN.test(message.errorMessage)) {
		return message;
	}
	return {
		...message,
		errorMessage: message.errorMessage.replace(
			CHATGPT_USAGE_LIMIT_PATTERN,
			"Every account pluxy has for this model has hit its usage limit.",
		),
	};
}

export function registerTransientNetworkErrorRetry(pi: ExtensionAPI, providerId: string): void {
	pi.on("message_end", (event) => {
		const message = event.message;
		if (message.role !== "assistant" || message.provider !== providerId) {
			return;
		}

		const normalized = normalizeTransientNetworkError(nameProviderError(namePluxyUsageLimit(message)));
		if (normalized === message) {
			return;
		}
		return { message: normalized };
	});
}
