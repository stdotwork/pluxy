package videoinput

import (
	"encoding/json"

	"github.com/stdotwork/pluxy/next/llm"
)

func URL(p llm.Part) (string, bool) {
	if p.Type != llm.PartNative {
		return "", false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(p.Data, &obj) != nil {
		return "", false
	}
	var typ string
	if json.Unmarshal(obj["type"], &typ) != nil {
		return "", false
	}
	switch {
	case p.Format == llm.FormatOpenAIChat && typ == "video_url" && len(obj) == 2:
		var v map[string]json.RawMessage
		var url string
		if json.Unmarshal(obj["video_url"], &v) != nil || len(v) != 1 || json.Unmarshal(v["url"], &url) != nil {
			return "", false
		}
		return url, url != ""
	case p.Format == llm.FormatOpenAIResponses && typ == "input_video" && len(obj) == 2:
		var url string
		if json.Unmarshal(obj["video_url"], &url) != nil {
			return "", false
		}
		return url, url != ""
	}
	return "", false
}

func ChatPart(url string) map[string]any {
	return map[string]any{"type": "video_url", "video_url": map[string]string{"url": url}}
}

func ResponsesPart(url string) map[string]any {
	return map[string]any{"type": "input_video", "video_url": url}
}
