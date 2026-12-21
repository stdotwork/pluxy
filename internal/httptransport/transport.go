package httptransport

import (
	"net/http"
	"time"
)

var Default = WithHealthChecks(http.DefaultTransport.(*http.Transport).Clone())

func WithHealthChecks(t *http.Transport) *http.Transport {
	var h http.HTTP2Config
	if t.HTTP2 != nil {
		h = *t.HTTP2
	}
	if h.SendPingTimeout == 0 {
		h.SendPingTimeout = 20 * time.Second
	}
	if h.PingTimeout == 0 {
		h.PingTimeout = 10 * time.Second
	}
	t.HTTP2 = &h
	return t
}
