package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/agenttools"
	"github.com/stdotwork/pluxy/internal/buildinfo"
)

var (
	modernVersions = []string{"2026-07-28"}
	legacyVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}
)

const (
	metaPrefix = "io.modelcontextprotocol/"
	maxText    = 40 << 10
)

func (s *Server) instructions() string {
	text := "pluxy is the local AI proxy that this coding tool's model requests go through. " +
		"Its tools answer: how much quota is left and when it resets (status, quota), which model to use and whether quota will last (recommend_model), which models can be asked for (models), " +
		"which accounts would serve a model and why others are left out (route), why the latest failure happened (last_failure, recent_requests, request_detail)"
	if s.offers("clients") {
		text += ", and which coding tools are connected (clients)"
	}
	text += ". "
	if s.offers("set_client_model") {
		text += "They can change the model a coding tool starts with (set_client_model). "
	}
	return text + "Times are RFC 3339 in UTC; resets_in is the time left from when the tool answered."
}

type Management interface {
	Call(ctx context.Context, method, path string, query url.Values, in, out any) ([]byte, error)
}

type Command struct {
	Words string
	Args  []string
	Flags []string
}

func (c Command) String() string {
	return strings.Join(slices.Concat([]string{c.Words}, c.Args, c.Flags), " ")
}

type commandKey struct{}

func CommandOf(ctx context.Context) Command {
	c, _ := ctx.Value(commandKey{}).(Command)
	return c
}

type Server struct {
	FollowAlerts func(context.Context, func(string))
	muteWarnings atomic.Bool

	Management Management
	Offer      func(tool string) bool
	Remote     bool
	Failure    func(command Command, err error) string
	Now        func() time.Time
	Getenv     func(string) string

	mu     sync.Mutex
	client string
}

func (s *Server) clientName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

func (s *Server) noteClient(name string) {
	if name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.client = name
}

func (s *Server) env(name string) string {
	if s.Getenv == nil {
		return ""
	}
	return strings.TrimSpace(s.Getenv(name))
}

type request struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) offered() []tool {
	out := slices.Clone(tools)
	if s.Offer != nil {
		out = slices.DeleteFunc(out, func(t tool) bool { return !s.Offer(t.name) })
	}
	if s.Remote {
		for i := range out {
			out[i] = forRemote(out[i])
		}
	}
	return out
}

func (s *Server) offers(name string) bool {
	return slices.ContainsFunc(s.offered(), func(t tool) bool { return t.name == name })
}

func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) {
	ctx, cancel := context.WithCancel(ctx)
	var following sync.WaitGroup
	defer func() { cancel(); following.Wait() }()
	var mu sync.Mutex
	w := bufio.NewWriter(out)
	write := func(b []byte) {
		mu.Lock()
		defer mu.Unlock()
		w.Write(append(b, '\n'))
		if w.Flush() != nil {
			cancel()
		}
	}
	var started bool
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		if b := s.Answer(ctx, sc.Bytes()); b != nil {
			write(b)
		} else if !started && s.FollowAlerts != nil {
			var r request
			if json.Unmarshal(sc.Bytes(), &r) == nil && r.Method == "notifications/initialized" {
				started = true
				following.Go(func() {
					s.FollowAlerts(ctx, func(text string) {
						if s.muteWarnings.Load() || ctx.Err() != nil {
							return
						}
						b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/message", "params": map[string]string{"level": "warning", "logger": "pluxy", "data": text}})
						write(b)
					})
				})
			}
		}
	}
}

