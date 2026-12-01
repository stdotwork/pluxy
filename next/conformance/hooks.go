package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/upheader"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	hookRequestID = "conformance-hook"
	hookModel     = "conformance-model"
	maxRefusal    = 1000
)

func (k *kit) hooks(t *testing.T) {
	decls := k.manifest.Contributions().Hooks
	if len(decls) == 0 {
		t.Skip("the manifest declares no hooks")
	}
	ext := k.start(t)
	if info := ext.Info(); !host.ServesHooks(info) {
		t.Fatalf("the manifest declares hooks, so describe must list %q and report protocol 0.%d or later; it lists %v and reports 0.%d", protocol.OpHook, host.HookMinor, info.Operations, info.ProtocolMinor)
	}
	for _, d := range decls {
		t.Run(d.ID, func(t *testing.T) {
			if err := checkHook(ext, d); err != nil {
				t.Error(err)
			}
		})
	}
}

func (k *kit) servesAttached(t *testing.T, g *host.Managed) {
	t.Helper()
	decls := k.manifest.Contributions().Hooks
	if route, ok := firstRouter(k.manifest.Contributions().Routing); ok && len(decls) == 0 {
		if err := route(g); err != nil {
			t.Error(err)
		}
		return
	}
	if pieces := k.programPieces(); len(decls) == 0 && len(pieces) > 0 {
		if g.State() == host.StateDraining {
			return
		}
		if err := checkPiece(g, pieces[0]); err != nil {
			t.Error(err)
		}
		return
	}
	if len(decls) == 0 && len(k.manifest.Listens()) > 0 {
		return
	}
	if len(decls) == 0 {
		t.Skip("the extension is not a provider and declares no hooks, routers, events or pieces, so it has nothing to call")
	}
	if err := checkHook(g, decls[0]); err != nil {
		t.Error(err)
	}
}

type hookProbe struct {
	name string
	call protocol.HookCall
	body []byte
}

func checkHook(c hooks.Caller, d hooks.Decl) error {
	probes, err := hookProbes(d)
	if err != nil {
		return err
	}
	budget := time.Duration(hooks.MaxBudgetMS) * time.Millisecond
	for _, p := range probes {
		for i := 1; i <= 2; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), wait)
			p.call.Hook, p.call.Phase, p.call.Mode = d.ID, d.Phase, d.Mode
			res, out, herr := c.Hook(ctx, budget, p.call, p.body)
			cancel()
			if herr != nil {
				if i == 2 {
					return fmt.Errorf("hook %s, %s: the connection did not keep working for a second call: %w", d.ID, p.name, herr)
				}
				return fmt.Errorf("hook %s, %s: %w", d.ID, p.name, herr)
			}
			if err := checkHookResult(d, res, out); err != nil {
				return fmt.Errorf("hook %s, %s: %w", d.ID, p.name, err)
			}
			if d.Phase == protocol.HookPhaseReply {
				p.call.Events = replyEvents()[replyHalf:]
			}
		}
	}
	return nil
}

const replyHalf = 3

func hookProbes(d hooks.Decl) ([]hookProbe, error) {
	req := protocol.HookRequest{ID: hookRequestID, Entry: "generate", Format: llm.FormatOpenAIChat, Model: hookModel, Client: "pluxy-conformance"}
	if d.Phase == protocol.HookPhaseRequest && d.Mode == protocol.HookTransform {
		var probes []hookProbe
		for _, f := range d.Formats {
			body, contentType, ok := hookBody(f)
			if !ok {
				return nil, fmt.Errorf("hook %s reads format %s, which the conformance kit has no request body for", d.ID, f)
			}
			r := req
			r.Format, r.Size, r.Headers = f, len(body), map[string]string{"content-type": contentType}
			probes = append(probes, hookProbe{name: "format " + f, call: protocol.HookCall{Request: r}, body: body})
		}
		return probes, nil
	}
	call := protocol.HookCall{Request: req, Fields: hookFields(d.Fields)}
	switch {
	case d.Phase == protocol.HookPhaseAttempt:
		call.Account = &protocol.HookAccount{ID: "conformance-account", Provider: "conformance/provider", Model: hookModel}
	case d.Phase == protocol.HookPhaseReply:
		call.Events = replyEvents()[:replyHalf]
	}
	return []hookProbe{{name: d.Phase + " " + d.Mode, call: call}}, nil
}

func replyEvents() []llm.Event {
	in, out := int64(InputTokens), int64(OutputTokens)
	return []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "conformance-reply", Model: hookModel}},
		{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Delta: ReplyText},
		{Type: llm.EventItemEnd},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: &llm.Usage{InputTokens: &in, OutputTokens: &out}},
	}
}

func hookFields(names []string) map[string]json.RawMessage {
	if len(names) == 0 {
		return nil
	}
	req := request(false)
	req.Tools = []llm.Tool{{Type: llm.ToolFunction, Name: "lookup", Description: "Looks a word up.", Parameters: json.RawMessage(`{"type":"object","properties":{"word":{"type":"string"}}}`)}}
	toolResult := llm.Item{Type: llm.ItemTypeToolResult, CallID: "call-1", Output: "found"}
	var system, messages []llm.Item
	for _, it := range req.Items {
		if it.Role == llm.RoleSystem || it.Role == llm.RoleDeveloper {
			system = append(system, it)
		} else {
			messages = append(messages, it)
		}
	}
	values := map[string]any{
		hooks.FieldSystem:      system,
		hooks.FieldMessages:    messages,
		hooks.FieldLast:        req.Items[len(req.Items)-1],
		hooks.FieldTools:       req.Tools,
		hooks.FieldToolResults: []llm.Item{toolResult},
		hooks.FieldParams: struct {
			Model   string      `json:"model"`
			Stream  bool        `json:"stream"`
			Options llm.Options `json:"options"`
		}{req.Model, req.Stream, req.Options},
		hooks.FieldRequest: req,
	}
	out := map[string]json.RawMessage{}
	for _, n := range names {
		b, err := json.Marshal(values[n])
		if err != nil {
			b = json.RawMessage("null")
		}
		out[n] = b
	}
	return out
}

