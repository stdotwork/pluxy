package core

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/stdotwork/pluxy/internal/mcpserver"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const inProcessURL = "http://core.in-process"

var (
	errNoManagement = errors.New("core's management API is not running")
	errOnlyReads    = errors.New("the agent tools only read: core's in-process management calls take GET alone")
)

func (c *Core) agentTools(caller *http.Request) mcpserver.Management {
	return &management.Client{URL: inProcessURL, Name: "mcp", HTTP: &http.Client{
		Transport:     inProcess{core: c, caller: caller},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type inProcess struct {
	core   *Core
	caller *http.Request
}

func (p inProcess) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet && !server.IsAgentPause(req) {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, errOnlyReads
	}
	m := p.core.served.Load()
	if m == nil {
		return nil, errNoManagement
	}
	r := req.Clone(req.Context())
	r.RemoteAddr, r.Host, r.TLS = p.caller.RemoteAddr, p.caller.Host, p.caller.TLS
	r.RequestURI = r.URL.RequestURI()
	if r.Body == nil {
		r.Body = http.NoBody
	}
	rec := &recorder{header: http.Header{}}
	m.ServeTrusted(rec, r)
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	return &http.Response{
		Status:        strconv.Itoa(rec.status) + " " + http.StatusText(rec.status),
		StatusCode:    rec.status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        rec.header,
		Body:          io.NopCloser(bytes.NewReader(rec.body.Bytes())),
		ContentLength: int64(rec.body.Len()),
		Request:       req,
	}, nil
}

type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(b)
}
