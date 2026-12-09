package audioinput

import (
	"strings"

	"github.com/stdotwork/pluxy/next/format/internal/media"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func MIME(format string) string {
	format = strings.TrimSpace(format)
	if base, ok := llm.MediaBaseType(format); ok && strings.Contains(base, "/") {
		return base
	}
	switch strings.ToLower(format) {
	case "", "wav":
		return "audio/wav"
	case "mp3":
		return "audio/mpeg"
	case "ogg":
		return "audio/ogg"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	case "webm":
		return "audio/webm"
	case "pcm16":
		return "audio/pcm"
	case "g711_ulaw", "g711_alaw":
		return "audio/basic"
	}
	return "audio/" + strings.ToLower(format)
}

func Format(mediaType string) string {
	switch wirecase.MediaType(mediaType) {
	case "audio/wav":
		return "wav"
	case "audio/mpeg":
		return "mp3"
	case "audio/pcm":
		return "pcm16"
	case "audio/basic":
		return "g711_ulaw"
	}
	mediaType = media.Type(mediaType)
	if top, sub, _ := strings.Cut(mediaType, "/"); top == "audio" {
		return sub
	}
	return mediaType
}

func DataURL(mediaType, data string) string {
	return "data:" + mediaType + ";base64," + data
}

func Inline(p llm.Part) (mediaType, data string, ok bool) {
	if p.Type != llm.PartFile {
		return "", "", false
	}
	mediaType, data, ok = media.DataURL(p.FileData)
	if !ok || data == "" {
		return "", "", false
	}
	mediaType = media.Type(mediaType)
	if !wirecase.HasTopType(mediaType, "audio") {
		return "", "", false
	}
	return mediaType, data, true
}