const uploadType = "multipart/form-data; boundary=pluxy-conformance"

func hookBody(format string) (body []byte, contentType string, ok bool) {
	const say = "Say hello."
	jsonBody := func(s string) ([]byte, string, bool) { return []byte(s), "application/json", true }
	switch format {
	case llm.FormatOpenAIChat:
		return jsonBody(`{"model":"` + hookModel + `","messages":[{"role":"user","content":"` + say + `"}]}`)
	case llm.FormatOpenAIResponses, llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesInputTokens, llm.FormatGeminiInteractions, llm.FormatOpenAIEmbeddings:
		return jsonBody(`{"model":"` + hookModel + `","input":"` + say + `"}`)
	case llm.FormatAnthropicMessages:
		return jsonBody(`{"model":"` + hookModel + `","max_tokens":16,"messages":[{"role":"user","content":"` + say + `"}]}`)
	case llm.FormatGeminiGenerate:
		return jsonBody(`{"contents":[{"role":"user","parts":[{"text":"` + say + `"}]}]}`)
	case llm.FormatGeminiEmbedContent:
		return jsonBody(`{"content":{"parts":[{"text":"` + say + `"}]}}`)
	case llm.FormatGeminiBatchEmbedContents:
		return jsonBody(`{"requests":[{"model":"models/` + hookModel + `","content":{"parts":[{"text":"` + say + `"}]}}]}`)
	case llm.FormatOpenAIImagesGenerations:
		return jsonBody(`{"model":"` + hookModel + `","prompt":"A small red square."}`)
	case llm.FormatOpenAIAudioSpeech:
		return jsonBody(`{"model":"` + hookModel + `","input":"` + say + `","voice":"alloy"}`)
	case llm.FormatCodexAlphaSearch:
		return jsonBody(`{"model":"` + hookModel + `","query":"hello"}`)
	case llm.FormatOpenAIImagesEdits:
		return []byte(`{"model":"` + hookModel + `","prompt":"Make it blue.","images":[{"image_url":"data:image/png;base64,iVBORw0KGgo="}]}`), uploadType, true
	case llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIAudioTranslations:
		return []byte(`{"model":"` + hookModel + `","file":{"filename":"hello.wav","content_type":"audio/wav","data":"UklGRg=="}}`), uploadType, true
	}
	return nil, "", false
}

func checkHookResult(d hooks.Decl, res protocol.HookResult, body []byte) error {
	if res.Type != protocol.TypeHookResult {
		return fmt.Errorf("the result frame has type %q, want %q", res.Type, protocol.TypeHookResult)
	}
	transformsBody := d.Phase == protocol.HookPhaseRequest && d.Mode == protocol.HookTransform
	switch res.Action {
	case protocol.HookContinue:
		if len(body) > 0 {
			return errors.New("it answered continue with a body")
		}
		if len(res.Headers) > 0 {
			if d.Phase != protocol.HookPhaseAttempt || d.Mode != protocol.HookTransform {
				return fmt.Errorf("a %s %s hook answered headers, which only an attempt transform hook may", d.Phase, d.Mode)
			}
			return checkHookHeaders(res.Headers)
		}
	case protocol.HookReplace:
		if !transformsBody {
			return fmt.Errorf("a %s %s hook answered replace, which only a request transform hook may", d.Phase, d.Mode)
		}
		if len(body) == 0 {
			return errors.New("it answered replace without a body")
		}
	case protocol.HookRefuse:
		if d.Mode != protocol.HookGate {
			return fmt.Errorf("a %s hook answered refuse, which only a gate may", d.Mode)
		}
		if len(body) > 0 {
			return errors.New("it answered refuse with a body")
		}
		if res.Status < 400 || res.Status > 599 {
			return fmt.Errorf("its refusal has status %d, not 400 to 599", res.Status)
		}
		if n := utf8.RuneCountInString(res.Message); n == 0 || n > maxRefusal || !utf8.ValidString(res.Message) {
			return fmt.Errorf("its refusal needs a message of 1 to %d characters", maxRefusal)
		}
	default:
		return fmt.Errorf("it answered %q, not %s, %s or %s", res.Action, protocol.HookContinue, protocol.HookReplace, protocol.HookRefuse)
	}
	return nil
}

func checkHookHeaders(h map[string]string) error {
	set := map[string]string{}
	for k, v := range h {
		if upheader.Secret(k) {
			return fmt.Errorf("it set header %s, which carries credentials", k)
		}
		if strings.HasPrefix(v, "$") {
			return fmt.Errorf("header %s: a hook sets a fixed value, not one starting with $", k)
		}
		if v == "" {
			v = "x"
		}
		set[k] = v
	}
	return upheader.Check("headers", set)
}
