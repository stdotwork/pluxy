package management

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

var maxReply int64 = 64 << 20

type Client struct {
	URL  string
	Key  string
	HTTP *http.Client
	// IdleTimeout is how long Stream waits for the next bytes of a reply; zero means defaultStreamIdle.
	IdleTimeout time.Duration
}

type APIError struct {
	Status        int
	Code, Message string
	Body          []byte
}

func (e *APIError) Error() string {
	if e.Code == "" {
		return e.Message
	}
	return e.Message + " (" + e.Code + ")"
}

type UnreachableError struct {
	URL string
	Err error
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("no core answered at %s: %v", e.URL, e.Err)
}
func (e *UnreachableError) Unwrap() error { return e.Err }

var defaultHTTP = &http.Client{Timeout: 2 * time.Minute}

const defaultStreamIdle = 2 * time.Minute

func (c *Client) Call(ctx context.Context, method, path string, query url.Values, in, out any) ([]byte, error) {
	u := strings.TrimSuffix(c.URL, "/") + Prefix + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	hc := c.HTTP
	if hc == nil {
		hc = defaultHTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &UnreachableError{URL: c.URL, Err: err}
	}
	defer resp.Body.Close()
	b, err := c.readReply(resp.Body, method, path)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return b, apiError(resp, b)
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return b, fmt.Errorf("reading the reply of %s %s: %w", method, path, err)
		}
	}
	return b, nil
}

func (c *Client) readReply(r io.Reader, method, path string) ([]byte, error) {
	limit := maxReply
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, c.cutOff(method, path, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("reply of %s %s is over the %s limit", method, path, formatLimit(limit))
	}
	return b, nil
}

func (c *Client) cutOff(method, path string, err error) error {
	return fmt.Errorf("the reply of %s %s from %s was cut off: %w", method, path, c.URL, err)
}

func formatLimit(n int64) string {
	if n > 0 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

func apiError(resp *http.Response, b []byte) *APIError {
	e := &APIError{Status: resp.StatusCode, Body: b}
	var eb ErrorBody
	if json.Unmarshal(b, &eb) == nil && eb.Error.Code != "" {
		e.Code, e.Message = eb.Error.Code, eb.Error.Message
	} else {
		e.Message = fmt.Sprintf("core answered %s", resp.Status)
	}
	return e
}

func (c *Client) Stream(ctx context.Context, method, path string, query url.Values, w io.Writer) error {
	resp, done, err := c.open(ctx, method, path, query)
	if err != nil {
		return err
	}
	defer done()
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		b, err := c.readReply(resp.Body, method, path)
		if err != nil {
			return err
		}
		return apiError(resp, b)
	}
	idle := c.IdleTimeout
	if idle <= 0 {
		idle = defaultStreamIdle
	}
	var silent atomic.Bool
	timer := time.AfterFunc(idle, func() {
		silent.Store(true)
		done()
	})
	defer timer.Stop()
	buf := make([]byte, 32<<10)
	for {
		timer.Reset(idle)
		n, rerr := resp.Body.Read(buf)
		timer.Stop()
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if silent.Load() {
				return fmt.Errorf("core at %s sent nothing for %s on %s %s", c.URL, idle, method, path)
			}
			return c.cutOff(method, path, rerr)
		}
	}
}

func (c *Client) open(ctx context.Context, method, path string, query url.Values) (*http.Response, func(), error) {
	return c.openWith(ctx, method, path, query, nil)
}

func (c *Client) openWith(ctx context.Context, method, path string, query url.Values, in any) (*http.Response, func(), error) {
	u := strings.TrimSuffix(c.URL, "/") + Prefix + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, nil, err
		}
		body = bytes.NewReader(b)
	}
	hc := defaultHTTP
	if c.HTTP != nil {
		hc = c.HTTP
	}
	wait := hc.Timeout
	whole := *hc
	whole.Timeout = 0
	reqCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(reqCtx, method, u, body)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	var timer *time.Timer
	if wait > 0 {
		timer = time.AfterFunc(wait, cancel)
	}
	resp, err := whole.Do(req)
	if timer != nil {
		timer.Stop()
	}
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, &UnreachableError{URL: c.URL, Err: err}
	}
	return resp, cancel, nil
}

