package management

import (
	"bytes"
	"cmp"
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
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/httptransport"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

var maxReply int64 = 64 << 20

type Client struct {
	URL  string
	Key  string
	HTTP *http.Client
	// IfMatch, when set, is sent as the If-Match header of every call.
	IfMatch string
	// Name is sent as X-Pluxy-Client, so core's config history says which program made a change; empty means "cli".
	Name string
	// IdleTimeout is how long Stream waits for the next bytes of a reply; zero means defaultStreamIdle.
	IdleTimeout time.Duration
	Seen        func(api int, version string)
}

type ReplyInfo struct {
	SafeMode bool `json:"-"`
}

func (i *ReplyInfo) readHeaders(h http.Header) {
	i.SafeMode = h.Get(SafeModeHeader) == "true"
}

type APIError struct {
	Status        int
	Code, Message string
	Body          []byte
}

func (e *APIError) Error() string { return e.Message }

type UnreachableError struct {
	URL string
	Err error
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("no core answered at %s: %v", e.URL, e.Err)
}
func (e *UnreachableError) Unwrap() error { return e.Err }

var defaultHTTP = &http.Client{Transport: httptransport.Default, Timeout: 2 * time.Minute}

const defaultStreamIdle = 2 * time.Minute

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTP
}

func (c *Client) newRequest(ctx context.Context, method, path string, query url.Values, contentType string, body io.Reader) (*http.Request, error) {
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
	if c.IfMatch != "" {
		req.Header.Set("If-Match", c.IfMatch)
	}
	req.Header.Set(ClientHeader, cmp.Or(c.Name, "cli"))
	return req, nil
}

func (c *Client) saw(resp *http.Response) {
	if c.Seen == nil {
		return
	}
	api, err := strconv.Atoi(resp.Header.Get(APIHeader))
	if err != nil {
		return
	}
	c.Seen(api, resp.Header.Get(VersionHeader))
}

func (c *Client) ConfigVersion(ctx context.Context) (string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/settings", nil, "", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &UnreachableError{URL: c.URL, Err: err}
	}
	defer resp.Body.Close()
	c.saw(resp)
	b, err := c.readReply(resp.Body, http.MethodGet, "/settings")
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", apiError(resp, b)
	}
	return resp.Header.Get("ETag"), nil
}

func (c *Client) Call(ctx context.Context, method, path string, query url.Values, in, out any) ([]byte, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	return c.callRaw(ctx, method, path, query, "application/json", body, out)
}

func (c *Client) callRaw(ctx context.Context, method, path string, query url.Values, contentType string, body io.Reader, out any) ([]byte, error) {
	req, err := c.newRequest(ctx, method, path, query, contentType, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &UnreachableError{URL: c.URL, Err: err}
	}
	defer resp.Body.Close()
	c.saw(resp)
	b, err := c.readReply(resp.Body, method, path)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return b, apiError(resp, b)
	}
	if info, ok := out.(interface{ readHeaders(http.Header) }); ok {
		info.readHeaders(resp.Header)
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
	b, err := bounded.ReadAll(r, limit)
	if errors.Is(err, bounded.ErrTooLarge) {
		return nil, fmt.Errorf("reply of %s %s is over the %s limit", method, path, formatLimit(limit))
	}
	if err != nil {
		return nil, c.cutOff(method, path, err)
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
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, nil, err
		}
		body = bytes.NewReader(b)
	}
	hc := c.httpClient()
	wait := hc.Timeout
	whole := *hc
	whole.Timeout = 0
	reqCtx, cancel := context.WithCancel(ctx)
	req, err := c.newRequest(reqCtx, method, path, query, "application/json", body)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	var timer *time.Timer
	if wait > 0 {
		timer = time.AfterFunc(wait, cancel)
	}
	resp, err := whole.Do(req)
	done := cancel
	if timer != nil {
		if err != nil || resp.StatusCode/100 == 2 {
			timer.Stop()
		} else {
			done = func() {
				timer.Stop()
				cancel()
			}
		}
	}
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, &UnreachableError{URL: c.URL, Err: err}
	}
	c.saw(resp)
	return resp, done, nil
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

func StandInPath(provider string) string {
	publisher, name, _ := strings.Cut(provider, "/")
	return "/outages/" + url.PathEscape(publisher) + "/" + url.PathEscape(name) + "/stand-in"
}

func SessionPinPath(session string) string { return "/session-pins/" + url.PathEscape(session) }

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

func RequestCancelPath(trace string) string { return "/requests/" + url.PathEscape(trace) + "/cancel" }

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

const ClientHeader = "X-Pluxy-Client"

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

func PiecePath(pkg, piece string) string {
	publisher, name, _ := strings.Cut(pkg, "/")
	return "/extensions/" + url.PathEscape(publisher) + "/" + url.PathEscape(name) + "/pieces/" + url.PathEscape(piece)
}
