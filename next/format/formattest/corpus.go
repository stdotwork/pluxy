package formattest

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/corpus"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const FormatCompletions = "openai.completions"

type ClientRequest struct {
	Name    string
	Aliases []string
	Format  string
	Model   string
	Stream  bool
	Body    []byte
}

func ClientRequests(next string, literals bool) ([]ClientRequest, error) {
	all, err := CorpusRequests(next)
	if err != nil {
		return nil, err
	}
	if literals {
		lits, err := LiteralRequests(next)
		if err != nil {
			return nil, err
		}
		all = append(all, lits...)
	}
	var out []ClientRequest
	seen := map[string]int{}
	for _, r := range all {
		path, _, _ := strings.Cut(r.Path, "?")
		c, ok := routeRequest(path)
		if !ok {
			continue
		}
		key := c.Format + "\n" + c.Model + "\n" + strconv.FormatBool(c.Stream) + "\n" + string(r.Body)
		name := r.Source + ": " + r.Name
		if i, ok := seen[key]; ok {
			out[i].Aliases = append(out[i].Aliases, name)
			continue
		}
		seen[key] = len(out)
		c.Name, c.Aliases, c.Body = name, []string{name}, r.Body
		out = append(out, c)
	}
	return out, nil
}

func routeRequest(path string) (ClientRequest, bool) {
	switch {
	case path == "/v1/chat/completions":
		return ClientRequest{Format: llm.FormatOpenAIChat}, true
	case path == "/v1/completions":
		return ClientRequest{Format: FormatCompletions}, true
	case path == "/v1/responses" || path == "/backend-api/codex/responses":
		return ClientRequest{Format: llm.FormatOpenAIResponses}, true
	case path == "/v1/messages":
		return ClientRequest{Format: llm.FormatAnthropicMessages}, true
	case strings.HasPrefix(path, "/v1beta/models/"):
		model, method, _ := strings.Cut(strings.TrimPrefix(path, "/v1beta/models/"), ":")
		if method != "generateContent" && method != "streamGenerateContent" {
			return ClientRequest{}, false
		}
		return ClientRequest{Format: llm.FormatGeminiGenerate, Model: model, Stream: method == "streamGenerateContent"}, true
	}
	return ClientRequest{}, false
}

type Reply struct {
	Name   string
	Format string
	Clean  bool
	Body   []byte
	Frames [][]byte
	Stream []byte
}

func Replies(next string) ([]Reply, error) {
	cases, err := loadCases(next)
	if err != nil {
		return nil, err
	}
	var out []Reply
	for _, c := range cases {
		for i, rep := range c.Upstream {
			r := Reply{
				Name:  c.Format + "/" + c.Provider + "/" + c.Name + "#" + strconv.Itoa(i),
				Clean: !rep.Abort && !rep.Hold && (rep.Status == 0 || rep.Status == 200) && rep.BodyText == nil,
			}
			switch {
			case len(rep.SSE) > 0:
				var stream bytes.Buffer
				for _, ev := range rep.SSE {
					stream.Write(corpus.EncodeSSE(ev))
					if ev.Raw != nil || ev.Comment != nil {
						continue
					}
					var s string
					if json.Unmarshal(ev.Data, &s) == nil {
						r.Frames = append(r.Frames, []byte(s))
						continue
					}
					r.Frames = append(r.Frames, ev.Data)
				}
				r.Stream = stream.Bytes()
				r.Format = firstFormat(r.Frames)
			case len(rep.Body) > 0:
				r.Body = rep.Body
				r.Format = FormatOf(rep.Body)
			default:
				continue
			}
			out = append(out, r)
		}
	}
	return out, nil
}

func firstFormat(frames [][]byte) string {
	for _, f := range frames {
		if format := FormatOf(f); format != "" {
			return format
		}
	}
	return ""
}

func FormatOf(data []byte) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil || m == nil || m["error"] != nil {
		return ""
	}
	var object, typ string
	_ = json.Unmarshal(m["object"], &object)
	_ = json.Unmarshal(m["type"], &typ)
	switch {
	case object == "chat.completion" || object == "chat.completion.chunk":
		return llm.FormatOpenAIChat
	case object == "response" || strings.HasPrefix(typ, "response."):
		return llm.FormatOpenAIResponses
	case typ == "message" || strings.HasPrefix(typ, "message_") || strings.HasPrefix(typ, "content_block_"):
		return llm.FormatAnthropicMessages
	case m["candidates"] != nil:
		return llm.FormatGeminiGenerate
	case m["choices"] != nil:
		return llm.FormatOpenAIChat
	}
	return ""
}

type Decoder interface {
	sdk.StreamDecoder
	Losses() []llm.Loss
}

func NewDecoder(format string) Decoder {
	switch format {
	case llm.FormatOpenAIChat:
		return openaichat.NewStreamDecoder()
	case llm.FormatOpenAIResponses:
		return openairesponses.NewStreamDecoder()
	case llm.FormatAnthropicMessages:
		return anthropicmessages.NewStreamDecoder()
	case llm.FormatGeminiGenerate:
		return geminigenerate.NewStreamDecoder()
	}
	panic("formattest: no stream decoder for " + format)
}

var (
	randomIDs  = regexp.MustCompile(`[0-9a-f]{24}`)
	clockField = regexp.MustCompile(`"(created|created_at)":\s*\d+`)
)

func MaskIDs(b []byte) []byte {
	return randomIDs.ReplaceAll(b, []byte("~"))
}

func MaskClock(b []byte) []byte {
	return clockField.ReplaceAll(b, []byte(`"$1":0`))
}
