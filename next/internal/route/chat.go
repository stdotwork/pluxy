package route

import (
	"slices"
	"strings"
)

var nonChatWords = []string{"embed", "image", "tts", "whisper", "moderation", "dall-e", "audio", "realtime", "transcribe"}

func NonChatName(id string) bool {
	id = strings.ToLower(id)
	return slices.ContainsFunc(nonChatWords, func(w string) bool { return strings.Contains(id, w) })
}

func GeneratesContent(methods []string) bool {
	return len(methods) == 0 || slices.Contains(methods, "generateContent") || slices.Contains(methods, "streamGenerateContent")
}

func (m ServedModel) AnswersChat() bool {
	if NonChatName(m.ID) || !GeneratesContent(m.GenerationMethods) {
		return false
	}
	return len(m.OutputModalities) == 0 || slices.ContainsFunc(m.OutputModalities, func(s string) bool { return strings.EqualFold(s, "text") })
}

var imageInputNames = []string{
	"claude", "gemini", "gpt-4o", "gpt-4.1", "gpt-5", "o3", "o4", "qwen-vl", "qwen2.5-vl", "qwen3-vl",
	"glm-4v", "glm-4.5v", "pixtral", "llama-4", "kimi-vl", "doubao-vision", "step-1v", "internvl", "phi-4-multimodal",
}

func (m ServedModel) AcceptsImages() bool {
	if len(m.InputModalities) > 0 {
		return slices.ContainsFunc(m.InputModalities, func(s string) bool { return strings.EqualFold(s, "image") })
	}
	if m.Capabilities != nil && m.Capabilities.Vision {
		return true
	}
	id := strings.ToLower(m.ID)
	return slices.ContainsFunc(imageInputNames, func(n string) bool { return strings.Contains(id, n) })
}
