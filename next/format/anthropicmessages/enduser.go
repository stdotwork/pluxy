package anthropicmessages

import (
	"fmt"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/format/internal/rawjson"
	"github.com/stdotwork/pluxy/next/llm"
)

// https://platform.claude.com/docs/en/api/messages/create (metadata.user_id)
const maxUserIDLength = 512

var endUserFields = map[string][]string{
	llm.FormatOpenAIChat:      {"safety_identifier", "user"},
	llm.FormatOpenAIResponses: {"safety_identifier", "user"},
}

func (e *encoder) endUser(origin *llm.Origin, out map[string]any) *llm.Origin {
	if origin == nil {
		return nil
	}
	fields := endUserFields[origin.Format]
	m := rawjson.Object(origin.Raw)
	if len(fields) == 0 || m == nil {
		return origin
	}
	var taken string
	var handled []string
	for _, field := range fields {
		id, ok := rawjson.Text(m[field])
		if !ok {
			continue
		}
		path := rawjson.Join(origin.Path, field)
		switch {
		case taken != "":
			e.lose(llm.LossDropped, path, "metadata.user_id already carries "+taken)
		case utf8.RuneCountInString(id) > maxUserIDLength:
			e.lose(llm.LossDropped, path, fmt.Sprintf("Messages metadata.user_id takes at most %d characters", maxUserIDLength))
		default:
			out["metadata"] = map[string]string{"user_id": id}
			taken = field
		}
		handled = append(handled, field)
	}
	if len(handled) == 0 {
		return origin
	}
	rest := *origin
	rest.Raw = rawjson.Rest(m, handled...)
	return &rest
}