func IsUnreachable(err error) bool {
	var u *UnreachableError
	return errors.As(err, &u)
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	_, err := c.Call(ctx, http.MethodGet, path, q, nil, out)
	return err
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var v Status
	err := c.get(ctx, "/status", nil, &v)
	return v, err
}

func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	var v AccountsReply
	err := c.get(ctx, "/accounts", nil, &v)
	return v.Accounts, err
}

func ChainPath(name string) string { return "/chains/" + url.PathEscape(name) }

func (c *Client) Packages(ctx context.Context) ([]Package, error) {
	var v PackagesReply
	err := c.get(ctx, "/packages", nil, &v)
	return v.Packages, err
}

func PackagePath(id string) string {
	publisher, name, _ := strings.Cut(id, "/")
	return "/packages/" + url.PathEscape(publisher) + "/" + url.PathEscape(name)
}

func (c *Client) ClientKeys(ctx context.Context) ([]ClientKey, error) {
	var v ClientKeysReply
	err := c.get(ctx, "/client-keys", nil, &v)
	return v.Keys, err
}

func (c *Client) Requests(ctx context.Context) ([]RunningRequest, error) {
	var v RequestsReply
	err := c.get(ctx, "/requests", nil, &v)
	return v.Requests, err
}

func (c *Client) Notifications(ctx context.Context) ([]Notification, error) {
	var v NotificationsReply
	err := c.get(ctx, "/notifications", nil, &v)
	return v.Notifications, err
}

func RequestCancelPath(trace string) string { return "/requests/" + url.PathEscape(trace) + "/cancel" }

func (c *Client) CancelRequest(ctx context.Context, trace string) (RunningRequest, error) {
	var v RequestReply
	_, err := c.Call(ctx, http.MethodPost, RequestCancelPath(trace), nil, nil, &v)
	return v.Request, err
}

type MultipartBody struct {
	bytes       []byte
	contentType string
}

func NewMultipartBody(field, filename string, data []byte, fields map[string]string) (*MultipartBody, error) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if err := w.WriteField(name, fields[name]); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return &MultipartBody{bytes: b.Bytes(), contentType: w.FormDataContentType()}, nil
}

func (c *Client) Setup(ctx context.Context) (Setup, error) {
	var v Setup
	err := c.get(ctx, "/setup", nil, &v)
	return v, err
}

func (c *Client) SetupScan(ctx context.Context) (Setup, error) {
	var v Setup
	_, err := c.Call(ctx, http.MethodPost, "/setup/scan", nil, nil, &v)
	return v, err
}

func (c *Client) SetupApply(ctx context.Context, picks []string) (SetupApplyReply, error) {
	var v SetupApplyReply
	_, err := c.Call(ctx, http.MethodPost, "/setup/apply", nil, SetupApplyRequest{Picks: picks}, &v)
	return v, err
}

func (c *Client) SetupSkip(ctx context.Context, step string) (Setup, error) {
	var v Setup
	_, err := c.Call(ctx, http.MethodPost, "/setup/skip", nil, SetupSkipRequest{Step: step}, &v)
	return v, err
}

func (c *Client) ClientPaste(ctx context.Context, id, keyID, model string) (ClientPaste, error) {
	q := url.Values{}
	if keyID != "" {
		q.Set("key_id", keyID)
	}
	if model != "" {
		q.Set("model", model)
	}
	var v ClientPaste
	err := c.get(ctx, "/setup/clients/"+url.PathEscape(id)+"/paste", q, &v)
	return v, err
}