func (s *Server) Answer(ctx context.Context, message []byte) []byte {
	message = bytes.TrimSpace(message)
	if len(message) == 0 {
		return nil
	}
	var req request
	if err := json.Unmarshal(message, &req); err != nil {
		return encode(reply{ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
	}
	if len(req.ID) == 0 {
		return nil
	}
	return encode(s.answer(ctx, req))
}

func encode(r reply) []byte {
	r.JSONRPC = "2.0"
	b, _ := json.Marshal(r)
	return b
}

func supported() []string {
	return append(slices.Clone(modernVersions), legacyVersions...)
}

func (s *Server) answer(ctx context.Context, req request) reply {
	var params struct {
		Meta            map[string]json.RawMessage `json:"_meta"`
		ProtocolVersion string                     `json:"protocolVersion"`
		Level           string                     `json:"level"`
		Name            string                     `json:"name"`
		Arguments       arguments                  `json:"arguments"`
		ClientInfo      clientInfo                 `json:"clientInfo"`
	}
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) != nil {
		return reply{ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}}
	}
	if raw, ok := params.Meta[metaPrefix+"clientInfo"]; ok {
		json.Unmarshal(raw, &params.ClientInfo)
	}
	s.noteClient(params.ClientInfo.Name)
	modern := ""
	if raw, ok := params.Meta[metaPrefix+"protocolVersion"]; ok {
		json.Unmarshal(raw, &modern)
		if !slices.Contains(modernVersions, modern) {
			return reply{ID: req.ID, Error: &rpcError{Code: -32022, Message: "Unsupported protocol version",
				Data: map[string]any{"supported": supported(), "requested": modern}}}
		}
	}
	version, _, _ := buildinfo.Get()
	if version == "" {
		version = "dev"
	}
	var result map[string]any
	switch req.Method {
	case "server/discover":
		result = map[string]any{
			"supportedVersions": supported(),
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"_meta":             map[string]any{metaPrefix + "serverInfo": map[string]any{"name": "pluxy", "version": version}},
			"instructions":      s.instructions(),
			"ttlMs":             0,
			"cacheScope":        "private",
		}
	case "initialize":
		v := legacyVersions[0]
		if slices.Contains(legacyVersions, params.ProtocolVersion) {
			v = params.ProtocolVersion
		}
		capabilities := map[string]any{"tools": map[string]any{"listChanged": false}}
		if s.FollowAlerts != nil {
			capabilities["logging"] = map[string]any{}
		}
		result = map[string]any{
			"protocolVersion": v,
			"capabilities":    capabilities,
			"serverInfo":      map[string]any{"name": "pluxy", "title": "pluxy", "version": version},
			"instructions":    s.instructions(),
		}
	case "logging/setLevel":
		if s.FollowAlerts == nil {
			return reply{ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: logging/setLevel"}}
		}
		switch params.Level {
		case "debug", "info", "notice", "warning":
			s.muteWarnings.Store(false)
		case "error", "critical", "alert", "emergency":
			s.muteWarnings.Store(true)
		default:
			return reply{ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid logging level"}}
		}
		result = map[string]any{}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": toolList(s.offered()), "ttlMs": 0, "cacheScope": "private"}
	case "tools/call":
		offered := s.offered()
		i := slices.IndexFunc(offered, func(t tool) bool { return t.name == params.Name })
		if i < 0 {
			return reply{ID: req.ID, Error: &rpcError{Code: -32602, Message: "unknown tool " + strconv.Quote(params.Name)}}
		}
		result = s.call(ctx, offered[i], params.Arguments, params.Meta)
	default:
		return reply{ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method}}
	}
	if modern != "" {
		result["resultType"] = "complete"
	}
	return reply{ID: req.ID, Result: result}
}

func toolList(offered []tool) []any {
	list := make([]any, 0, len(offered))
	for _, t := range offered {
		props := t.properties
		if props == nil {
			props = map[string]any{}
		}
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(t.required) > 0 {
			schema["required"] = t.required
		}
		list = append(list, map[string]any{
			"name": t.name, "title": t.title, "description": t.description, "inputSchema": schema,
			"annotations": map[string]any{"title": t.title, "readOnlyHint": agenttools.IsReadOnly(t.name), "destructiveHint": t.name == "pause_account", "idempotentHint": true, "openWorldHint": t.openWorld},
		})
	}
	return list
}

type clientInfo struct {
	Name string `json:"name"`
}

func (s *Server) call(ctx context.Context, t tool, a arguments, meta map[string]json.RawMessage) map[string]any {
	for key := range a {
		if _, ok := t.properties[key]; !ok {
			if t.name == "request_detail" && key == "include_bodies" && s.Remote {
				return failed(errBodiesHere)
			}
			return failed(fmt.Errorf("%s does not accept %q", t.name, key))
		}
	}
	v, err := t.run(&session{ctx: ctx, server: s, meta: meta}, a)
	if err != nil {
		return failed(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return failed(err)
	}
	text := cutText(string(b), maxText, " [cut: narrow the question, such as with provider or limit]")
	result := map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": false}
	if len(b) <= maxText {
		result["structuredContent"] = json.RawMessage(b)
	}
	return result
}

func cutText(s string, limit int, marker string) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + marker
}

func failed(err error) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}
}

type stepError struct {
	text string
	err  error
}

func (e *stepError) Error() string { return e.text }

func (e *stepError) Unwrap() error { return e.err }

func (s *Server) stepFailed(c Command, err error) error {
	text := fmt.Sprintf("pluxy %s failed: %s", c, err)
	if s.Failure != nil {
		text = s.Failure(c, err)
	}
	return &stepError{text: text, err: err}
}
