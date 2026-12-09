package corpus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/stdotwork/pluxy/next/wirecase"
)

const ClientKey = "corpus-client-key"

const ManagementKey = "corpus-management-key"

const UpstreamKey = "sk-Cq7Vx2Np9Lw4Zr8"

func UpstreamKeys(n int) []string {
	keys := []string{UpstreamKey}
	for i := 2; i <= n; i++ {
		keys = append(keys, fmt.Sprintf("%s-%d", UpstreamKey, i))
	}
	return keys
}

const ClientUserAgent = "pluxy-corpus/0"

var skipHeaders = map[string]bool{
	"Connection":           true,
	"Content-Length":       true,
	"Date":                 true,
	"Host":                 true,
	"Keep-Alive":           true,
	"Sec-Websocket-Key":    true,
	"Sec-Websocket-Accept": true,
	"Transfer-Encoding":    true,
}

var client = &http.Client{Transport: &http.Transport{DisableCompression: true}}

type Observation map[string]any

func Run(ctx context.Context, c *Case, base string, up *FakeUpstream) (Observation, error) {
	var reply map[string]any
	switch {
	case len(c.Client.WebSocket) > 0:
		var err error
		if reply, err = runClientWebSocket(ctx, c, base, up); err != nil {
			return nil, err
		}
		up.waitWebSockets(closeWait)
	default:
		var err error
		if reply, err = send(ctx, expandBodyText(c.Client, up.URL), base); err != nil {
			return nil, err
		}
	}
	var then []any
	for _, t := range c.Then {
		r, err := send(ctx, expandBodyText(t, up.URL), base)
		if err != nil {
			return nil, err
		}
		then = append(then, r)
	}

	upstream := []any{}
	schema := Providers[c.Provider].Proto
	for _, r := range up.Requests() {
		o := map[string]any{
			"method":  r.Method,
			"path":    r.Path,
			"headers": headerMap(r.Header),
			"body":    bodyValue(r.Body),
		}
		if proto, enveloped := isConnectProto(r.Header.Get("Content-Type")); proto && schema != nil {
			if v, ok := decodeConnectRequest(r.Body, enveloped, schema); ok {
				o["body"] = v
			}
		}
		if r.ws != nil {
			delete(o, "body")
			o["websocket"] = r.ws.observation()
		}
		upstream = append(upstream, o)
	}
	obs := Observation{"client": reply, "upstream": upstream}
	if then != nil {
		obs["then"] = then
	}
	return normalize(obs)
}

func send(ctx context.Context, cr ClientRequest, base string) (map[string]any, error) {
	req, err := buildRequest(ctx, cr, base)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return observeReply(resp), nil
}

const placeholderUpstream = "{{upstream}}"

const placeholderPrivateKey = "{{private_key}}"

func expandBodyText(cr ClientRequest, upstreamURL string) ClientRequest {
	if cr.BodyText == nil {
		return cr
	}
	key, _ := json.Marshal(corpusRSA())
	s := strings.NewReplacer(placeholderUpstream, upstreamURL, placeholderPrivateKey, string(key[1:len(key)-1])).Replace(*cr.BodyText)
	cr.BodyText = &s
	return cr
}

func buildRequest(ctx context.Context, cr ClientRequest, base string) (*http.Request, error) {
	method := cr.Method
	if method == "" {
		method = http.MethodPost
	}
	var body io.Reader
	switch {
	case cr.BodyText != nil:
		body = strings.NewReader(*cr.BodyText)
	case len(cr.Body) > 0:
		var buf bytes.Buffer
		if err := json.Compact(&buf, cr.Body); err != nil {
			return nil, err
		}
		body = &buf
	}
	req, err := http.NewRequestWithContext(ctx, method, base+cr.Path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", ClientUserAgent)
	switch cr.Auth {
	case "", "client-key":
		req.Header.Set("Authorization", "Bearer "+ClientKey)
	case AuthManagementKey:
		req.Header.Set("Authorization", "Bearer "+ManagementKey)
	case "none":
	default:
		req.Header.Set("Authorization", "Bearer "+cr.Auth)
	}
	for k, v := range cr.Headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

func observeReply(resp *http.Response) map[string]any {
	out := map[string]any{
		"status":  resp.StatusCode,
		"headers": headerMap(resp.Header),
	}
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		events, err := readSSE(resp.Body)
		out["events"] = events
		if err != nil {
			out["body_error"] = bodyError(err)
		}
		return out
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		out["body_error"] = bodyError(err)
	}
	if len(b) > 0 {
		out["body"] = bodyValue(b)
	}
	return out
}

func bodyError(err error) string {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return "unexpected EOF"
	}
	return err.Error()
}

func readSSE(r io.Reader) ([]any, error) {
	events := []any{}
	br := bufio.NewReader(r)
	cur := map[string]any{}
	var data []string
	var comments []string
	flush := func() {
		if len(comments) > 0 {
			cur["comment"] = strings.Join(comments, "\n")
		}
		if data != nil {
			cur["data"] = textOrJSON(strings.Join(data, "\n"))
		}
		if len(cur) > 0 {
			events = append(events, cur)
		}
		cur, data, comments = map[string]any{}, nil, nil
	}
	for {
		line, err := br.ReadString('\n')
		if line != "" || err == nil {
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			switch {
			case line == "":
				if err == nil {
					flush()
				}
			case strings.HasPrefix(line, ":"):
				comments = append(comments, strings.TrimPrefix(strings.TrimPrefix(line, ":"), " "))
			default:
				field, value, _ := strings.Cut(line, ":")
				value = strings.TrimPrefix(value, " ")
				switch field {
				case "data":
					data = append(data, value)
				case "event", "id", "retry":
					cur[field] = value
				default:
					cur["unknown_field"] = line
				}
			}
		}
		if err != nil {
			if len(cur) > 0 || data != nil || comments != nil {
				cur["unterminated"] = true
				flush()
			}
			if err == io.EOF {
				return events, nil
			}
			return events, err
		}
	}
}

func textOrJSON(s string) any {
	if !json.Valid([]byte(s)) {
		return s
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return s
	}
	return v
}

func bodyValue(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	if json.Valid(b) {
		return textOrJSON(string(b))
	}
	return string(b)
}

func headerMap(h http.Header) map[string]any {
	out := map[string]any{}
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ck := http.CanonicalHeaderKey(k)
		if skipHeaders[ck] {
			continue
		}
		out[ck] = strings.Join(h[k], ", ")
	}
	return out
}

func normalize(o Observation) (Observation, error) {
	b, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	return decodeObservation(b)
}

func decodeObservation(b []byte) (Observation, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var o Observation
	if err := dec.Decode(&o); err != nil {
		return nil, err
	}
	return o, nil
}