func (c *Client) ConnectClient(ctx context.Context, id, label, model string) (ClientConnection, error) {
	fields := map[string]string{}
	if label != "" {
		fields["label"] = label
	}
	if model != "" {
		fields["model"] = model
	}
	var body any
	if len(fields) > 0 {
		body = fields
	}
	var v ClientConnection
	_, err := c.Call(ctx, http.MethodPost, "/setup/clients/"+url.PathEscape(id)+"/connect", nil, body, &v)
	return v, err
}

func (c *Client) DisconnectClient(ctx context.Context, id string) (ClientConnection, error) {
	var v ClientConnection
	_, err := c.Call(ctx, http.MethodPost, "/setup/clients/"+url.PathEscape(id)+"/disconnect", nil, nil, &v)
	return v, err
}

func (c *Client) SetupDone(ctx context.Context) (SetupDoneReply, error) {
	var v SetupDoneReply
	_, err := c.Call(ctx, http.MethodPost, "/setup/done", nil, nil, &v)
	return v, err
}

func ThemePath(id string) string {
	parts := strings.Split(id, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "/themes/" + strings.Join(parts, "/")
}

func (c *Client) CallBytes(ctx context.Context, method, path string, query url.Values, raw []byte, out any) ([]byte, error) {
	return c.callRaw(ctx, method, path, query, "application/json", readerOf(raw), out)
}

func (c *Client) CallForm(ctx context.Context, method, path string, query url.Values, form *MultipartBody, out any) ([]byte, error) {
	return c.callRaw(ctx, method, path, query, form.contentType, readerOf(form.bytes), out)
}

func (c *Client) CallBody(ctx context.Context, method, path string, query url.Values, contentType string, body io.Reader, out any) ([]byte, error) {
	return c.callRaw(ctx, method, path, query, contentType, body, out)
}

func readerOf(raw []byte) io.Reader {
	if raw == nil {
		return nil
	}
	return bytes.NewReader(raw)
}

func (c *Client) callRaw(ctx context.Context, method, path string, query url.Values, contentType string, body io.Reader, out any) ([]byte, error) {
	u := strings.TrimSuffix(c.URL, "/") + Prefix + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if body != nil && contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	hc := c.HTTP
	if hc == nil {
		hc = defaultHTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &UnreachableError{URL: c.URL, Err: err}
	}
	defer resp.Body.Close()
	b, err := c.readReply(resp.Body, method, path)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := &APIError{Status: resp.StatusCode, Body: b}
		var eb ErrorBody
		if json.Unmarshal(b, &eb) == nil && eb.Error.Code != "" {
			e.Code, e.Message = eb.Error.Code, eb.Error.Message
		} else {
			e.Message = fmt.Sprintf("core answered %s", resp.Status)
		}
		return b, e
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return b, fmt.Errorf("reading the reply of %s %s: %w", method, path, err)
		}
	}
	return b, nil
}

func pieceQuery(params protocol.PieceParams) url.Values {
	q := url.Values{}
	if params.Account != "" {
		q.Set("account", params.Account)
	}
	if params.Request != "" {
		q.Set("request", params.Request)
	}
	return q
}

// Pieces reads the pieces of a slot and what to suggest installing there. pkg, when set, keeps
// to one package.
func (c *Client) Pieces(ctx context.Context, slot, pkg string, params protocol.PieceParams) (PiecesReply, error) {
	q := pieceQuery(params)
	q.Set("slot", slot)
	if pkg != "" {
		q.Set("package", pkg)
	}
	var v PiecesReply
	err := c.get(ctx, "/pieces", q, &v)
	return v, err
}

func PiecePath(pkg, piece string) string {
	publisher, name, _ := strings.Cut(pkg, "/")
	return "/extensions/" + url.PathEscape(publisher) + "/" + url.PathEscape(name) + "/pieces/" + url.PathEscape(piece)
}

func (c *Client) Piece(ctx context.Context, pkg, piece string, params protocol.PieceParams) (Piece, error) {
	var v Piece
	err := c.get(ctx, PiecePath(pkg, piece), pieceQuery(params), &v)
	return v, err
}
