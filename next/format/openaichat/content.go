package openaichat

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

type chatContent struct {
	text        string
	thinking    string
	unsupported []string
}

func (c *chatContent) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		c.text = s
		return nil
	}
	var chunks []json.RawMessage
	if err := json.Unmarshal(data, &chunks); err != nil {
		return err
	}
	var text, thinking strings.Builder
	for _, raw := range chunks {
		var chunk struct {
			Type     string          `json:"type"`
			Text     string          `json:"text"`
			Thinking json.RawMessage `json:"thinking"`
		}
		_ = json.Unmarshal(raw, &chunk)
		switch chunk.Type {
		case "text":
			text.WriteString(chunk.Text)
		case "thinking":
			var inner []json.RawMessage
			_ = json.Unmarshal(chunk.Thinking, &inner)
			for _, in := range inner {
				var part struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				_ = json.Unmarshal(in, &part)
				if part.Type == "text" {
					thinking.WriteString(part.Text)
				} else {
					c.noteUnsupported("thinking." + part.Type)
				}
			}
		default:
			c.noteUnsupported(chunk.Type)
		}
	}
	c.text, c.thinking = text.String(), thinking.String()
	return nil
}

func (c *chatContent) noteUnsupported(kind string) {
	if !slices.Contains(c.unsupported, kind) {
		c.unsupported = append(c.unsupported, kind)
	}
}

func (c *chatContent) plainText() string {
	if c == nil {
		return ""
	}
	return c.text
}

func (c *chatContent) thinkingText() string {
	if c == nil {
		return ""
	}
	return c.thinking
}

func (c *chatContent) addLosses(losses []llm.Loss, path string) []llm.Loss {
	if c == nil {
		return losses
	}
	for _, kind := range c.unsupported {
		l := llm.Loss{Kind: llm.LossDropped, Path: path, Detail: fmt.Sprintf("content chunk of type %q has no place in the reply", kind)}
		if !slices.Contains(losses, l) {
			losses = llm.AddLoss(losses, l)
		}
	}
	return losses
}
